package pool

import (
	"encoding/binary"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"arrayinspect/internal/disk"
	"arrayinspect/internal/guard"
	"arrayinspect/internal/luks"
	"arrayinspect/internal/mnt"
	"arrayinspect/internal/unraidcfg"
)

func (l *Linux) folder(p *Pool) string { return filepath.Join(l.Mnt, p.Name) }

// note is where it's remembered which pool was opened on which device. When its drive is
// gone, nothing else tells it.
func (l *Linux) note(p *Pool) string { return filepath.Join(l.Run, p.Name+".open") }

// fsid asks a mounted Btrfs which one it is.
func fsid(dir string) string {
	f, err := os.Open(dir)
	if err != nil {
		return ""
	}
	defer f.Close()
	var b [1024]byte                                                                                               // largest device number, number of devices, and the ID
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), 0x8400941f, uintptr(unsafe.Pointer(&b[0]))); e != 0 { // BTRFS_IOC_FS_INFO
		return ""
	}
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[16:20], b[20:22], b[22:24], b[24:26], b[26:32])
}

// sweep closes encrypted devices whose drive was unplugged.
func sweep() {
	ms, _ := filepath.Glob("/dev/mapper/" + mapper("*"))
	for _, m := range ms {
		node := strings.TrimPrefix(m, "/dev/mapper/"+mapper(""))
		if !here(Device{Node: node}) {
			luks.Run(nil, "close", filepath.Base(m)) // fails if it's still in use
		}
	}
}

// release lets the pool's partitions be written. Every other partition of the same
// drives, such as one to start a computer from, stays locked.
func release(p *Pool) error {
	for _, d := range p.Devices {
		if err := guard.UnlockPart(d.Drive, d.Node); err != nil {
			return fmt.Errorf("%s: %w", d.ID, err)
		}
	}
	return nil
}

// hold makes the pool's drives read-only again.
func hold(p *Pool) (err error) {
	for _, d := range p.Devices {
		err = errors.Join(err, guard.LockNew(d.Drive))
	}
	return err
}

func (l *Linux) Open(p *Pool, degraded, force bool) (notes []string, err error) {
	if len(p.Problems) > 0 || p.Locked || p.Degraded && !degraded {
		return nil, errors.New("it isn't ready to be opened")
	}
	taken, err := l.taken() // once more: the array may have changed since the plan
	if err != nil {
		return nil, err
	}
	for _, d := range p.Devices {
		if taken[d.Drive] {
			return nil, fmt.Errorf("%s belongs to the array now", d.ID)
		}
	}
	sweep()
	dir := l.folder(p)
	if mounted(dir) {
		return nil, fmt.Errorf("something is mounted at %s already", dir)
	}
	if err := mnt.Make(dir); os.IsExist(err) {
		// Files in an empty folder's place would be hidden, or be taken for the pool's.
		if es, err := os.ReadDir(dir); err != nil || len(es) > 0 {
			return nil, errors.Join(fmt.Errorf("the folder %s isn't empty", dir), err)
		}
	} else if err != nil {
		return nil, err
	}
	if err := release(p); err != nil {
		return nil, errors.Join(err, hold(p))
	}
	switch p.FS {
	case "xfs", "ext4":
		_, err = tool("mount", "-t", p.FS, "-o", "noatime", p.Devices[0].path(), dir)
	case "btrfs":
		var o string
		if o, err = btrfs(p); err == nil {
			if p.Degraded {
				o += ",degraded"
			}
			_, err = tool("mount", "-t", "btrfs", "-o", "noatime"+o, p.Devices[0].path(), dir)
		}
	case "zfs":
		notes, err = l.openZFS(p, dir, force)
	default:
		err = fmt.Errorf("%s can't be opened", p.FS)
	}
	if err != nil {
		mnt.Drop(dir) // only if it's empty and nothing is mounted there
		return nil, errors.Join(err, hold(p))
	}
	if err := os.MkdirAll(l.Run, 0o700); err == nil {
		os.WriteFile(l.note(p), []byte(p.UUID+" "+mnt.Table()[dir]), 0o600)
	}
	return notes, nil
}

// link gives a drive a name that stays the same. ZFS looks for its drives by name, but
// the kernel may call one differently when it comes back, or give its name to another.
func link(d Device) (string, error) {
	const dir = "/dev/arknas"
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	at := filepath.Join(dir, strings.ReplaceAll(d.ID, "/", "_")+"-part"+strings.TrimLeft(strings.TrimPrefix(d.Node, d.Drive), "p"))
	if now, err := os.Readlink(at); err == nil && now == d.path() {
		return at, nil
	}
	os.Remove(at + ".new")
	if err := os.Symlink(d.path(), at+".new"); err != nil {
		return "", err
	}
	return at, os.Rename(at+".new", at)
}

// openZFS imports a pool, and mounts only what belongs below its own folder. Where a
// dataset is mounted is stored in the pool, so it could also be a system folder.
func (l *Linux) openZFS(p *Pool, dir string, force bool) (notes []string, err error) {
	if err := zfsModule(); err != nil {
		return nil, err
	}
	name := zpool(p)
	if out, err := tool("zpool", "list", "-H", "-o", "name"); err != nil {
		return nil, err
	} else if slices.Contains(strings.Fields(out), name) {
		return nil, fmt.Errorf("another ZFS pool named %q is open", name)
	}
	a := []string{"import", "-N", "-o", "cachefile=none"}
	for _, d := range p.Devices {
		at, err := link(d)
		if err != nil {
			return nil, err
		}
		a = append(a, "-d", at)
	}
	if force {
		a = append(a, "-f")
	}
	if _, err := tool("zpool", append(a, p.UUID)...); err != nil {
		return nil, err
	}
	if notes, err = l.mountZFS(name, dir); err == nil && !mounted(dir) {
		err = fmt.Errorf("none of its datasets belongs at %s", dir)
	}
	if err != nil {
		_, e := tool("zpool", "export", name)
		return nil, errors.Join(err, e)
	}
	return notes, nil
}

func (l *Linux) mountZFS(name, dir string) (notes []string, err error) {
	out, err := tool("zfs", "list", "-H", "-r", "-t", "filesystem", "-o", "mountpoint,canmount,keystatus,name", name)
	if err != nil {
		return nil, err
	}
	var sets [][]string
	for _, x := range strings.Split(out, "\n") {
		if f := strings.SplitN(x, "\t", 4); len(f) == 4 {
			sets = append(sets, f)
		}
	}
	slices.SortStableFunc(sets, func(a, b []string) int { return strings.Compare(a[0], b[0]) }) // outer folders first
	for _, f := range sets {
		at, can, key, set := f[0], f[1], f[2], f[3]
		switch {
		case can != "on" || at == "none" || at == "legacy":
		case at != dir && !strings.HasPrefix(at, dir+"/"):
			notes = append(notes, fmt.Sprintf("the dataset %s wants to be at %s, outside of its pool, so it isn't mounted", set, at))
		case key == "unavailable":
			notes = append(notes, fmt.Sprintf("the dataset %s is encrypted with a key of its own, so it isn't mounted", set))
		default:
			if _, err := tool("zfs", "mount", set); err != nil {
				return nil, err
			}
		}
	}
	return notes, nil
}

// Module loads ZFS, and keeps its memory within the limit.
func Module() error { return zfsModule() }

func zfsModule() error {
	if _, err := os.Stat("/sys/module/zfs"); err == nil {
		return nil
	}
	if _, err := tool("modprobe", "zfs"); err != nil {
		return err
	}
	memory.apply()
	return nil
}

// memory is how much of it ZFS may use for files that were read lately.
var memory limit

type limit struct {
	mu      sync.Mutex
	percent int
	set     bool // it isn't ZFS's own choice any more
}

// Memory says how many percent that are. 0 is ZFS's own choice.
func Memory(percent int) {
	memory.mu.Lock()
	memory.percent = percent
	memory.mu.Unlock()
	memory.apply()
}

func (l *limit) apply() {
	const file = "/sys/module/zfs/parameters/zfs_arc_max"
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, err := os.Stat(file); err != nil || l.percent == 0 && !l.set {
		return
	}
	var s syscall.Sysinfo_t
	if syscall.Sysinfo(&s) != nil {
		return
	}
	if err := os.WriteFile(file, []byte(strconv.FormatUint(arc(uint64(s.Totalram)*uint64(s.Unit), l.percent), 10)), 0o644); err != nil {
		log.Print("ZFS doesn't take the limit for its memory: ", err)
		return
	}
	l.set = l.percent != 0
}

func (l *Linux) Shut(p *Pool) error {
	dir := l.folder(p)
	if l.Where(p) == "" {
		return errors.New("it isn't open")
	}
	defer mnt.Leaving(dir)()
	well := l.Watch(p).Grade != Dead
	if p.FS == "zfs" {
		wait := 5 * time.Minute
		if !well { // perhaps the drives are back, and maybe under other names
			wait = 30 * time.Second
			for _, d := range p.Devices {
				if guard.UnlockPart(d.Drive, d.Node) == nil {
					link(d)
				}
			}
			within(30*time.Second, func() error { _, err := tool("zpool", "clear", zpool(p)); return err })
		}
		var err error
		for range 10 { // programs may need a moment to go
			err = within(wait, func() error { _, err := tool("zpool", "export", zpool(p)); return err })
			if err == nil || err == errSlow {
				break
			}
			time.Sleep(200 * time.Millisecond)
		}
		if err != nil && !well {
			return fmt.Errorf("ZFS can't let go of a pool whose drives are gone (%w). Connect them again, or restart the server", err)
		} else if err != nil {
			return fmt.Errorf("%w. In use by %s", err, who(dir, zpool(p)))
		}
	} else {
		if _, err := tool("sync", "-f", dir); err != nil && well {
			return err
		}
		var err error
		for range 10 {
			if err = syscall.Unmount(dir, 0); !errors.Is(err, syscall.EBUSY) {
				break
			}
			if p.FS == "btrfs" {
				l.pause(p)
			}
			time.Sleep(200 * time.Millisecond)
		}
		if err != nil {
			if p.FS == "btrfs" { // it may have been stopped for nothing
				tool("mount", "-o", "remount,rw", dir)
			}
			return fmt.Errorf("it can't be unmounted (%w). In use by %s", err, who(dir, ""))
		}
	}
	mnt.Drop(dir) // an empty folder might be mistaken for the pool
	os.Remove(l.note(p))
	l.rest(p)
	sweep()
	return l.Lock(p) // also forgets the keys
}

// Rejoin lets ZFS use a drive again that was away. It copies only what was written since.
// Btrfs can't do that while it's open: see Pool.Old.
func (l *Linux) Rejoin(p *Pool) error {
	if p.FS != "zfs" {
		return nil
	}
	s, err := l.zstatus(p)
	if err != nil {
		return err
	}
	var bad []error
	for _, v := range s.all() {
		for _, d := range p.Devices {
			if z := d.Info.ZFS; z == nil || v.State == "ONLINE" || strconv.FormatUint(z.GUID, 10) != v.GUID.String() {
				continue
			}
			if d.Vault && !opened(d.Node) {
				continue // it needs the key first
			}
			if err := guard.UnlockPart(d.Drive, d.Node); err != nil {
				bad = append(bad, err)
			} else if _, err := link(d); err != nil {
				bad = append(bad, err)
			} else if _, err := tool("zpool", "online", zpool(p), v.GUID.String()); err != nil {
				bad = append(bad, fmt.Errorf("%s is back, but ZFS doesn't use it yet. Close the pool and open it again (%w)", d.ID, err))
			}
		}
	}
	return errors.Join(bad...)
}

// pause stops long work of Btrfs, which keeps the pool in use. Making it read-only does
// that, and only works if no program is writing. Btrfs goes on when it's opened again.
func (l *Linux) pause(p *Pool) {
	if busy, _, _ := l.busy(p, "scrub"); busy { // it's begun again when the pool is open
		say("btrfs", "scrub", "cancel", l.folder(p))
	}
	if busy, _, _ := l.busy(p, "trim"); busy {
		say("systemctl", "stop", unitOf(p, "trim"))
	}
	if busy, _, _ := l.working(p); busy {
		if _, err := tool("mount", "-o", "remount,ro", l.folder(p)); err == nil {
			say("btrfs", "device", "remove", "cancel", l.folder(p))
		}
	}
}

// who lists what keeps a pool from closing.
func who(dir, zpool string) string {
	us := slices.DeleteFunc(mnt.Users(dir), func(s string) bool { // its own datasets
		at, isMount := strings.CutPrefix(s, "the filesystem at ")
		d := mnt.Table()[at]
		return isMount && zpool != "" && (d == zpool || strings.HasPrefix(d, zpool+"/"))
	})
	if len(us) == 0 {
		return "something unknown"
	}
	return strings.Join(us, ", ")
}

// Where makes sure that what is mounted there is this pool.
func (l *Linux) Where(p *Pool) string {
	dir := l.folder(p)
	d, ok := mnt.Table()[dir]
	if !ok {
		return ""
	}
	if p.FS == "zfs" {
		if n, _, _ := strings.Cut(d, "/"); n == zpool(p) {
			return dir
		}
		return ""
	}
	if p.FS == "btrfs" { // its device there may be one that has been unplugged
		if u := fsid(dir); u != "" {
			if u == p.UUID {
				return dir
			}
			return ""
		}
	}
	if b, err := os.ReadFile(l.note(p)); err == nil && p.UUID != "" && string(b) == p.UUID+" "+d {
		return dir
	}
	for _, x := range p.Devices { // Btrfs shows any one of them
		a, e1 := filepath.EvalSymlinks(x.path())
		b, e2 := filepath.EvalSymlinks(d)
		if e1 == nil && e2 == nil && a == b {
			return dir
		}
	}
	return ""
}

func (l *Linux) Usage(p *Pool) (*View, error) {
	v := &View{Root: l.folder(p)}
	return v, l.read(p, v)
}

// Ours compares the label of a ZFS pool with this computer's own number. The other
// filesystems don't say who used them, and they repair themselves when they're opened.
func (l *Linux) Ours(p *Pool) bool {
	if p.FS != "zfs" {
		return l.opened(p.UUID)
	}
	b, err := os.ReadFile("/etc/hostid")
	if err != nil || len(b) != 4 {
		return false
	}
	var z uint64
	var at uint64
	for _, d := range p.Devices {
		if x := d.Info.ZFS; x != nil && x.Role == "" && x.Txg >= at {
			z, at = x.HostID, x.Txg
		}
	}
	return z != 0 && z == uint64(binary.NativeEndian.Uint32(b))
}

// opened reports whether our settings know this pool.
func (l *Linux) opened(uuid string) bool {
	ss, _ := l.Load()
	return slices.ContainsFunc(ss, func(s Saved) bool { return s.UUID == uuid })
}

func (l *Linux) Connected() string {
	ds, err := disk.Scan("/sys")
	if err != nil {
		return strconv.Itoa(len(ds)) + err.Error()
	}
	var b strings.Builder
	for _, d := range ds {
		fmt.Fprintf(&b, "%s %s %d\n", d.Name, d.Serial, d.Bytes)
	}
	t, err := l.taken() // a drive that joins or leaves the array changes the pools too
	fmt.Fprintln(&b, slices.Sorted(maps.Keys(t)), err)
	return b.String()
}

func (l *Linux) Config(dir string) ([]unraidcfg.Pool, error) {
	c, err := unraidcfg.Read(dir)
	if err != nil {
		return nil, err
	}
	for _, w := range c.Warnings {
		if strings.Contains(w, "pool") {
			return nil, errors.New(w)
		}
	}
	return c.Pools, nil
}

func (l *Linux) Load() ([]Saved, error) {
	b, err := os.ReadFile(l.File)
	if os.IsNotExist(err) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	return decode(b)
}

func (l *Linux) Store(ss []Saved) error {
	b := encode(ss)
	if _, err := decode(b); err != nil { // never store what couldn't be read again
		return err
	}
	tmp := l.File + ".new"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, l.File); err != nil {
		return err
	}
	return l.Persist()
}
