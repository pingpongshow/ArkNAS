package array

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"arrayinspect/internal"
	"arrayinspect/internal/disk"
	"arrayinspect/internal/driver"
	"arrayinspect/internal/fsprobe"
	"arrayinspect/internal/guard"
	"arrayinspect/internal/health"
	"arrayinspect/internal/match"
	"arrayinspect/internal/mnt"
	"arrayinspect/internal/report"
	"arrayinspect/internal/superblock"
)

// System is the computer we run on. It is both the Machine and the Host.
type System struct {
	driver.Real
	Config string // settings folder; what's in it is kept on the boot stick
	Run    string // forgotten at every restart
	Mnt    string // where disk1, disk2 and so on are mounted
	// Persist copies the settings folder to the boot stick and waits for it.
	Persist func() error
	// Pooled names the pool that a drive belongs to, or "". It may be nil.
	Pooled func(same func(id string) bool) (string, error)
	// Drives watches the health of all drives. It may be nil. See HealthOf.
	Drives *health.Monitor

	held map[string]*os.File // claims on the raw partitions, so nothing else can use them

	mu       sync.Mutex
	known    map[int]*seen // what is on each data disk, while the array is started
	readonly bool          // nothing may be written; see ReadOnly
	kept     bool          // someone locked the disks on purpose
	keys     []Secret      // for encrypted disks; never stored anywhere else
}

type seen struct {
	fsprobe.Info
	usable bool
	vault  bool   // encrypted; if it's unlocked, the rest is about what is inside
	broken bool   // and its header can't be used
	why    string // why it isn't mounted
}

// keptFiles is how many earlier array files are kept.
const keptFiles = 20

func tool(name string, a ...string) error {
	out, err := exec.Command(name, a...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s: %w: %s", name, err, strings.TrimSpace(string(out)))
	}
	return nil
}

func (y *System) super() string { return filepath.Join(y.Config, "array", "array.dat") }

// ---- the driver

func (y *System) File() ([]byte, error) {
	b, err := os.ReadFile(y.super())
	if os.IsNotExist(err) {
		return nil, nil
	}
	return b, err
}

func (y *System) Reload() error {
	if err := os.MkdirAll(filepath.Dir(y.super()), 0o700); err != nil {
		return err
	}
	if _, err := os.Stat("/proc/nmdstat"); err == nil {
		s, err := driver.Get(y.Real)
		if err != nil {
			return err
		}
		if s.State == driver.Started {
			return errors.New("the array is started")
		}
		// Something may still be looking at a device that has just gone.
		for i := 0; ; i++ {
			if err = tool("rmmod", "md_nonraid"); err == nil {
				break
			}
			if i == 50 {
				return err
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	return tool("modprobe", "md-nonraid", "super="+y.super())
}

func (y *System) Command(line string) error {
	err := y.Real.Command(line)
	// The system looks at new devices by itself, which keeps them open for a moment.
	for i := 0; i < 50 && line == "stop" && errors.Is(err, syscall.EBUSY); i++ {
		time.Sleep(100 * time.Millisecond)
		err = y.Real.Command(line)
	}
	if strings.HasPrefix(line, "start ") && err == nil {
		err = tool("udevadm", "settle") // until the array's devices have their names
	}
	return err
}

// ---- the array file

func replace(path string, b []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func (y *System) Install(b []byte) error {
	if b == nil {
		if err := os.Remove(y.super()); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(y.super()), 0o700); err != nil {
		return err
	}
	return replace(y.super(), b)
}

func (y *System) Keep(b []byte) error {
	dir := filepath.Join(y.Config, "array", "earlier")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	old, err := filepath.Glob(dir + "/*.dat") // sorted, and the names sort by age
	if err != nil {
		return err
	}
	next := 1
	if len(old) > 0 {
		last := old[len(old)-1]
		if c, err := os.ReadFile(last); err == nil && bytes.Equal(c, b) {
			return nil
		}
		n, _ := strconv.Atoi(strings.TrimSuffix(filepath.Base(last), ".dat"))
		next = n + 1
	}
	if err := replace(filepath.Join(dir, fmt.Sprintf("%08d.dat", next)), b); err != nil {
		return err
	}
	for i := 0; i < len(old)-keptFiles+1; i++ {
		os.Remove(old[i])
	}
	return nil
}

func (y *System) Save() error {
	if err := y.Persist(); err != nil {
		return fmt.Errorf("the array's state isn't saved on the boot stick: %w", err)
	}
	return nil
}

// ---- parity checks

func (y *System) bookPath() string { return filepath.Join(y.Config, "array", "checks.json") }

func (y *System) Book() ([]byte, error) {
	b, err := os.ReadFile(y.bookPath())
	if os.IsNotExist(err) {
		return nil, nil
	}
	return b, err
}

func (y *System) SetBook(b []byte) error {
	if err := os.MkdirAll(filepath.Dir(y.bookPath()), 0o700); err != nil {
		return err
	}
	return replace(y.bookPath(), b)
}

// ErrorPlaces reads the kernel's messages, the only place where the driver says
// which blocks differ. It names about the first hundred.
func (y *System) ErrorPlaces() []uint64 {
	fd, err := syscall.Open("/dev/kmsg", syscall.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil
	}
	defer syscall.Close(fd)
	var all []string
	b := make([]byte, 8192)
	for {
		n, err := syscall.Read(fd, b)
		if errors.Is(err, syscall.EPIPE) || errors.Is(err, syscall.EINTR) {
			continue // older messages were overwritten; go on with what is left
		}
		if err != nil || n <= 0 {
			return places(all)
		}
		all = append(all, string(b[:n]))
	}
}

// ---- disks

func closeAll(ds []*disk.Disk) {
	for _, d := range ds {
		d.Close()
	}
}

// slots matches the array file with the connected drives.
func (y *System) slots() ([]match.Slot, error) {
	b, err := y.File()
	if err != nil || b == nil {
		return nil, err
	}
	sb, err := superblock.Parse(b)
	if err != nil {
		return nil, fmt.Errorf("the array file is damaged: %w", err)
	}
	ds, err := disk.Scan("/sys")
	if err != nil {
		return nil, err
	}
	defer closeAll(ds)
	var readable []*disk.Disk
	for _, d := range ds {
		// A drive that can't be opened, or fails at its first block, is as good as missing.
		if d.Open() == nil && !errors.Is(d.TableErr, syscall.EIO) {
			readable = append(readable, d)
		}
	}
	return match.Array(sb, readable), nil
}

// Used lists the connected drives that belong to the array, also those that can't be
// used now. Nothing else may touch them.
func (y *System) Used() (map[string]bool, error) {
	b, err := y.File()
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	if b == nil {
		return out, nil
	}
	sb, err := superblock.Parse(b)
	if err != nil {
		return nil, fmt.Errorf("the array file is damaged: %w", err)
	}
	ds, err := disk.Scan("/sys")
	if err != nil {
		return nil, err
	}
	for _, s := range match.Array(sb, nil) {
		for _, d := range match.Find(s.ID, ds) {
			out[d.Name] = true
		}
	}
	return out, nil
}

// partition returns the kernel's name for a drive's first partition, after
// checking that the kernel agrees with us where it starts.
func partition(drive string, start int64) (string, error) {
	m, _ := filepath.Glob("/sys/block/" + drive + "/" + drive + "*/partition")
	for _, f := range m {
		if b, _ := os.ReadFile(f); strings.TrimSpace(string(b)) != "1" {
			continue
		}
		b, _ := os.ReadFile(filepath.Join(filepath.Dir(f), "start"))
		if n, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64); err != nil || n*512 != start {
			return "", fmt.Errorf("Linux sees the first partition of %s in another place than its partition table says", drive)
		}
		return filepath.Base(filepath.Dir(f)), nil
	}
	return "", fmt.Errorf("Linux doesn't see a partition on %s", drive)
}

func (y *System) Members() (map[int]Member, error) {
	slots, err := y.slots()
	if err != nil {
		return nil, err
	}
	out := map[int]Member{}
	for _, s := range slots {
		if s.Misfit {
			return nil, fmt.Errorf("%s is connected but can't be used: %s", SlotName(s.Slot), strings.Join(s.Errors, "; "))
		}
		if s.Drive == nil {
			continue
		}
		p, err := partition(s.Drive.Name, s.Start)
		if err != nil {
			return nil, err
		}
		out[s.Slot] = Member{Device: p, SizeKB: s.SizeKB, ID: s.ID}
	}
	return out, nil
}

// drive returns the whole drive a partition is on.
func drive(part string) (string, error) {
	p, err := filepath.EvalSymlinks("/sys/class/block/" + part)
	if err != nil {
		return "", err
	}
	return filepath.Base(filepath.Dir(p)), nil
}

// Unlock lets the driver write. The driver doesn't claim its disks, so without
// our own claim anyone could mount one directly, which silently ruins parity.
func (y *System) Unlock(parts []string) error {
	if y.held == nil {
		y.held = map[string]*os.File{}
	}
	for _, p := range parts {
		if y.held[p] != nil {
			continue
		}
		f, err := os.OpenFile("/dev/"+p, os.O_RDONLY|syscall.O_EXCL, 0)
		if err != nil {
			return fmt.Errorf("%s is in use by something else: %w", p, err)
		}
		y.held[p] = f
	}
	for _, p := range parts {
		d, err := drive(p)
		if err != nil {
			return err
		}
		if err := guard.Unlock(d); err != nil {
			return err
		}
	}
	return nil
}

func (y *System) Lock() error {
	var bad []error
	for p, f := range y.held {
		if d, err := drive(p); err == nil { // a drive that was pulled out needs no lock
			bad = append(bad, guard.LockNew(d))
		}
		f.Close()
		delete(y.held, p)
	}
	return errors.Join(bad...)
}

// Inspect runs the same checks as the inspector, and only reads.
func (y *System) Inspect(dir string) (*Offer, error) {
	ds, err := disk.Scan("/sys")
	if err != nil {
		return nil, err
	}
	defer closeAll(ds)
	r := internal.Run(&internal.Options{ConfigDir: dir, Disks: ds, Live: true, Samples: 2000})
	o := &Offer{}
	for _, f := range r.Findings {
		text := strings.TrimSpace(f.Title + ". " + f.Detail)
		switch {
		case f.Area == "pool": // pools are imported separately
		case f.Level == report.Stop:
			o.Problems = append(o.Problems, text)
		case f.Level == report.Warn:
			o.Warnings = append(o.Warnings, text)
		}
	}
	if o.File, err = os.ReadFile(filepath.Join(dir, "super.dat")); err != nil {
		return nil, err
	}
	sb, err := superblock.Parse(o.File)
	if err != nil {
		return nil, err
	}
	if o.Disks = len(sb.Assigned()); o.Disks == 0 {
		o.Problems = append(o.Problems, "This server has no array. Its pools are imported separately")
	}
	return o, nil
}

// ---- filesystems

func (y *System) marker() string { return filepath.Join(y.Run, "maintenance") }

func (y *System) Maintenance() bool { _, err := os.Stat(y.marker()); return err == nil }

func (y *System) folder(slot int) string { return filepath.Join(y.Mnt, "disk"+strconv.Itoa(slot)) }

func device(slot int) string { return fmt.Sprintf("/dev/nmd%dp1", slot) }

func mounts() map[string]string { return mnt.Table() }

// fsAt is the kind of filesystem that is mounted on a folder.
func fsAt(dir string) (fs string) {
	b, _ := os.ReadFile("/proc/self/mounts")
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) > 2 && f[1] == dir {
			fs = f[2]
		}
	}
	return fs
}

// look finds out what is on a data disk. It reads the disk only once, so that
// asking for the status never wakes a sleeping disk.
func (y *System) look(slot int, _ int64) *seen {
	y.mu.Lock()
	defer y.mu.Unlock()
	if y.known[slot] == nil {
		k := &seen{}
		var err error
		if k.vault, k.broken, err = vaulted(device(slot)); err == nil {
			k.Info, err = probe(node(slot))
		}
		switch {
		case err != nil:
			k.why = err.Error()
		case k.broken:
			k.State, k.Type = fsprobe.Locked, "luks"
			k.why = "Encrypted, and its header is damaged. Without a backup of the header nobody can read it."
		case k.State == fsprobe.Locked, k.State == fsprobe.Damaged, k.State == fsprobe.Unsupported, k.State == fsprobe.Empty:
			k.why = k.Detail
		case k.Type == "zfs" && k.ZFS != nil:
			k.why = several(k.ZFS)
			k.usable = k.why == ""
		case k.Type != "xfs" && k.Type != "btrfs":
			k.why = "Array disks with " + k.Type + " aren't supported."
		default:
			k.usable = true
		}
		if y.known == nil {
			y.known = map[int]*seen{}
		}
		y.known[slot] = k
	}
	c := *y.known[slot]
	return &c
}

func (y *System) forget() { y.mu.Lock(); y.known = nil; y.mu.Unlock() }

func (y *System) Disks(s *driver.Status) (out []DiskInfo) {
	if s.State != driver.Started {
		return nil
	}
	m := mounts()
	for i, d := range s.Slot {
		if isParity(i) || d.State&active == 0 || d.SizeKB == 0 {
			continue
		}
		if dir := y.folder(i); y.on(m, i) { // the kernel knows it, so a sleeping disk isn't read
			out = append(out, DiskInfo{Slot: i, FS: fsAt(dir), Where: dir, Vault: node(i) != device(i)})
			continue
		}
		k := y.look(i, int64(d.SizeKB)*1024)
		info := DiskInfo{Slot: i, FS: k.Type, Vault: k.vault}
		switch {
		case k.why != "":
			info.Detail, info.Kind = k.why, k.ailment()
		case y.Maintenance():
			info.Detail = "The array is in maintenance mode."
		default:
			info.Detail = "It isn't mounted."
		}
		out = append(out, info)
	}
	return out
}

// Mount mounts every disk it can. A disk that can't be mounted doesn't keep the
// others from being used: it's reported, and never offered for formatting.
func (y *System) Mount(s *driver.Status, maintenance bool) error {
	y.forget()
	y.unlockAll(s)
	if maintenance {
		if err := os.MkdirAll(y.Run, 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(y.marker(), nil, 0o644); err != nil {
			return err
		}
		y.Disks(s) // reads each disk now, and not when someone asks and they're asleep
		return nil
	}
	for _, d := range y.Disks(s) {
		if d.Where != "" || !y.look(d.Slot, 0).usable {
			continue
		}
		if err := y.mount(d.Slot, d.FS); err != nil {
			mnt.Drop(y.folder(d.Slot)) // nothing may be written into an empty folder by mistake
			y.mu.Lock()
			if k := y.known[d.Slot]; k != nil {
				k.why = "It can't be mounted: " + err.Error()
			}
			y.mu.Unlock()
		}
	}
	return nil
}

func (y *System) mount(slot int, fs string) error {
	dir := y.folder(slot)
	if err := mnt.Make(dir); err != nil && !os.IsExist(err) {
		return err
	}
	flags, opt := y.mountAs(fs)
	return attach(slot, zname(slot), dir, fs, flags, opt)
}

// Unmount unmounts every disk. If one is in use, the others are mounted again and
// the error says which programs use it.
func (y *System) Unmount(s *driver.Status) error {
	var mine []DiskInfo
	for _, d := range y.Disks(s) {
		if d.Where != "" {
			mine = append(mine, d)
		}
	}
	slices.Reverse(mine)
	for n, d := range mine {
		var err error
		done := mnt.Leaving(d.Where)
		y.thaw(d.Where)
		for i := 0; i < 10; i++ {
			if err = detach(d.Where); !errors.Is(err, syscall.EBUSY) {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		done()
		if err == nil {
			mnt.Drop(d.Where) // an empty folder might be mistaken for the disk
			continue
		}
		who := mnt.Users(d.Where)
		if len(who) == 0 {
			who = []string{"something unknown"}
		}
		y.refreeze(d.Where)
		bad := []error{fmt.Errorf("disk %d can't be unmounted (%w). In use by %s", d.Slot, err, strings.Join(who, ", "))}
		for _, b := range mine[:n] {
			if err := y.mount(b.Slot, b.FS); err != nil {
				bad = append(bad, fmt.Errorf("disk %d couldn't be mounted again: %w", b.Slot, err))
			}
		}
		return errors.Join(bad...)
	}
	for i := range driver.Slots {
		if err := y.shut(i); err != nil {
			return err
		}
	}
	y.forget()
	if err := os.Remove(y.marker()); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}
