package array

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"arrayinspect/internal/disk"
	"arrayinspect/internal/driver"
	"arrayinspect/internal/fsprobe"
	"arrayinspect/internal/guard"
	"arrayinspect/internal/match"
	"arrayinspect/internal/mnt"
	"arrayinspect/internal/parttable"
	"arrayinspect/internal/stick"
)

const (
	blkFlush  = 0x1261 // forget what is cached of a device
	blkReread = 0x125f // read the partition table again
)

// slotID gives a drive the ID Unraid would: model and serial number, and for SAS
// drives the world-wide name as well.
func slotID(d *disk.Disk) string {
	id := strings.Join(strings.Fields(d.Model), "_") + "_" + strings.Join(strings.Fields(d.Serial), "_")
	if d.Transport == "sas" && len(d.WWN) >= 16 {
		id += "_3" + d.WWN
	}
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("#+-.:=@_", r) {
			return r
		}
		return '_'
	}, id)
}

// Find looks at a connected drive without changing it.
func (y *System) Find(q string) (*Candidate, error) {
	ds, err := disk.Scan("/sys")
	if err != nil {
		return nil, err
	}
	defer closeAll(ds)
	q = strings.TrimSpace(q)
	var d *disk.Disk
	for _, x := range ds {
		if x.Serial == "" || !strings.EqualFold(x.Serial, q) && slotID(x) != q && !match.Same(q, x) {
			continue
		}
		if d != nil {
			return nil, fmt.Errorf("two connected disks have the serial number %s, so it isn't certain which one is meant", q)
		}
		d = x
	}
	if d == nil {
		return nil, fmt.Errorf("no connected disk has the serial number %q", q)
	}
	c := &Candidate{Name: d.Name, Model: d.Model, Serial: d.Serial, ID: slotID(d), Bytes: d.Bytes}
	no := func(why string) { c.Refuse = append(c.Refuse, why) }
	me := *d // what Same needs, without the open file
	c.Same = func(id string) bool { return match.Same(id, &me) }
	switch {
	case !c.Same(c.ID):
		no("that disk has no usable model and serial number, so it couldn't be recognised later")
	case len(match.Find(c.ID, ds)) != 1:
		no("another connected disk looks the same, so they couldn't be told apart later")
	}
	if len(c.ID) > driver.MaxID {
		no("that disk's name is too long for the array driver")
	}
	if stick.IsOurs(d.Name, "") {
		no("that is an ArkNAS stick")
	}
	if guard.May(d.Name) != nil {
		no("this computer's drives are left alone. That was chosen on the stick")
	}
	if y.Pooled != nil {
		if p, err := y.Pooled(c.Same); err != nil {
			no("it isn't certain that no pool uses that disk. " + err.Error())
		} else if p != "" {
			no("that disk belongs to the pool " + p)
		}
	}
	nodes := []string{d.Name}
	parts, _ := filepath.Glob("/sys/block/" + d.Name + "/" + d.Name + "*/partition")
	for _, p := range parts {
		nodes = append(nodes, filepath.Base(filepath.Dir(p)))
	}
	for _, n := range nodes {
		// RAID, LVM and encryption hold a device without always claiming it.
		if h, _ := os.ReadDir("/sys/class/block/" + n + "/holders"); len(h) > 0 || guard.Busy(n) {
			no("that disk is in use (" + n + ")")
			break
		}
	}
	// The array driver writes past Linux's memory of the raw disk, which may be old.
	for _, n := range nodes {
		tool("blockdev", "--flushbufs", "/dev/"+n)
	}
	if err := d.Open(); err != nil {
		no("that disk can't be read: " + err.Error())
		return c, nil
	}
	if err := y.contents(d, c); err != nil {
		no("that disk can't be read: " + err.Error())
	}
	c.Layouts = parttable.Layouts(d.Bytes, d.Sector)
	if p := d.Table.Parts; d.TableErr == nil && len(p) == 1 && p[0].Number == 1 {
		c.Current = &parttable.Layout{Kind: d.Table.Kind, Start: p[0].Start, Bytes: p[0].Bytes}
		head := make([]byte, min(p[0].Bytes, 512<<10))
		_, err := d.R.ReadAt(head, p[0].Start)
		c.Bare = err == nil && len(bytes.Trim(head, "\x00")) == 0
		if i, err := fsprobe.Probe(d.Section(p[0]), p[0].Bytes); err == nil {
			// Also a damaged one, and those we can't read yet: nothing here may be erased
			// only because it needs a repair.
			c.Usable = slices.Contains([]string{"xfs", "btrfs", "reiserfs", "zfs", "luks"}, i.Type)
		}
	}
	return c, nil
}

// Spare lists the drives that aren't part of the array, with what is on them.
func (y *System) Spare() (out []*Candidate, err error) {
	ds, err := disk.Scan("/sys")
	if err != nil {
		return nil, err
	}
	defer closeAll(ds)
	taken := map[string]bool{}
	if m, err := y.Members(); err == nil {
		for _, x := range m {
			if n, err := drive(x.Device); err == nil {
				taken[n] = true
			}
		}
	}
	for _, d := range ds {
		if taken[d.Name] || stick.IsOurs(d.Name, "") {
			continue
		}
		c, err := y.Find(d.Serial)
		if d.Serial == "" || err != nil {
			c = &Candidate{Name: d.Name, Model: d.Model, Serial: d.Serial, Bytes: d.Bytes, Refuse: []string{"that disk has no serial number of its own, so it couldn't be recognised later"}}
		}
		out = append(out, c)
	}
	return append(out, y.Unready()...), nil
}

// contents describes everything that would be lost.
func (y *System) contents(d *disk.Disk, c *Candidate) error {
	what := func(i fsprobe.Info) string {
		switch {
		case i.Type == "" && i.State == fsprobe.Empty:
			return "nothing that is recognised"
		case i.Type == "":
			return "unknown data"
		case i.Label != "":
			return fmt.Sprintf("%s, named %q", i.Type, i.Label)
		}
		return i.Type
	}
	if d.TableErr != nil {
		c.Holds = append(c.Holds, "a damaged partition table")
	}
	if len(d.Table.Parts) == 0 {
		i, err := fsprobe.Probe(io.NewSectionReader(d.R, 0, d.Bytes), d.Bytes)
		if err != nil {
			return err
		}
		if i.Type == "vfat" && strings.EqualFold(i.Label, "UNRAID") {
			c.Refuse, c.Other = append(c.Refuse, OtherStick), otherSystem(io.NewSectionReader(d.R, 0, d.Bytes))
		}
		// An empty partition table is all there is on many new disks. But someone may
		// also have deleted a partition by mistake, with everything still behind it.
		from, to := int64(0), d.Bytes
		if d.Table.Kind != "" {
			from, to = 64*512, d.Bytes-1<<20
		}
		if i.Type != "" {
			c.Holds = append(c.Holds, what(i))
		} else if ok, err := blank(d.R, from, to); err != nil {
			return err
		} else if !ok {
			c.Holds = append(c.Holds, "data, although it has no partition")
		}
	}
	if d.Table.Unraid() {
		c.Refuse = append(c.Refuse, OtherBoots)
		if c.Other == "" {
			c.Other = "Unraid boot drive"
		}
	}
	for _, p := range d.Table.Parts {
		i, err := fsprobe.Probe(d.Section(p), p.Bytes)
		if err != nil {
			return err
		}
		if i.Type == "vfat" && strings.EqualFold(i.Label, "UNRAID") {
			c.Refuse, c.Other = append(c.Refuse, OtherStick), otherSystem(d.Section(p))
		}
		c.Holds = append(c.Holds, fmt.Sprintf("a partition of %s with %s", gb(p.Bytes), what(i)))
	}
	return nil
}

func ioctl(f *os.File, what uintptr) error {
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), what, 0); e != 0 {
		return e
	}
	return nil
}

// Prepare erases a drive, after making sure that it's still the one from the plan.
func (y *System) Prepare(c *Candidate, l parttable.Layout) (m Member, err error) {
	now, err := y.Find(c.Serial)
	if err == nil {
		err = now.unchanged(c)
	}
	if err != nil {
		return m, err
	}
	if l.Kind != "" {
		if err := write(now.Name, now.Bytes, l); err != nil {
			return m, err
		}
	}
	// Believe only what can be read back.
	ds, err := disk.Scan("/sys")
	if err != nil {
		return m, err
	}
	defer closeAll(ds)
	for _, d := range ds {
		if d.Name != now.Name {
			continue
		}
		if err := d.Open(); err != nil {
			return m, err
		}
		p, ok := d.DataPart()
		if d.TableErr != nil || !ok || len(d.Table.Parts) != 1 || p.Start != l.Start || p.Bytes != l.Bytes || d.Serial != c.Serial {
			return m, fmt.Errorf("the disk %s didn't keep its new partition (%v)", c.Serial, d.TableErr)
		}
		name, err := partition(d.Name, p.Start)
		if err != nil {
			return m, err
		}
		b, _ := os.ReadFile("/sys/class/block/" + name + "/size")
		if n, _ := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64); n*512 != p.Bytes {
			return m, fmt.Errorf("Linux sees another size for the new partition of %s", c.Serial)
		}
		return Member{Device: name, SizeKB: l.KB(), ID: c.ID}, nil
	}
	return m, fmt.Errorf("the disk %s has gone", c.Serial)
}

func write(name string, size int64, l parttable.Layout) (err error) {
	// Claiming the whole drive also fails if anything uses one of its partitions.
	f, err := os.OpenFile("/dev/"+name, os.O_RDONLY|syscall.O_EXCL, 0)
	if err != nil {
		return fmt.Errorf("the disk %s is in use: %w", name, err)
	}
	defer f.Close()
	if err := guard.Unlock(name); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, guard.LockNew(name)) }()
	w, err := os.OpenFile("/dev/"+name, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer w.Close()
	b, _ := os.ReadFile("/sys/block/" + name + "/queue/logical_block_size")
	sector, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	if err != nil {
		return err
	}
	if err := parttable.Write(w, size, sector, l); err != nil {
		return err
	}
	if err := errors.Join(w.Sync(), ioctl(w, blkFlush)); err != nil {
		return err
	}
	// Something may still be looking at the old partitions.
	for i := 0; ; i++ {
		if err = ioctl(f, blkReread); err == nil {
			break
		}
		if i == 50 {
			return fmt.Errorf("Linux doesn't accept the new partition: %w", err)
		}
		time.Sleep(100 * time.Millisecond)
	}
	return tool("udevadm", "settle")
}

// Peek shows that a disk's files can be read, without writing anything to it: not
// even what a filesystem normally does after a power cut.
func (y *System) Peek(s *driver.Status, slot int) (err error) {
	if y.mounted(slot) {
		return nil
	}
	k := y.look(slot, int64(s.Slot[slot].SizeKB)*1024)
	if k.vault && !k.broken && !unlocked(slot) {
		// Without the key, a sound header is all that can be seen.
		if err := y.open(slot, k, true); errors.Is(err, ErrLocked) {
			return nil
		} else if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, y.shut(slot)) }()
		k = y.look(slot, 0)
	}
	if !k.usable {
		return errors.New(k.why)
	}
	if k.Type == "zfs" {
		return y.zlook(slot, func(_, dir string) error { _, err := os.ReadDir(dir); return err })
	}
	if err := os.MkdirAll(y.Run, 0o755); err != nil {
		return err
	}
	dir, err := os.MkdirTemp(y.Run, "peek-")
	if err != nil {
		return err
	}
	defer os.Remove(dir)
	if err := syscall.Mount(node(slot), dir, k.Type, syscall.MS_RDONLY|syscall.MS_NOATIME, noReplay[k.Type]); err != nil {
		return fmt.Errorf("the filesystem can't be mounted: %w", err)
	}
	_, err = os.ReadDir(dir)
	for i := 0; ; i++ {
		e := syscall.Unmount(dir, 0)
		if e == nil || i == 50 {
			return errors.Join(err, e)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// CheckFiles runs the filesystem's own check. While it runs a mounted disk can be
// read but not written, so it has to wait if a program is writing there.
func (y *System) CheckFiles(s *driver.Status, slot int, pulse func() error) (r FileCheck, err error) {
	size := int64(s.Slot[slot].SizeKB) * 1024
	k, dir := y.look(slot, size), y.folder(slot)
	if k.vault && !k.broken && !unlocked(slot) {
		return r, ErrLocked
	}
	if k.why != "" { // also if mounting it failed
		return FileCheck{Problem: k.why}, nil
	}
	if k.Type == "zfs" {
		if y.mounted(slot) {
			r.Problem, err = zcheck(zname(slot), dir, pulse)
		} else {
			err = y.zlook(slot, func(name, dir string) error { r.Problem, err = zcheck(name, dir, pulse); return err })
		}
		if k.vault {
			size = inside(slot)
		}
		r.Room = k.Bytes > 0 && k.Bytes+1<<k.ZFS.Tree.Shift <= size
		return r, err
	}
	if mounts()[dir] == node(slot) {
		if err := syscall.Mount("", dir, "", syscall.MS_REMOUNT|syscall.MS_RDONLY|syscall.MS_NOATIME, ""); err != nil {
			if errors.Is(err, syscall.EBUSY) {
				return r, fmt.Errorf("%w. In use by %s", ErrInUse, strings.Join(mnt.Users(dir), ", "))
			}
			return r, err
		}
		defer func() {
			y.mu.Lock()
			on := y.readonly
			y.mu.Unlock()
			if on {
				return
			}
			if e := syscall.Mount("", dir, "", syscall.MS_REMOUNT|syscall.MS_NOATIME, ""); e != nil {
				err = errors.Join(err, fmt.Errorf("%s can't be written to any more: %w", SlotName(slot), e))
			}
		}()
	}
	if err := tool("blockdev", "--flushbufs", node(slot)); err != nil {
		return r, err
	}
	out, code, err := patient(check(k.Type, node(slot)), pulse) // it may be mounted, but nobody can write
	switch {
	case err != nil:
		err = fmt.Errorf("the filesystem check of %s failed: %w", SlotName(slot), err)
	case code == 1:
		r.Problem = tail(out, 8)
	case code != 0:
		err = fmt.Errorf("the filesystem check of %s failed: %s", SlotName(slot), shorten(tail(out, 4)))
	}
	if k.vault {
		size = inside(slot)
	}
	r.Room = k.Bytes+1<<20 <= size
	return r, err
}

func blocks(dir string) (uint64, error) {
	var f syscall.Statfs_t
	err := syscall.Statfs(dir, &f)
	return f.Blocks * uint64(f.Bsize), err
}

// Grow lets a mounted filesystem use the whole disk.
func (y *System) Grow(s *driver.Status, slot int) error {
	k, dir := y.look(slot, 0), y.folder(slot)
	if !y.mounted(slot) {
		return fmt.Errorf("%s isn't mounted", SlotName(slot))
	}
	if k.Type == "zfs" && k.ZFS != nil {
		if err := zgrow(slot, k.ZFS.GUID); err != nil {
			return err
		}
	} else {
		before, err := blocks(dir)
		if err != nil {
			return err
		}
		if k.Type == "btrfs" {
			err = tool("btrfs", "filesystem", "resize", "max", dir)
		} else {
			err = tool("xfs_growfs", dir)
		}
		if err != nil {
			return err
		}
		after, err := blocks(dir)
		if err == nil && after <= before {
			err = errors.New("it has the same size as before")
		}
		if err != nil {
			return err
		}
	}
	y.mu.Lock()
	defer y.mu.Unlock()
	if y.known[slot] != nil {
		y.known[slot].Bytes = int64(s.Slot[slot].SizeKB) * 1024
		if y.known[slot].vault {
			y.known[slot].Bytes = inside(slot)
		}
	}
	return nil
}

func (y *System) memoFile() string { return filepath.Join(y.Config, "array", "disks.json") }

func (y *System) Recall() ([]byte, error) {
	b, err := os.ReadFile(y.memoFile())
	if os.IsNotExist(err) {
		return nil, nil
	}
	return b, err
}

func (y *System) Remember(b []byte) error {
	if err := os.MkdirAll(filepath.Dir(y.memoFile()), 0o700); err != nil {
		return err
	}
	return replace(y.memoFile(), b)
}

// EraseOther erases the boot stick of another system, so that it can be used here. Nothing
// else is erased this way: the drive has to be one that only that keeps from being used, and
// confirm has to be its serial number once more. Its partition table and the beginning of
// each partition are overwritten; the drive stays locked as every unused one.
func (y *System) EraseOther(serial, confirm string) error {
	c, err := y.Find(serial)
	if err != nil {
		return err
	}
	if strings.TrimSpace(confirm) == "" || !strings.EqualFold(strings.TrimSpace(confirm), c.Serial) {
		return errors.New("repeat the drive's serial number, because everything on it is lost")
	}
	if !c.OnlyOther() {
		if c.Other == "" {
			return errors.New("that drive isn't the boot stick of another system")
		}
		return errors.New(strings.Join(slices.DeleteFunc(slices.Clone(c.Refuse), func(r string) bool { return r == OtherStick || r == OtherBoots }), ", "))
	}
	ds, err := disk.Scan("/sys")
	if err != nil {
		return err
	}
	defer closeAll(ds)
	i := slices.IndexFunc(ds, func(d *disk.Disk) bool { return d.Name == c.Name && strings.EqualFold(d.Serial, c.Serial) })
	if i < 0 {
		return fmt.Errorf("the disk %s has gone", c.Serial)
	}
	d := ds[i]
	if err := d.Open(); err != nil {
		return err
	}
	starts := []int64{0, max(0, d.Bytes-1<<20)}
	for _, p := range d.Table.Parts {
		starts = append(starts, p.Start)
	}
	return wipe(c.Name, d.Bytes, starts)
}

// wipe overwrites a MiB at each of these places, which ends every partition table and
// filesystem that the drive had.
func wipe(name string, size int64, at []int64) (err error) {
	f, err := os.OpenFile("/dev/"+name, os.O_RDONLY|syscall.O_EXCL, 0)
	if err != nil {
		return fmt.Errorf("the disk %s is in use: %w", name, err)
	}
	defer f.Close()
	if err := guard.Unlock(name); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, guard.LockNew(name)) }()
	w, err := os.OpenFile("/dev/"+name, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer w.Close()
	zero := make([]byte, 1<<20)
	for _, a := range at {
		n := min(int64(len(zero)), size-a)
		if a < 0 || n <= 0 {
			continue
		}
		if _, err := w.WriteAt(zero[:n], a); err != nil {
			return err
		}
	}
	if err := errors.Join(w.Sync(), ioctl(w, blkFlush)); err != nil {
		return err
	}
	for i := 0; ; i++ {
		if err = ioctl(f, blkReread); err == nil {
			break
		}
		if i == 50 {
			return fmt.Errorf("Linux doesn't read the drive anew: %w", err)
		}
		time.Sleep(100 * time.Millisecond)
	}
	return tool("udevadm", "settle")
}
