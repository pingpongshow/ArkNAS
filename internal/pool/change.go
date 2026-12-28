package pool

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"arrayinspect/internal/disk"
	"arrayinspect/internal/match"
)

const (
	CmdCreate  Command = "pool create"
	CmdAdd     Command = "pool add"
	CmdReplace Command = "pool replace"
	CmdRemove  Command = "pool remove"
	CmdConvert Command = "pool convert"
)

// Blank is a drive that could become part of a pool.
type Blank struct {
	ID, Serial, Name string
	Bytes            int64    // what its partition will have
	Holds            []string // what would be lost
	Refuse           []string
	// Prepare checks that it's still the same drive, and gives it one partition, whose
	// name it returns. Everything on the drive is lost.
	Prepare func() (node string, err error)
}

// Change is a change of a pool's drives that takes a while. It's in the settings from
// before its beginning until after its end. What is really true is read from the drives'
// own labels, so it can be cut short at any moment.
type Change struct {
	What    string    `toml:"what"` // "add", "replace", "remove" or "convert"
	Old     string    `toml:"old,omitempty"`
	New     []string  `toml:"new,omitempty"`
	Profile string    `toml:"profile,omitempty"` // the profile afterwards
	Began   time.Time `toml:"began"`
	Tries   int       `toml:"tries,omitempty"`

	// Device is how the filesystem calls the old drive: Btrfs' number or ZFS' GUID.
	Device string `toml:"device,omitempty"`
	Stage  string `toml:"stage,omitempty"` // of a change of encryption; see recrypt.go

	// Clear are the drives whose free space still has what was there before the encryption.
	Clear []string `toml:"clear,omitempty"`
}

func (c *Change) String() string {
	switch c.What {
	case "add":
		return "adding " + strings.Join(c.New, " and ")
	case "replace":
		return "replacing " + c.Old + " with " + strings.Join(c.New, "")
	case "remove":
		return "emptying " + c.Old + " before it leaves the pool"
	case "encrypt":
		if c.Stage == stageClear {
			return "overwriting its free space, the last step of its encryption"
		}
		return "encrypting it"
	case "decrypt":
		return "taking its encryption away"
	case "move":
		if c.Stage == moveReady {
			return "copied to " + strings.Join(c.New, "") + ", waiting for the switch"
		}
		return "copying to " + strings.Join(c.New, "")
	}
	return "changing the profile to " + c.Profile
}

// Progress is how far a change is.
type Progress struct {
	State   State
	Percent int
	Why     string // why it failed
}

type State int

const (
	Waiting State = iota // the next part has to be started
	Running
	Done
	Failed
	Never // it was cut short before anything began, and can't be started again
)

// maxTries is how often a change is started again by itself.
const maxTries = 5

// ---- which sizes and profiles are possible

// need is the smallest number of drives of a profile, or 0 if it can't be made here.
func need(fs, profile string) int {
	return map[string]int{"xfs ": 1, "btrfs single": 1, "btrfs raid1": 2, "btrfs raid1c3": 3, "btrfs raid10": 4,
		"zfs ": 1, "zfs mirror": 2, "zfs raidz1": 3, "zfs raidz2": 4, "zfs raidz3": 5}[fs+" "+profile]
}

// standard is the usual profile for a number of drives.
func standard(fs string, n int) string {
	switch {
	case fs == "btrfs" && n == 1:
		return "single"
	case fs == "btrfs":
		return "raid1"
	case fs == "zfs" && n > 1:
		return "mirror"
	}
	return ""
}

// room is how much fits into a pool with these drives, roughly.
func room(fs, profile string, sizes []int64) int64 {
	if len(sizes) == 0 {
		return 0
	}
	var sum int64
	least := int64(math.MaxInt64)
	for _, s := range sizes {
		sum += s
		least = min(least, s)
	}
	copies := func(n int64) int64 { // each piece on n different drives
		s := slices.Sorted(slices.Values(sizes))
		for k := int64(1); k < n && len(s) > 1; k++ { // a drive can't be fuller than the others allow
			big, rest := s[len(s)-1], int64(0)
			for _, x := range s[:len(s)-1] {
				rest += x
			}
			if big*(n-1) > rest {
				s[len(s)-1] = rest / (n - 1)
				slices.Sort(s)
			}
		}
		var t int64
		for _, x := range s {
			t += x
		}
		return t / n
	}
	switch n := int64(len(sizes)); profile {
	case "raid1", "raid10":
		return copies(2)
	case "raid1c3":
		return copies(3)
	case "mirror":
		return least
	case "raidz1", "raidz2", "raidz3":
		return least * (n - int64(profile[5]-'0'))
	}
	return sum
}

// survives is how many drives may fail.
func survives(profile string, n int) int {
	switch profile {
	case "raid1", "raid10", "raidz1":
		return 1
	case "raid1c3", "raidz2":
		return 2
	case "raidz3":
		return 3
	case "mirror":
		return n - 1
	}
	return 0
}

func safety(profile string, n int) string {
	switch k := survives(profile, n); k {
	case 0:
		return "No protection: if a drive of this pool fails, its files are lost"
	case 1:
		return "One drive may fail without losing a file"
	default:
		return fmt.Sprintf("%d drives may fail without losing a file", k)
	}
}

// ---- planning

// blanks finds the new drives, and makes sure that everything on them may be lost.
func (m *Manager) blanks(c Command, a Args, d *draft) (out []*Blank, err error) {
	if len(a.Disks) == 0 {
		return nil, &Refused{c, "say which drives"}
	}
	for _, q := range a.Disks {
		b, err := m.h.Find(q)
		if err != nil {
			return nil, &Refused{c, err.Error()}
		}
		if len(b.Refuse) > 0 {
			return nil, &Refused{c, b.Serial + ": " + strings.Join(b.Refuse, "; ")}
		}
		if slices.ContainsFunc(out, func(x *Blank) bool { return x.Serial == b.Serial }) {
			return nil, &Refused{c, b.Serial + " is named twice"}
		}
		if len(b.Holds) > 0 {
			if !slices.ContainsFunc(a.Erase, func(s string) bool { return strings.EqualFold(s, b.Serial) || s == b.ID }) {
				return nil, &Refused{c, fmt.Sprintf("%s holds %s. If that may be lost, confirm it with the drive's serial number", b.Serial, strings.Join(b.Holds, ", "))}
			}
			d.erases = append(d.erases, fmt.Sprintf("Everything on %s: %s", b.ID, strings.Join(b.Holds, ", ")))
		}
		out = append(out, b)
	}
	return out, nil
}

func idsOf(bs []*Blank) (out []string) {
	for _, b := range bs {
		out = append(out, b.ID)
	}
	return out
}

func (m *Manager) planCreate(a Args) (*draft, error) {
	no := func(f string, x ...any) (*draft, error) { return nil, &Refused{CmdCreate, fmt.Sprintf(f, x...)} }
	if err := valid(a.Name); err != nil {
		return no("%v", err)
	}
	m.mu.Lock()
	pools, known := slices.Clone(m.pools), slices.Clone(m.saved)
	m.mu.Unlock()
	if slices.ContainsFunc(known, func(s Saved) bool { return s.Name == a.Name }) {
		return no("there is a pool named %s already", a.Name)
	}
	if a.FS == "" {
		a.FS = "btrfs"
	}
	if a.FS == "zfs" { // names that ZFS keeps for itself
		for _, w := range []string{"mirror", "raidz", "draid", "spare", "log", "cache", "special", "dedup"} {
			if strings.HasPrefix(a.Name, w) && (a.Name == w || w == "mirror" || w == "raidz" || w == "draid" || w == "spare") {
				return no("ZFS doesn't allow the name %s", a.Name)
			}
		}
	}
	d := &draft{}
	bs, err := m.blanks(CmdCreate, a, d)
	if err != nil {
		return nil, err
	}
	// A pool that was only found on the drives may have the same name if nothing of it is left afterwards.
	for _, p := range pools {
		if p.FS == "zfs" && zpool(&p) == a.Name && (p.Listed || len(p.Missing) > 0 || slices.ContainsFunc(p.Devices, func(x Device) bool {
			return !slices.ContainsFunc(bs, func(b *Blank) bool { return b.Name == x.Drive })
		})) {
			return no("there is a pool named %s already", a.Name)
		}
	}
	profile := a.Profile
	if profile == "" {
		profile = standard(a.FS, len(bs))
	}
	if a.FS == "zfs" && profile == "single" {
		profile = ""
	}
	n := need(a.FS, profile)
	if n == 0 {
		return no("%s can't be made here. Possible are xfs on one drive, btrfs with single, raid1, raid1c3 or raid10, and zfs with mirror, raidz1, raidz2 or raidz3", strings.TrimSpace(a.FS+" "+profile))
	}
	if len(bs) < n {
		return no("%s needs at least %d drives", profile, n)
	}
	if (a.FS == "xfs" || a.FS == "zfs" && profile == "") && len(bs) > 1 {
		return no("that is only possible on one drive. Choose a profile for several")
	}
	var sizes []int64
	for _, b := range bs {
		sizes = append(sizes, b.Bytes)
	}
	d.risks = append(d.risks, safety(profile, len(bs)), "Space for files: about "+size(uint64(room(a.FS, profile, sizes))))
	d.key = slices.Clone(a.Key)
	how := strings.Join(strings.Fields(profile+" "+a.FS), " ")
	if len(d.key) > 0 {
		how = "encrypted " + how
		d.risks = append(d.risks, "Without the key, nobody can ever read this pool again. Keep a copy of it somewhere else")
	}
	p := Pool{Name: a.Name, Listed: true, FS: a.FS, Profile: profile, Vault: len(d.key) > 0, Clean: true}
	d.steps = append(d.steps,
		step{fmt.Sprintf("Erase %s", strings.Join(idsOf(bs), " and ")), func() error {
			m.working(p.Name)
			for _, b := range bs {
				x, err := m.h.Erase(b, d.key)
				if err != nil {
					return errors.Join(err, m.h.Lock(&p))
				}
				p.Devices = append(p.Devices, x)
			}
			return nil
		}},
		step{fmt.Sprintf("Make the pool %s (%s) and open it at /mnt/%s", a.Name, how, a.Name), func() error {
			if err := m.h.Make(&p); err != nil {
				return errors.Join(err, m.h.Lock(&p))
			}
			q, err := m.again(p)
			if err != nil {
				return errors.Join(err, m.h.Lock(&p))
			}
			p = *q
			if err := m.open(&p, false, true); err != nil {
				return errors.Join(err, m.h.Lock(&p))
			}
			return nil
		}},
		step{"Remember it, and open it at every start", func() error {
			err := m.store(func(ss []Saved) []Saved { return append(ss, m.newly(&p)) })
			if err != nil {
				err = errors.Join(err, m.h.Shut(&p))
			}
			return err
		}})
	return d, nil
}

// changeable finds an open pool whose drives can be changed now.
func (m *Manager) changeable(c Command, a Args) (*Pool, *View, error) {
	p, v, err := m.steady(c, a)
	if err == nil && p.FS != "btrfs" && p.FS != "zfs" {
		return nil, nil, &Refused{c, fmt.Sprintf("%s: %s always has exactly one drive. Make a new pool and copy the files", p.Name, p.FS)}
	}
	return p, v, err
}

// steady finds an open pool that nothing else is being done with.
func (m *Manager) steady(c Command, a Args) (*Pool, *View, error) {
	p, err := m.named(c, a)
	if err != nil {
		return nil, nil, err
	}
	no := func(f string, x ...any) (*Pool, *View, error) {
		return nil, nil, &Refused{c, p.Name + ": " + fmt.Sprintf(f, x...)}
	}
	if ch := m.changing(p.Name); ch != nil {
		return no("it's being changed already (%s)", ch)
	}
	if m.h.Where(p) == "" {
		return no("open it first")
	}
	if m.entry(p.Name).Scrub.running() {
		return no("a scrub is running. Wait for its end, or stop it")
	}
	if c := m.condition(p.Name); c.Grade == Dead {
		return no("it has failed: %s", c.Text)
	}
	v, err := m.h.Usage(p)
	if err != nil {
		return nil, nil, err
	}
	if p.FS == "btrfs" && v.Profile != "" {
		p.Profile = v.Profile
	}
	return p, v, nil
}

func (m *Manager) changing(name string) *Change {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.saved {
		if s.Name == name {
			return s.Change
		}
	}
	return nil
}

// data are the devices with files, without those that only speed things up.
func (p *Pool) data() (out []Device) {
	for _, d := range p.Devices {
		if d.Role == "" {
			out = append(out, d)
		}
	}
	return out
}

func bytesOf(ds []Device) (out []int64) {
	for _, d := range ds {
		out = append(out, d.Bytes)
	}
	return out
}

// sameKey makes sure that a new drive of an encrypted pool gets the pool's own key.
func (m *Manager) sameKey(c Command, p *Pool, a Args, d *draft) error {
	if !p.Vault {
		return nil
	}
	if len(a.Key) == 0 {
		return &Refused{c, p.Name + " is encrypted, so its key is needed"}
	}
	if err := m.h.Fits(p, a.Key); err != nil {
		return &Refused{c, p.Name + ": " + err.Error()}
	}
	d.key = slices.Clone(a.Key)
	return nil
}

// begin makes the steps that start a change.
func (m *Manager) begin(d *draft, p *Pool, bs []*Blank, c *Change, what string) *draft {
	q := *p
	var fresh []Device
	if len(bs) > 0 {
		d.steps = append(d.steps, step{"Erase " + strings.Join(idsOf(bs), " and "), func() error {
			m.working(q.Name)
			for _, b := range bs {
				x, err := m.h.Erase(b, d.key)
				if err != nil {
					return errors.Join(err, m.h.Lock(&Pool{Devices: fresh}))
				}
				fresh = append(fresh, x)
			}
			return nil
		}})
	}
	d.steps = append(d.steps, step{what + ". The pool can be used meanwhile", func() error {
		m.working(q.Name)
		c.Began = m.Now().UTC().Truncate(time.Second)
		if err := m.setChange(q.Name, c); err != nil {
			return errors.Join(err, m.h.Lock(&Pool{Devices: fresh}))
		}
		q.Devices = append(slices.Clone(q.Devices), fresh...)
		if err := m.h.Begin(&q, c); err != nil {
			return errors.Join(err, m.abandon(&q, c, ""))
		}
		return nil
	}})
	return d
}

func (m *Manager) setChange(name string, c *Change) error {
	return m.store(func(ss []Saved) []Saved {
		for i := range ss {
			if ss[i].Name == name {
				ss[i].Change = c
			}
		}
		return ss
	})
}

func (m *Manager) planAdd(a Args) (*draft, error) {
	p, _, err := m.changeable(CmdAdd, a)
	if err != nil {
		return nil, err
	}
	no := func(f string, x ...any) (*draft, error) {
		return nil, &Refused{CmdAdd, p.Name + ": " + fmt.Sprintf(f, x...)}
	}
	if p.Degraded {
		return no("a drive is missing. Replace it first")
	}
	d := &draft{}
	bs, err := m.blanks(CmdAdd, a, d)
	if err != nil {
		return nil, err
	}
	if err := m.sameKey(CmdAdd, p, a, d); err != nil {
		return nil, err
	}
	c := &Change{What: "add", New: idsOf(bs), Profile: p.Profile}
	have := p.data()
	sizes := bytesOf(have)
	for _, b := range bs {
		sizes = append(sizes, b.Bytes)
	}
	what := "Add the new drives and spread the files over all of them"
	if p.FS == "zfs" {
		if len(have) == 1 {
			c.Profile = "mirror"
		}
		if a.Profile != "" && a.Profile != c.Profile {
			return no("a ZFS pool can't change to %s. Make a new pool and copy the files", a.Profile)
		}
		if c.Profile != "mirror" || mirrors(have) > 1 {
			return no("this ZFS pool can't take single drives. Make a new pool and copy the files")
		}
		for _, b := range bs {
			if b.Bytes < slices.Min(bytesOf(have)) {
				return no("%s is smaller than the drives of the pool", b.Serial)
			}
		}
		what = "Copy all files to the new drives, so that each has everything"
	} else {
		if a.Profile != "" {
			c.Profile = a.Profile
		} else if len(have) == 1 {
			c.Profile = "raid1"
		}
		if n := need("btrfs", c.Profile); n == 0 || n > len(sizes) {
			return no("%s isn't possible with %s", c.Profile, drives(len(sizes)))
		}
	}
	d.risks = append(d.risks, safety(c.Profile, len(sizes)), "Space for files afterwards: about "+size(uint64(room(p.FS, c.Profile, sizes))), "It may take hours. It goes on after a restart", oldStick)
	return m.begin(d, p, bs, c, what), nil
}

// mirrors counts the groups of a ZFS pool.
func mirrors(ds []Device) int {
	t := map[uint64]bool{}
	for _, d := range ds {
		if z := d.Info.ZFS; z != nil {
			t[z.TopGUID] = true
		}
	}
	return len(t)
}

// which finds the drive that is meant, or the only missing one.
func (p *Pool) which(q string) (id string, d *Device) {
	for i, x := range p.Devices {
		if x.ID == q || q != "" && strings.HasSuffix(strings.ToLower(x.ID), "_"+strings.ToLower(q)) {
			return x.ID, &p.Devices[i]
		}
	}
	for _, x := range p.Missing {
		if x == q || q == "" && len(p.Missing) == 1 || q != "" && strings.HasSuffix(strings.ToLower(x), "_"+strings.ToLower(q)) {
			return x, nil
		}
	}
	return "", nil
}

// letIn lets an old drive of a pool be found like a drive that nobody uses, until the
// returned function is called.
func (m *Manager) letIn(id string) func() {
	set := func(s string) { m.mu.Lock(); m.allow = s; m.mu.Unlock() }
	set(id)
	return func() { set("") }
}

func (m *Manager) planReplace(a Args) (*draft, error) {
	p, _, err := m.changeable(CmdReplace, a)
	if err != nil {
		return nil, err
	}
	no := func(f string, x ...any) (*draft, error) {
		return nil, &Refused{CmdReplace, p.Name + ": " + fmt.Sprintf(f, x...)}
	}
	id, old := p.which(a.Old)
	if id == "" {
		return no("say which of its drives is replaced")
	}
	if old != nil && old.Role != "" {
		return no("%s is for %s. Such drives can't be replaced here yet", id, old.Role)
	}
	if old == nil && a.Old == "" {
		a.Old = id
	}
	if len(a.Disks) != 1 {
		return no("say which drive takes its place")
	}
	if old != nil && old.Boot {
		return no("%s also holds a system to start from, which would be missing afterwards", id)
	}
	d := &draft{}
	renew := old == nil && slices.Contains(p.Old, id) && len(a.Disks[0]) > 0 && strings.HasSuffix(strings.ToLower(id), "_"+strings.ToLower(a.Disks[0]))
	if renew {
		defer m.letIn(id)()
	}
	bs, err := m.blanks(CmdReplace, a, d)
	if err != nil {
		return nil, err
	}
	if renew && bs[0].ID == id {
		erase := bs[0].Prepare
		bs[0].Prepare = func() (string, error) { defer m.letIn(id)(); return erase() }
	}
	if err := m.sameKey(CmdReplace, p, a, d); err != nil {
		return nil, err
	}
	c := &Change{What: "replace", Old: id, New: idsOf(bs), Profile: p.Profile}
	if old != nil && bs[0].Bytes < old.Bytes {
		return no("%s is smaller than the drive it replaces", bs[0].Serial)
	}
	if c.Device, err = m.h.Number(p, old); err != nil {
		return no("%v", err)
	}
	if old == nil {
		d.risks = append(d.risks, "Until it has ended, a failure of another drive may lose files")
	} else {
		d.risks = append(d.risks, "The old drive stays connected until it has ended. Its contents are useless afterwards")
	}
	d.risks = append(d.risks, "It may take hours. It goes on after a restart", oldStick)
	return m.begin(d, p, bs, c, "Copy to the new drive what "+id+" holds, or should hold"), nil
}

func (m *Manager) planRemove(a Args) (*draft, error) {
	p, v, err := m.changeable(CmdRemove, a)
	if err != nil {
		return nil, err
	}
	no := func(f string, x ...any) (*draft, error) {
		return nil, &Refused{CmdRemove, p.Name + ": " + fmt.Sprintf(f, x...)}
	}
	id, old := p.which(a.Old)
	switch {
	case a.Old == "" || id == "":
		return no("say which of its drives is removed")
	case old == nil:
		return no("%s is missing. Replace it, or plug it in again", id)
	case p.Degraded:
		return no("a drive is missing. Replace it first")
	case old.Role != "":
		return no("%s is for %s. Such drives can't be removed here yet", id, old.Role)
	}
	var left []Device
	for _, x := range p.data() {
		if x.ID != id {
			left = append(left, x)
		}
	}
	if len(left) == 0 {
		return no("it's the only drive")
	}
	c := &Change{What: "remove", Old: id, Profile: p.Profile}
	if p.FS == "zfs" {
		if strings.HasPrefix(p.Profile, "raidz") || old.Info.ZFS != nil && strings.HasPrefix(old.Info.ZFS.Tree.Type, "raidz") {
			return no("ZFS can't make a RAID-Z group smaller. Make a new pool and copy the files")
		}
		if mirrors(p.data()) > 1 {
			return no("it has several groups of drives, so none can be removed")
		}
		if len(left) == 1 {
			c.Profile = ""
		}
	} else {
		if a.Profile != "" {
			c.Profile = a.Profile
		}
		if n := need("btrfs", c.Profile); n == 0 || n > len(left) {
			return no("%s isn't possible with %s. Choose another profile, such as %s", c.Profile, drives(len(left)), standard("btrfs", len(left)))
		}
	}
	after := room(p.FS, c.Profile, bytesOf(left))
	if p.FS == "btrfs" && v.Used+v.Used/20 > uint64(after) {
		return no("its files (%s) don't fit on the drives that stay (about %s)", size(v.Used), size(uint64(after)))
	}
	if survives(c.Profile, len(left)) < survives(p.Profile, len(p.data())) {
		if a.Profile == "" && p.FS == "btrfs" {
			return no("%s. If that's all right, name the profile %s", safety(c.Profile, len(left)), c.Profile)
		}
	}
	if c.Device, err = m.h.Number(p, old); err != nil {
		return no("%v", err)
	}
	d := &draft{risks: []string{safety(c.Profile, len(left)), "Space for files afterwards: about " + size(uint64(after)), "The drive can be unplugged when it has ended, not before"}}
	what := "Move what is on " + id + " to the others, and take it out of the pool"
	if p.FS == "zfs" {
		what = "Take " + id + " out of the mirror"
	}
	return m.begin(d, p, nil, c, what), nil
}

func (m *Manager) planConvert(a Args) (*draft, error) {
	p, v, err := m.changeable(CmdConvert, a)
	if err != nil {
		return nil, err
	}
	no := func(f string, x ...any) (*draft, error) {
		return nil, &Refused{CmdConvert, p.Name + ": " + fmt.Sprintf(f, x...)}
	}
	if p.FS != "btrfs" {
		return no("only Btrfs can change its profile. A ZFS mirror begins when a drive is added, and ends when one is removed")
	}
	if p.Degraded {
		return no("a drive is missing. Replace it first")
	}
	ds := p.data()
	if n := need("btrfs", a.Profile); n == 0 || n > len(ds) {
		return no("%q isn't possible with %s", a.Profile, drives(len(ds)))
	}
	if a.Profile == p.Profile {
		return no("it has this profile already")
	}
	after := room("btrfs", a.Profile, bytesOf(ds))
	if v.Used+v.Used/20 > uint64(after) {
		return no("its files (%s) don't fit with %s (about %s)", size(v.Used), a.Profile, size(uint64(after)))
	}
	d := &draft{risks: []string{safety(a.Profile, len(ds)), "Space for files afterwards: about " + size(uint64(after)), "It may take hours. It goes on after a restart"}}
	return m.begin(d, p, nil, &Change{What: "convert", Profile: a.Profile}, "Write all files again as "+a.Profile), nil
}

// ---- until it has ended

// versions are the sets of drives that a pool may have while a change is going on.
func (s Saved) versions() []Saved {
	c := s.Change
	if c == nil || c.moves() { // a move changes the drive only at its end
		return []Saved{s}
	}
	with, without := s, s
	with.Drives = slices.Clone(s.Drives)
	drop := func(s Saved) Saved {
		s.Drives = slices.DeleteFunc(slices.Clone(s.Drives), func(d SavedDrive) bool { return d.ID == c.Old })
		return s
	}
	if slices.Contains(c.New, c.Old) { // it takes its own place
		return []Saved{s, drop(without)}
	}
	// From what it will be in the end to what it was.
	var out []Saved
	for n := len(c.New); n > 0; n-- {
		with.Drives = slices.Clone(s.Drives)
		for _, id := range c.New[:n] {
			with.Drives = append(with.Drives, SavedDrive{ID: id})
		}
		out = append(out, drop(with), with)
	}
	return append(out, drop(without), without)
}

// settle chooses for every pool the version that its drives' labels agree with.
func settle(ds []Drive, ss []Saved) []Pool {
	pick := slices.Clone(ss)
	for i, s := range ss {
		best := -1
		for _, v := range s.versions() {
			try := slices.Clone(pick)
			try[i] = v
			for _, p := range Arrange(ds, known(try)) {
				if !p.Listed || p.Name != s.Name {
					continue
				}
				n := 1
				locked := 0
				for _, d := range p.Devices {
					if d.Info.Type == "luks" {
						locked++
					}
				}
				if locked > 0 && locked == len(p.Devices) && len(p.Problems) == 0 { // no label can be read yet, so every drive has to be unlocked
					n = 10 + locked
				} else if len(p.Problems) == 0 && locked == 0 {
					if n = 2; !p.Degraded {
						n = 3
					}
				}
				if n >= best && (n > best || n < 3) { // if none is right, then what it was
					best, pick[i] = n, v
				}
			}
		}
	}
	return Arrange(ds, known(pick))
}

// Tick goes on with every change that takes a while. News is something to tell people.
func (m *Manager) Tick() (news []string, err error) {
	if !m.change.TryLock() {
		return nil, nil
	}
	defer m.change.Unlock()
	defer func() {
		if len(news) > 0 {
			err = errors.Join(err, m.happened(news))
		}
	}()
	if m.stale() { // the list has to be right before anything is judged by it
		if err = m.look(); err != nil {
			return nil, err
		}
	}
	// Somebody who asks for the list may have been the first to read the drives again.
	m.mu.Lock()
	seen, ps := m.seen, m.pools
	again := m.joined != seen
	m.joined = seen
	m.mu.Unlock()
	if again {
		for _, p := range ps {
			if p.Listed && m.h.Where(&p) != "" {
				if e := m.h.Rejoin(&p); e != nil {
					err = errors.Join(err, fmt.Errorf("pool %s: %w", p.Name, e))
				}
			}
		}
	}
	m.watch()
	m.mu.Lock()
	ss := slices.Clone(m.saved)
	m.mu.Unlock()
	for _, s := range ss {
		m.mu.Lock()
		away := m.away[s.Name]
		m.mu.Unlock()
		if p := m.get(s.Name); away && p != nil && m.h.Where(p) == "" {
			n, e := m.conclude(p, Change{What: "decrypt"})
			if n != "" {
				news = append(news, "pool "+s.Name+": "+n)
			}
			err = errors.Join(err, e)
			continue
		}
		if s.Change == nil {
			if p := m.get(s.Name); p != nil && m.h.Where(p) != "" {
				n, e := m.tend(p)
				if n != "" {
					news = append(news, "pool "+s.Name+": "+n)
				}
				if e != nil {
					err = errors.Join(err, fmt.Errorf("pool %s: %w", s.Name, e))
				}
			}
			continue
		}
		p := m.get(s.Name)
		if s.Change.moves() {
			if p == nil || m.h.Where(p) == "" {
				continue
			}
			n, e := m.moveOn(p, *s.Change)
			if n != "" {
				news = append(news, "pool "+s.Name+": "+n)
			}
			if e != nil {
				err = errors.Join(err, fmt.Errorf("pool %s: %w", s.Name, e))
			}
			continue
		}
		if s.Change.recrypts() {
			if p == nil || m.h.Where(p) == "" {
				continue
			}
			n, e := m.turning(p, *s.Change)
			if n != "" {
				news = append(news, "pool "+s.Name+": "+n)
			}
			if e != nil {
				err = errors.Join(err, fmt.Errorf("pool %s: %w", s.Name, e))
			}
			continue
		}
		if p != nil && slices.ContainsFunc(s.Change.New, func(id string) bool {
			return !slices.ContainsFunc(p.Devices, func(d Device) bool { return d.ID == id })
		}) { // its label is written only after the work has begun
			if e := m.look(); e != nil {
				err = errors.Join(err, e)
				continue
			}
			p = m.get(s.Name)
		}
		if p == nil || m.h.Where(p) == "" {
			continue
		}
		n, e := m.advance(p, *s.Change)
		if n != "" {
			news = append(news, "pool "+s.Name+": "+n)
		}
		if e != nil {
			err = errors.Join(err, fmt.Errorf("pool %s: %w", s.Name, e))
		}
	}
	return news, err
}

func (m *Manager) advance(p *Pool, c Change) (string, error) {
	g, err := m.h.Progress(p, &c)
	if err != nil {
		return "", err
	}
	m.mu.Lock()
	m.progress[p.Name] = g
	m.mu.Unlock()
	switch g.State {
	case Running:
		return "", nil
	case Waiting:
		if c.Tries++; c.Tries > maxTries {
			return c.String() + " was given up", m.abandon(p, &c, "it was started again several times, and never reached its end")
		}
		if err := m.setChange(p.Name, &c); err != nil {
			return "", err
		}
		return "", m.h.Begin(p, &c)
	case Failed, Never:
		why := g.Why
		if why == "" {
			why = "it was cut short before it really began"
		}
		return c.String() + " failed: " + why, m.abandon(p, &c, why)
	}
	if err := m.h.End(p, &c); err != nil {
		return "", err
	}
	if err := m.settled(p, &c, true); err != nil {
		return "", err
	}
	m.say(p.Name, "")
	if c.What == "replace" && p.FS == "btrfs" {
		// If the pool was closed or the power failed meanwhile, the new drive may hold old blocks in
		// places, seen with Linux 6.18. Every file is still right through the other copy, but only
		// reading all of it finds and repairs them.
		if err := m.scrub(p, &Scrub{Began: m.Now().UTC().Truncate(time.Second), By: "replace"}); err != nil {
			return c.String() + " has ended", fmt.Errorf("the new drive couldn't be checked: %w", err)
		}
		return c.String() + " has ended. All of it is read once more now, to be sure", nil
	}
	return c.String() + " has ended", nil
}

// abandon forgets a change that can't reach its end. The pool stays as its labels say.
func (m *Manager) abandon(p *Pool, c *Change, why string) error {
	if why != "" {
		m.say(p.Name, c.String()+" failed: "+why)
	}
	return m.settled(p, c, false)
}

// settled writes down which drives the pool has now, as their labels say.
func (m *Manager) settled(p *Pool, c *Change, done bool) error {
	old := p.Devices
	if err := m.look(); err != nil {
		return err
	}
	q := m.get(p.Name)
	if q == nil || len(q.Problems) > 0 {
		return fmt.Errorf("it isn't clear which drives belong to it now: %s", strings.Join(q.problems(), "; "))
	}
	if done && c.Old != "" && !slices.Contains(c.New, c.Old) && slices.ContainsFunc(q.Devices, func(d Device) bool { return d.ID == c.Old }) {
		return fmt.Errorf("%s still has the pool's label, so this isn't over yet", c.Old)
	}
	// Those that left can't be written any more. That comes before the change is noted as ended, so that a
	// crash in between leaves nothing unlocked.
	var gone []Device
	for _, d := range old {
		if !slices.ContainsFunc(q.Devices, func(x Device) bool { return x.Node == d.Node }) {
			gone = append(gone, d)
		}
	}
	// After a restart of the daemon, a drive that has left isn't known as one of the pool's
	// any more, but it may still be unlocked.
	ds, end, err := m.h.Drives()
	if err != nil {
		return err
	}
	for _, id := range append([]string{c.Old}, c.New...) {
		for _, d := range ds {
			if id == "" || len(match.Find(id, []*disk.Disk{d.Disk})) == 0 {
				continue
			}
			for _, x := range d.On {
				same := func(y Device) bool { return x.Node == y.Node }
				if x.Vault && !slices.ContainsFunc(q.Devices, same) && !slices.ContainsFunc(gone, same) {
					gone = append(gone, x)
				}
			}
		}
	}
	end()
	locked := m.h.Lock(&Pool{Devices: gone})
	err = m.store(func(ss []Saved) []Saved {
		for i, s := range ss {
			if s.Name != p.Name {
				continue
			}
			x := saved(q)
			x.Start, x.Profile, x.Since, x.Scrub, x.Trimmed = s.Start, s.Profile, s.Since, s.Scrub, s.Trimmed
			if done {
				x.Profile = c.Profile
			}
			for _, id := range q.Missing { // still expected
				if slices.ContainsFunc(s.Drives, func(d SavedDrive) bool { return d.ID == id }) {
					x.Drives = append(x.Drives, SavedDrive{ID: id})
				}
			}
			ss[i] = x
		}
		return ss
	})
	if err != nil {
		return err
	}
	m.mu.Lock()
	delete(m.progress, p.Name)
	m.mu.Unlock()
	return errors.Join(locked, m.look())
}

func (p *Pool) problems() []string {
	if p == nil {
		return []string{"it can't be found"}
	}
	return p.Problems
}

const oldStick = "If the pool came from Unraid: the old stick doesn't know of this. Afterwards, don't start Unraid with it before you have corrected its settings"
