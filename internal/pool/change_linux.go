package pool

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"arrayinspect/internal/guard"
	"arrayinspect/internal/luks"
	"arrayinspect/internal/mnt"
)

// Portable makes a ZFS pool with only those features that Unraid has known since version 7, so
// that it can go back there.
var Portable = []string{"-o", "ashift=12", "-o", "cachefile=none", "-o", "compatibility=openzfs-2.2-linux",
	"-O", "compression=on", "-O", "atime=off", "-O", "xattr=sa", "-O", "acltype=posixacl"}

func (l *Linux) Find(q string) (*Blank, error) {
	if l.FindDrive == nil {
		return nil, errors.New("drives can't be added here")
	}
	b, err := l.FindDrive(q)
	if err != nil {
		return nil, err
	}
	t, err := l.taken()
	if err != nil {
		return nil, err
	}
	if t[b.Name] {
		b.Refuse = append(b.Refuse, "that drive belongs to the array")
	}
	return b, nil
}

// Erase relies on Prepare to check once more that the drive is still the one from the plan.
func (l *Linux) Erase(b *Blank, key luks.Secret) (d Device, err error) {
	t, err := l.taken()
	if err != nil {
		return d, err
	}
	if t[b.Name] {
		return d, fmt.Errorf("%s belongs to the array now", b.ID)
	}
	node, err := b.Prepare()
	if err != nil {
		return d, err
	}
	d = Device{Drive: b.Name, Node: node, ID: b.ID, Bytes: b.Bytes, Vault: len(key) > 0}
	if err := guard.UnlockPart(b.Name, node); err != nil {
		return d, errors.Join(err, guard.LockNew(b.Name))
	}
	err = blank("/dev/" + node)
	if err == nil && d.Vault {
		if opened(node) {
			err = fmt.Errorf("%s is unlocked by something", node)
		} else if err = luks.Run([]luks.Secret{key}, "luksFormat", "--type", "luks2", "--key-file", "KEY0", "/dev/"+node); err == nil {
			err = luks.Run([]luks.Secret{key}, "open", "--type", "luks", "--key-file", "KEY0", "/dev/"+node, mapper(node))
		}
	}
	if err != nil {
		return d, errors.Join(fmt.Errorf("%s: %w", b.ID, err), l.Lock(&Pool{Devices: []Device{d}}))
	}
	return d, nil
}

// blank removes what is left of older filesystems. They leave marks at both ends.
func blank(dev string) error {
	if _, err := tool("wipefs", "-a", dev); err != nil {
		return err
	}
	f, err := os.OpenFile(dev, os.O_RDWR|syscall.O_EXCL, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	end, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return err
	}
	zero := make([]byte, 4<<20)
	for _, at := range []int64{0, max(0, end-int64(len(zero)))} {
		if _, err := f.WriteAt(zero[:min(int64(len(zero)), end-at)], at); err != nil {
			return err
		}
	}
	return f.Sync()
}

// metadata is the profile for what Btrfs needs itself. It's never less safe than the files.
func metadata(profile string, n int) string {
	switch {
	case profile == "single" && n == 1:
		return "dup"
	case profile == "single":
		return "raid1"
	}
	return profile
}

func paths(ds []Device) (out []string) {
	for _, d := range ds {
		out = append(out, d.path())
	}
	return out
}

func (l *Linux) Make(p *Pool) error {
	ps := paths(p.Devices)
	switch p.FS {
	case "xfs":
		_, err := tool("mkfs.xfs", "-q", "-f", ps[0])
		return err
	case "btrfs":
		_, err := tool("mkfs.btrfs", append([]string{"-q", "-f", "-d", p.Profile, "-m", metadata(p.Profile, len(ps))}, ps...)...)
		return err
	case "zfs":
		if err := zfsModule(); err != nil {
			return err
		}
		dir := l.folder(p)
		if es, err := os.ReadDir(dir); err == nil && len(es) > 0 || mounted(dir) {
			return fmt.Errorf("the folder %s isn't empty", dir)
		}
		if err := mnt.Make(dir); err != nil && !os.IsExist(err) {
			return err
		}
		defer mnt.Drop(dir)
		a := append(append([]string{"create", "-f"}, Portable...), "-m", dir, p.Name)
		if p.Profile != "" {
			a = append(a, p.Profile)
		}
		if _, err := tool("zpool", append(a, ps...)...); err != nil {
			return err
		}
		_, err := tool("zpool", "export", p.Name)
		return err
	}
	return fmt.Errorf("%s can't be made", p.FS)
}

func (l *Linux) Fits(p *Pool, key luks.Secret) error {
	for _, d := range p.Devices {
		if d.Vault {
			return l.Opens(d, key)
		}
	}
	return errors.New("it isn't encrypted")
}

// Number also finds the missing drive, if there is only one.
func (l *Linux) Number(p *Pool, d *Device) (string, error) {
	if p.FS == "zfs" {
		if d != nil {
			if d.Info.ZFS == nil {
				return "", errors.New("it has no ZFS label")
			}
			return strconv.FormatUint(d.Info.ZFS.GUID, 10), nil
		}
		var gone []string
		have := map[uint64]bool{}
		for _, x := range p.Devices {
			if x.Info.ZFS != nil {
				have[x.Info.ZFS.GUID] = true
			}
		}
		for _, x := range p.Devices {
			if z := x.Info.ZFS; z != nil && z.Role == "" {
				for _, g := range z.Tree.Leaves() {
					if s := strconv.FormatUint(g, 10); !have[g] && !slices.Contains(gone, s) {
						gone = append(gone, s)
					}
				}
			}
		}
		if len(gone) != 1 {
			return "", fmt.Errorf("%d drives are missing, so it isn't certain which one is meant", len(gone))
		}
		return gone[0], nil
	}
	if d != nil {
		if d.Info.Number == 0 {
			return "", errors.New("it has no number in the filesystem")
		}
		return strconv.FormatUint(d.Info.Number, 10), nil
	}
	ms, err := l.members(p)
	if err != nil {
		return "", err
	}
	var gone []string
	for _, m := range ms {
		if m.missing {
			gone = append(gone, m.number)
		}
	}
	if len(gone) != 1 {
		return "", fmt.Errorf("%d drives are missing, so it isn't certain which one is meant", len(gone))
	}
	return gone[0], nil
}

// ---- long work

// unit is where a long command runs. It isn't a part of the daemon's own service, so it
// goes on when the daemon is restarted.
func unitOf(p *Pool, what string) string {
	if what == "" {
		return "arknas-pool-" + p.Name + ".service"
	}
	return "arknas-pool-" + what + "-" + p.Name + ".service"
}

func (l *Linux) said(p *Pool, what string) string { return filepath.Join(l.Run, p.Name+what+".said") }

func (l *Linux) start(p *Pool, a ...string) error { return l.run(p, "", a...) }

func (l *Linux) run(p *Pool, what string, a ...string) error { return l.runWith(p, what, nil, a...) }

func (l *Linux) runWith(p *Pool, what string, props []string, a ...string) error {
	if err := os.MkdirAll(l.Run, 0o700); err != nil {
		return err
	}
	exec.Command("systemctl", "reset-failed", unitOf(p, what)).Run()
	// Its name comes from us, and the arguments are passed on as they are.
	x := append([]string{"--quiet", "--unit=" + unitOf(p, what), "--property=StandardError=truncate:" + l.said(p, what), "--property=StandardOutput=null", "--setenv=LC_ALL=C"}, props...)
	x = append(append(x, "--"), a...)
	_, err := tool("systemd-run", x...)
	return err
}

// working reports whether a long command runs, or why the last one failed.
func (l *Linux) working(p *Pool) (running bool, failed string, err error) { return l.busy(p, "") }

func (l *Linux) busy(p *Pool, what string) (running bool, failed string, err error) {
	out, err := tool("systemctl", "show", "--property=ActiveState", "--value", unitOf(p, what))
	if err != nil {
		return false, "", err
	}
	switch out {
	case "active", "activating", "deactivating", "reloading":
		return true, "", nil
	case "failed":
		b, _ := os.ReadFile(l.said(p, what))
		s := strings.Join(strings.Fields(string(b)), " ")
		if s == "" {
			s = "it ended early"
		}
		return false, s[:min(len(s), 400)], nil
	}
	return false, "", nil
}

// say runs a command whose exit code says nothing.
func say(name string, a ...string) string {
	c := exec.Command(name, a...)
	c.Env = append(os.Environ(), "LC_ALL=C")
	out, _ := c.CombinedOutput()
	return strings.TrimSpace(string(out))
}

// one is a device as Btrfs sees it.
type one struct {
	number, path string
	used         uint64
	missing      bool
}

var showLine = regexp.MustCompile(`devid\s+(\d+) size (\d+) used (\d+) path (.*)`)

func (l *Linux) members(p *Pool) (out []one, err error) {
	s, err := tool("btrfs", "filesystem", "show", "--raw", l.folder(p))
	if err != nil {
		return nil, err
	}
	for _, m := range showLine.FindAllStringSubmatch(s, -1) {
		used, err := strconv.ParseUint(m[3], 10, 64)
		if err != nil {
			return nil, err
		}
		path, gone := strings.CutSuffix(m[4], " MISSING")
		out = append(out, one{m[1], path, used, gone || strings.Contains(path, "missing")})
	}
	if len(out) == 0 {
		return nil, errors.New("Btrfs doesn't list its devices")
	}
	return out, nil
}

func follow(path string) string {
	if p, err := filepath.EvalSymlinks(path); err == nil {
		return p
	}
	return path
}

func among(ms []one, d Device) *one {
	for i, m := range ms {
		if !m.missing && follow(m.path) == follow(d.path()) {
			return &ms[i]
		}
	}
	return nil
}

// fresh are the new drives of a change that are there.
func fresh(p *Pool, c *Change) (out []Device) {
	for _, d := range p.Devices {
		if slices.Contains(c.New, d.ID) {
			out = append(out, d)
		}
	}
	return out
}

// uniform reports whether all files and all metadata have the wanted profile.
func (l *Linux) uniform(p *Pool, profile string, n int) (bool, error) {
	out, err := tool("btrfs", "filesystem", "df", l.folder(p))
	if err != nil {
		return false, err
	}
	for _, x := range strings.Split(out, "\n") {
		kind, _, _ := strings.Cut(x, ":")
		what, have, ok := strings.Cut(strings.ToLower(kind), ", ")
		want := profile
		if what != "data" {
			want = metadata(profile, n)
		}
		if ok && what != "globalreserve" && have != want {
			return false, nil
		}
	}
	return true, nil
}

func (l *Linux) convert(p *Pool, profile string, n int, all bool) error {
	dir := l.folder(p)
	if strings.Contains(say("btrfs", "balance", "status", dir), "is paused") {
		return l.start(p, "btrfs", "balance", "resume", dir)
	}
	soft := ",soft" // leaves out what is right already
	if all {
		soft = ""
	}
	// --force: the metadata may get fewer copies, if that was asked for.
	return l.start(p, "btrfs", "balance", "start", "--force", "-dconvert="+profile+soft, "-mconvert="+metadata(profile, n)+soft, dir)
}

// count is how many drives with files the pool has after the change.
func count(p *Pool, c *Change) int {
	n := 0
	for _, d := range p.data() {
		if c.Old == "" || d.ID != c.Old {
			n++
		}
	}
	return n
}

func (l *Linux) Begin(p *Pool, c *Change) error {
	if c.moves() {
		return l.beginMove(p, c)
	}
	dir := l.folder(p)
	if p.FS == "zfs" {
		return l.beginZFS(p, c)
	}
	ms, err := l.members(p)
	if err != nil {
		return err
	}
	switch c.What {
	case "add":
		added := false
		for _, d := range fresh(p, c) {
			if among(ms, d) == nil {
				if _, err := tool("btrfs", "device", "add", d.path(), dir); err != nil {
					return err
				}
				added = true
			}
		}
		return l.convert(p, c.Profile, count(p, c), added || c.Tries < 2)
	case "replace":
		f := fresh(p, c)
		if len(f) != 1 {
			return errors.New("the new drive isn't there")
		}
		if among(ms, f[0]) == nil {
			return l.start(p, "btrfs", "replace", "start", "-B", "-f", c.Device, f[0].path(), dir)
		}
	case "remove":
		if ok, err := l.uniform(p, c.Profile, count(p, c)); err != nil {
			return err
		} else if ok || count(p, c) == 1 && c.Tries > 1 && l.dataIs(p, c.Profile) {
			return l.start(p, "btrfs", "device", "remove", c.Device, dir)
		}
	}
	return l.convert(p, c.Profile, count(p, c), false)
}

func (l *Linux) dataIs(p *Pool, profile string) bool {
	v := &View{Root: l.folder(p)}
	return l.read(p, v) == nil && v.Profile == profile
}

var (
	balanceLeft = regexp.MustCompile(`(\d+)% left`)
	replaceDone = regexp.MustCompile(`([\d.]+)% done`)
)

func (l *Linux) Progress(p *Pool, c *Change) (g Progress, err error) {
	if c.moves() {
		return l.progressMove(p, c)
	}
	if c.recrypts() {
		return l.turned(p, c)
	}
	if p.FS == "zfs" {
		return l.progressZFS(p, c)
	}
	dir := l.folder(p)
	b := say("btrfs", "balance", "status", dir)
	r := say("btrfs", "replace", "status", "-1", dir)
	if m := balanceLeft.FindStringSubmatch(b); m != nil {
		n, _ := strconv.Atoi(m[1])
		g.Percent = 100 - n
	} else if m := replaceDone.FindStringSubmatch(r); m != nil && c.What == "replace" {
		f, _ := strconv.ParseFloat(m[1], 64)
		g.Percent = int(f)
	}
	running, failed, err := l.working(p)
	if err != nil {
		return g, err
	}
	if running || strings.Contains(b, "is running") || replaceDone.MatchString(r) {
		g.State = Running
		return g, nil
	}
	ms, err := l.members(p)
	if err != nil {
		return g, err
	}
	in, filled := 0, true
	for _, d := range fresh(p, c) {
		if m := among(ms, d); m != nil {
			in++
			filled = filled && m.used > 0
		}
	}
	there := slices.ContainsFunc(ms, func(m one) bool { return m.number == c.Device })
	even, err := l.uniform(p, c.Profile, count(p, c))
	if err != nil {
		return g, err
	}
	done := even
	switch c.What {
	case "add":
		done = even && in > 0 && filled
		if in == 0 && failed == "" {
			g.State = Never
			return g, nil
		}
	case "replace": // the new drive takes over the old one's number
		done = even && in > 0
		if in == 0 && failed == "" {
			if strings.Contains(r, "suspended") || len(fresh(p, c)) > 0 && c.Tries < maxTries && !strings.Contains(r, "Never started") && !strings.Contains(r, "finished") {
				g.State = Waiting
				return g, nil
			}
			g.State = Never
			return g, nil
		}
	case "remove":
		done = !there
	}
	switch {
	case done:
		g.State, g.Percent = Done, 100
	case failed != "":
		g.State, g.Why = Failed, failed
		exec.Command("systemctl", "reset-failed", unitOf(p, "")).Run()
	default:
		g.State = Waiting
	}
	return g, nil
}

func (l *Linux) End(p *Pool, c *Change) error {
	if c.What != "replace" {
		return nil
	}
	if p.FS == "btrfs" { // a larger drive isn't used fully by itself
		_, err := tool("btrfs", "filesystem", "resize", c.Device+":max", l.folder(p))
		return err
	}
	for _, d := range fresh(p, c) {
		at, err := link(d)
		if err != nil {
			return err
		}
		if _, err := tool("zpool", "online", "-e", zpool(p), at); err != nil {
			return err
		}
	}
	return nil
}

// ---- ZFS does long work by itself, and remembers it

type vdev struct {
	Name  string          `json:"name"`
	Type  string          `json:"vdev_type"`
	GUID  json.Number     `json:"guid"`
	Path  string          `json:"path"`
	State string          `json:"state"`
	Read  json.Number     `json:"read_errors"`
	Write json.Number     `json:"write_errors"`
	Bad   json.Number     `json:"checksum_errors"`
	Clear string          `json:"init_state"` // of "zpool initialize"
	Ready json.Number     `json:"initialized"`
	Whole json.Number     `json:"to_initialize"`
	Under map[string]vdev `json:"vdevs"`
}

func (v vdev) leaves() (out []vdev) {
	if len(v.Under) == 0 {
		return []vdev{v}
	}
	for _, x := range v.Under {
		out = append(out, x.leaves()...)
	}
	return out
}

type zstatus struct {
	State string          `json:"state"`
	Vdevs map[string]vdev `json:"vdevs"`
	Scan  struct {
		Function string      `json:"function"`
		State    string      `json:"state"`
		Total    json.Number `json:"to_examine"`
		Done     json.Number `json:"issued"`
		Fixed    json.Number `json:"processed"`
		Errors   json.Number `json:"errors"`
		Began    json.Number `json:"start_time"`
		Ended    json.Number `json:"end_time"`
	} `json:"scan_stats"`
}

// when tells when the last scrub was, or nothing if ZFS doesn't say so.
func (s *zstatus) when() (began, ended time.Time) {
	b, _ := s.Scan.Began.Int64()
	e, _ := s.Scan.Ended.Int64()
	if b > 0 && e > 0 {
		began, ended = time.Unix(b, 0), time.Unix(e, 0)
	}
	return began, ended
}

func (l *Linux) zstatus(p *Pool) (*zstatus, error) {
	out, err := tool("zpool", "status", "-i", "-P", "-j", "--json-int", zpool(p))
	if err != nil {
		return nil, err
	}
	return readStatus([]byte(out), zpool(p))
}

func readStatus(b []byte, name string) (*zstatus, error) {
	var s struct {
		Pools map[string]*zstatus `json:"pools"`
	}
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, fmt.Errorf("the answer of zpool status can't be read: %w", err)
	}
	if s.Pools[name] == nil || len(s.Pools[name].Vdevs) == 0 {
		return nil, fmt.Errorf("zpool status doesn't know %s", name)
	}
	return s.Pools[name], nil
}

func (s *zstatus) all() (out []vdev) {
	for _, v := range s.Vdevs {
		out = append(out, v.leaves()...)
	}
	return out
}

func (s *zstatus) has(d Device) *vdev {
	for _, v := range s.all() {
		if follow(v.Path) == follow(d.path()) {
			return &v
		}
	}
	return nil
}

func (l *Linux) beginZFS(p *Pool, c *Change) error {
	s, err := l.zstatus(p)
	if err != nil {
		return err
	}
	name := zpool(p)
	switch c.What {
	case "add":
		i := slices.IndexFunc(p.Devices, func(d Device) bool {
			return d.Role == "" && d.Info.ZFS != nil && !slices.Contains(c.New, d.ID)
		})
		if i < 0 {
			return errors.New("it has no drive to copy from")
		}
		for _, d := range fresh(p, c) {
			if s.has(d) == nil {
				at, err := link(d)
				if err != nil {
					return err
				}
				if _, err := tool("zpool", "attach", name, strconv.FormatUint(p.Devices[i].Info.ZFS.GUID, 10), at); err != nil {
					return err
				}
			}
		}
	case "replace":
		f := fresh(p, c)
		if len(f) != 1 {
			return errors.New("the new drive isn't there")
		}
		if s.has(f[0]) == nil {
			at, err := link(f[0])
			if err == nil {
				_, err = tool("zpool", "replace", name, c.Device, at)
			}
			return err
		}
	case "remove":
		_, err := tool("zpool", "detach", name, c.Device)
		return err
	}
	return nil
}

// lingers reports whether the old drive has stayed for a while although nothing is being
// copied. ZFS forgets to take it out if the pool was closed right after the copying.
func (l *Linux) lingers(p *Pool, c *Change) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	k := p.Name + " " + c.Device
	since, ok := l.stays[k]
	if ok && time.Since(since) < 15*time.Second {
		return false
	}
	if l.stays == nil {
		l.stays = map[string]time.Time{}
	}
	l.stays[k] = time.Now() // the next try is later
	return ok
}

// part takes out the old drive of a replacement. ZFS refuses that if any data is whole only
// there, and then the copying has to go on.
func (l *Linux) part(p *Pool, c *Change) error {
	_, err := tool("zpool", "detach", zpool(p), c.Device)
	if err == nil {
		return nil
	}
	if _, again := tool("zpool", "resilver", zpool(p)); again != nil {
		return fmt.Errorf("the old drive can't be taken out: %w", errors.Join(err, again))
	}
	return nil
}

func (l *Linux) progressZFS(p *Pool, c *Change) (g Progress, err error) {
	s, err := l.zstatus(p)
	if err != nil {
		return g, err
	}
	in, healthy := 0, true
	for _, d := range fresh(p, c) {
		if v := s.has(d); v != nil {
			in++
			healthy = healthy && v.State == "ONLINE"
		}
	}
	old := slices.ContainsFunc(s.all(), func(v vdev) bool { return c.Device != "" && v.GUID.String() == c.Device })
	if s.Scan.Function == "RESILVER" && s.Scan.State == "SCANNING" {
		total, _ := s.Scan.Total.Float64()
		done, _ := s.Scan.Done.Float64()
		if total > 0 {
			g.Percent = min(99, int(done/total*100))
		}
		g.State = Running
		return g, nil
	}
	switch {
	case c.What == "remove" && !old || c.What != "remove" && in > 0 && healthy && !old:
		g.State, g.Percent = Done, 100
	case c.What != "remove" && in == 0:
		g.State = Never
	case c.What != "remove" && !healthy:
		g.State, g.Why = Failed, "the new drive doesn't work properly"
	case c.What == "replace":
		g.State, g.Percent = Running, 99 // it was filled, and the old one leaves in a moment
		if s.Scan.State != "SCANNING" && l.lingers(p, c) {
			return g, l.part(p, c)
		}
	default:
		g.State = Waiting
	}
	return g, nil
}
