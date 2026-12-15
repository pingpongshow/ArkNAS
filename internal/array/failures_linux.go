package array

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"arrayinspect/internal/driver"
	"arrayinspect/internal/fsprobe"
	"arrayinspect/internal/mnt"
)

const (
	fsFreeze = 0xc0045877 // writers wait, readers go on
	fsThaw   = 0xc0045878
)

// onFS sends a command to a mounted filesystem.
func onFS(dir string, what uintptr) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	return ioctl(f, what)
}

// ReadOnly can be called again and again. A disk with a file open for writing can't
// be made read-only, so there the filesystem is frozen instead: what programs have
// written so far is stored, and whoever writes more has to wait.
func (y *System) ReadOnly(s *driver.Status, on bool) error {
	y.mu.Lock()
	y.readonly = on
	y.mu.Unlock()
	if !on {
		return nil
	}
	for i := range s.Slot {
		if !isParity(i) && unlocked(i) {
			y.halt(i)
		}
	}
	// All at once, so that a failing disk doesn't keep the others writable for long.
	ds := y.Disks(s)
	bad := make([]error, len(ds))
	var all sync.WaitGroup
	for i, d := range ds {
		if d.Where != "" && !readonly(d.Where) {
			all.Add(1)
			go func() { defer all.Done(); bad[i] = y.close(d) }()
		}
	}
	all.Wait()
	return errors.Join(bad...)
}

// close makes one mounted disk read-only.
func (y *System) close(d DiskInfo) error {
	if d.FS == "zfs" {
		if err := zclose(zname(d.Slot)); err != nil {
			return fmt.Errorf("%s can still be written to (%w)", SlotName(d.Slot), err)
		}
		return nil
	}
	// XFS tries to store its own data forever if the disk fails, and making it
	// read-only would wait for that. With this it gives up and shuts itself down.
	m, _ := filepath.Glob("/sys/fs/xfs/" + filepath.Base(device(d.Slot)) + "/error/metadata/*/max_retries")
	for _, f := range m {
		os.WriteFile(f, []byte("0"), 0)
	}
	err := syscall.Mount("", d.Where, "", syscall.MS_REMOUNT|syscall.MS_RDONLY|syscall.MS_NOATIME, "")
	if err == nil && !stopped(d.Where) {
		return nil
	}
	if !stopped(d.Where) {
		// Already frozen, or it can be frozen now.
		if e := onFS(d.Where, fsFreeze); e == nil || errors.Is(e, syscall.EBUSY) {
			return nil
		}
		if !stopped(d.Where) {
			return fmt.Errorf("%s can still be written to (%w)", SlotName(d.Slot), err)
		}
	}
	// It has shut down, so nothing can be written, but nothing can be read either.
	// Mounted afresh it can be read, unless a program still has files open there.
	defer mnt.Leaving(d.Where)()
	if syscall.Unmount(d.Where, 0) == nil {
		if err := y.mount(d.Slot, d.FS); err != nil {
			mnt.Drop(d.Where)
			y.mu.Lock()
			if k := y.known[d.Slot]; k != nil { // after a restart of the daemon nothing is known yet
				k.why = "It can't be mounted: " + err.Error()
			}
			y.mu.Unlock()
		}
	}
	return nil
}

func readonly(dir string) bool {
	var f syscall.Statfs_t
	return syscall.Statfs(dir, &f) == nil && f.Flags&syscall.MS_RDONLY != 0
}

// stopped reports whether a filesystem shut itself down, as XFS does when it can't
// store its own data. Nothing can be read or written then until it's mounted again.
func stopped(dir string) bool {
	_, err := os.ReadDir(dir)
	return errors.Is(err, syscall.EIO)
}

// thaw lets waiting programs go on. Only Unmount may do that, because a frozen
// filesystem can't be unmounted completely.
func (y *System) thaw(dir string) { y.whileHeld(dir, fsThaw) }

func (y *System) refreeze(dir string) { y.whileHeld(dir, fsFreeze) }

func (y *System) whileHeld(dir string, what uintptr) {
	y.mu.Lock()
	on := y.readonly
	y.mu.Unlock()
	if on && !readonly(dir) {
		onFS(dir, what)
	}
}

// mountAs gives the mount options for a disk: normal, or such that nothing at all is
// written to it, not even what a filesystem does after a power cut.
func (y *System) mountAs(fs string) (flags uintptr, opt string) {
	y.mu.Lock()
	defer y.mu.Unlock()
	if !y.readonly {
		return syscall.MS_NOATIME, ""
	}
	return syscall.MS_NOATIME | syscall.MS_RDONLY, noReplay[fs]
}

var noReplay = map[string]string{"xfs": "norecovery", "btrfs": "rescue=nologreplay"}

// Sample reads 64 KB at 300 places of a disk, past the cache. Fewer wouldn't find a
// disk with many bad places; reading all of it would take hours.
func (y *System) Sample(m Member) error {
	f, err := os.OpenFile("/dev/"+m.Device, os.O_RDONLY|syscall.O_DIRECT, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	const size, n = 64 << 10, 300
	raw := make([]byte, size+4096)
	b := raw[4096-int(uintptr(unsafe.Pointer(&raw[0]))%4096):][:size] // O_DIRECT wants this
	end := int64(m.SizeKB)<<10 - size
	for i := range int64(n) {
		at := int64(m.OffsetKB)<<10 + (end/(n-1)*i)&^4095
		if _, err := f.ReadAt(b, at); err != nil && err != io.EOF {
			return fmt.Errorf("reading failed at %d KB: %w", at>>10, err)
		}
	}
	return nil
}

// protected returns the array's device for a disk. Repairs go through it and never
// to the disk itself, because parity would be wrong afterwards.
func protected(s *driver.Status, slot int) (string, error) {
	dev := node(slot)
	if s.State != driver.Started || "/dev/"+s.Slot[slot].Device != device(slot) {
		return "", fmt.Errorf("the array has no device for %s now", SlotName(slot))
	}
	i, err := os.Stat(dev)
	if err != nil {
		return "", err
	}
	if i.Mode()&os.ModeDevice == 0 {
		return "", fmt.Errorf("%s isn't a device", dev)
	}
	for at, d := range mounts() {
		if d == dev || d == device(slot) {
			return "", fmt.Errorf("%s is mounted at %s", SlotName(slot), at)
		}
	}
	return dev, tool("blockdev", "--flushbufs", dev)
}

func (k *seen) ailment() Ailment {
	if k.Type == "" && k.State == "" {
		return Unreadable
	}
	if a := ailing(k.Info); a != "" {
		return a
	}
	return DamagedFiles // mounting it failed
}

// ailing translates what the header of a filesystem shows.
func ailing(k fsprobe.Info) Ailment {
	switch {
	case k.State == fsprobe.Locked:
		return Encrypted
	case k.Type == "" || k.State == fsprobe.Empty:
		return Unrecognised
	case k.State == fsprobe.Unsupported || k.Type != "xfs" && k.Type != "btrfs" && k.Type != "zfs":
		return Foreign
	case k.State == fsprobe.Damaged:
		return DamagedFiles
	}
	return ""
}

// Examine runs the filesystem's own check, which only reads.
func (y *System) Examine(s *driver.Status, slot int, pulse func() error) (x Exam, err error) {
	dev, mounted := node(slot), y.mounted(slot)
	if mounted && fsAt(y.folder(slot)) == "zfs" {
		x = Exam{FS: "zfs"}
		if halted(zname(slot)) {
			x.Kind, x.Text = DamagedFiles, "ZFS stopped writing to this disk, because it doesn't store anything any more."
		} else if readonly(y.folder(slot)) {
			x.Text, err = zcheck(zname(slot), y.folder(slot), pulse)
		} else {
			x.Text, err = zscrub(zname(slot), pulse) // unlike the others, it can compare all files while they are used
		}
		if x.Text != "" {
			x.Kind = DamagedFiles
		}
		return x, err
	}
	if mounted && !readonly(y.folder(slot)) {
		k := y.look(slot, int64(s.Slot[slot].SizeKB)<<10)
		r, err := y.CheckFiles(s, slot, pulse)
		x = Exam{FS: k.Type, Text: r.Problem}
		if r.Problem != "" {
			x.Kind = DamagedFiles
			remedy(&x, k.Info, r.Problem)
		}
		return x, err
	}
	if mounted {
		err = tool("blockdev", "--flushbufs", dev)
	} else {
		dev, err = protected(s, slot)
	}
	if err != nil {
		return x, err
	}
	if !mounted {
		y.mu.Lock()
		delete(y.known, slot) // look again, it may have been repaired
		y.mu.Unlock()
	}
	k := y.look(slot, int64(s.Slot[slot].SizeKB)<<10)
	x = Exam{FS: k.Type, Kind: ailing(k.Info), Text: k.Detail}
	switch {
	case k.Type == "" && k.State == "":
		x.Kind, x.Text = Unreadable, k.why
		return x, nil
	case x.Kind == Encrypted || x.Kind == Foreign:
		return x, nil
	case k.Type == "zfs" && !k.usable:
		if x.Text == "" {
			x.Text = k.why
		}
		return x, nil
	case k.Type == "zfs":
		x.Kind = ""
		if e := y.zlook(slot, func(name, dir string) error { x.Text, err = zcheck(name, dir, pulse); return nil }); e != nil {
			x.Text = e.Error() // it can't even be opened for reading
		}
		if x.Text != "" {
			x.Kind = DamagedFiles
		}
		return x, err
	case x.Kind == Unrecognised: // its first block may be gone; both filesystems keep copies further on
		if x.FS = copies(dev); x.FS == "" {
			return x, nil
		}
		x.Kind = DamagedFiles
	}
	out, code, err := patient(check(x.FS, dev), pulse)
	if err != nil {
		return x, fmt.Errorf("the filesystem check of %s failed: %w", SlotName(slot), err)
	}
	if code == 1 {
		x.Kind, x.Text = DamagedFiles, tail(out, 8)
	} else if code != 0 {
		return x, fmt.Errorf("the filesystem check of %s failed: %s", SlotName(slot), tail(out, 4))
	}
	remedy(&x, k.Info, out)
	if x.Kind == "" && k.usable {
		x.Text = ""
	}
	return x, nil
}

// remedy finds out whether the journal is in the way, and whether there is a repair.
func remedy(x *Exam, k fsprobe.Info, out string) {
	if x.FS == "xfs" {
		x.Fixable = true
		if strings.Contains(out, "valuable metadata changes in a log") || strings.Contains(out, "log head and/or tail") || strings.Contains(out, "failed to find log head") {
			x.Kind, x.Journal = PendingJournal, true // without its journal applied, XFS finds damage that isn't there
		}
		return
	}
	// Btrfs's own "check --repair" can make things worse. Only a damaged header, of
	// which it keeps copies, and a damaged journal have a safe repair.
	if x.Kind == DamagedFiles && k.State == fsprobe.NeedsReplay && strings.Contains(out, "log root tree") {
		x.Kind = "" // the journal is all it complained about
	}
	x.Fixable = x.Kind == DamagedFiles && k.State != fsprobe.Clean && k.State != fsprobe.NeedsReplay
	if x.Journal = k.State == fsprobe.NeedsReplay; x.Journal && x.Kind == "" {
		x.Kind = PendingJournal
	} else {
		x.Journal = false
	}
}

func check(fs, dev string) *exec.Cmd {
	if fs == "btrfs" {
		return exec.Command("btrfs", "check", "--readonly", "--force", dev)
	}
	return exec.Command("xfs_repair", "-n", dev) // -n: change nothing
}

// patient is like run for a program that may take hours and changes nothing. It's
// stopped when pulse fails.
func patient(c *exec.Cmd, pulse func() error) (string, int, error) {
	var out bytes.Buffer
	c.Stdout, c.Stderr = &out, &out
	if err := c.Start(); err != nil {
		return "", 0, err
	}
	end := make(chan error, 1)
	go func() { end <- c.Wait() }()
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	for {
		select {
		case err := <-end:
			var bad *exec.ExitError
			if errors.As(err, &bad) && bad.Exited() {
				return out.String(), bad.ExitCode(), nil
			}
			return out.String(), 0, err
		case <-t.C:
			if err := pulse(); err != nil {
				c.Process.Kill()
				<-end
				return "", 0, err
			}
		}
	}
}

// run returns the exit code as a result, not as an error.
func run(c *exec.Cmd) (string, int, error) {
	out, err := c.CombinedOutput()
	var bad *exec.ExitError
	if errors.As(err, &bad) && bad.Exited() {
		return string(out), bad.ExitCode(), nil
	}
	return string(out), 0, err
}

// copies looks for the spare headers of a filesystem whose first block is gone.
func copies(dev string) string {
	f, err := os.Open(dev)
	if err != nil {
		return ""
	}
	defer f.Close()
	b := make([]byte, 4096)
	if _, err := f.ReadAt(b, 64<<20); err == nil && string(b[64:72]) == "_BHRfS_M" {
		return "btrfs"
	}
	// XFS's own check searches for a copy of the header.
	if out, code, err := run(check("xfs", dev)); err == nil && code == 1 && strings.Contains(out, "verified secondary superblock") {
		return "xfs"
	}
	return ""
}

// Replay applies a filesystem's journal by mounting it normally for a moment.
func (y *System) Replay(s *driver.Status, slot int) error {
	dev, err := protected(s, slot)
	if err != nil {
		return untouched{err}
	}
	k := y.look(slot, int64(s.Slot[slot].SizeKB)<<10)
	if !k.usable {
		return untouched{errors.New(k.why)}
	}
	if err := os.MkdirAll(y.Run, 0o755); err != nil {
		return untouched{err}
	}
	dir, err := os.MkdirTemp(y.Run, "replay-")
	if err != nil {
		return untouched{err}
	}
	defer os.Remove(dir)
	if k.Type == "zfs" {
		err = zattach(dev, "arknas-look-"+zname(slot), dir, false)
	} else {
		err = syscall.Mount(dev, dir, k.Type, syscall.MS_NOATIME, "")
	}
	if err != nil {
		return fmt.Errorf("the filesystem can't be mounted: %w", err)
	}
	return patiently(dir)
}

// Repair lets the filesystem's own program repair it, through the array's device.
func (y *System) Repair(s *driver.Status, slot int, fs string, discard bool) error {
	dev, err := protected(s, slot)
	if err != nil {
		return untouched{err}
	}
	var c *exec.Cmd
	switch {
	case fs == "xfs" && discard:
		c = exec.Command("xfs_repair", "-L", dev)
	case fs == "xfs":
		c = exec.Command("xfs_repair", dev)
	case fs == "btrfs" && discard:
		c = exec.Command("btrfs", "rescue", "zero-log", dev)
	case fs == "btrfs":
		c = exec.Command("btrfs", "rescue", "super-recover", "-y", dev)
	default:
		return untouched{fmt.Errorf("there is no repair for %q", fs)}
	}
	defer func() { y.mu.Lock(); delete(y.known, slot); y.mu.Unlock() }()
	out, code, err := run(c)
	switch {
	case err != nil:
		return err
	case fs == "xfs" && code == 2: // it refuses to touch a filesystem with a journal
		return errors.New("changes are waiting in the journal, and the repair doesn't go past them. Nothing was repaired")
	case code != 0 && !(fs == "btrfs" && !discard && code == 2): // super-recover says 2 after a successful repair
		return fmt.Errorf("the repair failed: %s", tail(out, 6))
	}
	return errors.Join(tool("sync", dev), tool("blockdev", "--flushbufs", dev))
}

// Messages returns what the kernel said since it started, as far as it still knows.
func (y *System) Messages() (out []string) {
	fd, err := syscall.Open("/dev/kmsg", syscall.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil
	}
	defer syscall.Close(fd)
	b := make([]byte, 8192)
	for {
		n, err := syscall.Read(fd, b)
		if errors.Is(err, syscall.EPIPE) || errors.Is(err, syscall.EINTR) {
			continue
		}
		if err != nil || n <= 0 {
			return out
		}
		if _, text, ok := strings.Cut(string(b[:n]), ";"); ok {
			text, _, _ = strings.Cut(text, "\n") // the rest are details such as serial numbers
			out = append(out, text)
		}
	}
}

// Preserve keeps the last five reports.
func (y *System) Preserve(report []byte) error {
	dir := filepath.Join(y.Config, "array", "reports")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	old, _ := filepath.Glob(dir + "/*.txt") // sorted by age
	for i := 0; i < len(old)-4; i++ {
		os.Remove(old[i])
	}
	return replace(filepath.Join(dir, time.Now().UTC().Format("20060102-150405.000")+".txt"), report)
}
