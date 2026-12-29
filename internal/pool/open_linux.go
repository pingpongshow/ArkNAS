package pool

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"arrayinspect/internal/disk"
	"arrayinspect/internal/fsprobe"
	"arrayinspect/internal/luks"
	"arrayinspect/internal/mnt"
	"arrayinspect/internal/recrypt"
	"arrayinspect/internal/stick"
)

// Linux is the computer we run on.
type Linux struct {
	Run  string // a folder in memory, such as /run/arknas/pools, for looking into pools
	Mnt  string // where open pools are, such as /mnt
	File string // our settings of the pools
	// Persist copies the settings to the boot stick and waits for it.
	Persist func() error
	// Taken lists the drives that belong to the array, by the kernel's names. It may be nil.
	Taken func() (map[string]bool, error)
	// FindDrive looks at a drive that could become part of a pool. It may be nil.
	FindDrive func(serial string) (*Blank, error)

	hides atomic.Bool // encrypted drives aren't told which space is free
	mu    sync.Mutex
	zfs   map[string]seen // the last detailed look at a ZFS pool
	// When the old drive of a replacement was first seen staying without reason.
	stays map[string]time.Time
}

// Drives opens every drive that could belong to a pool, and reads what is on it. The
// returned function closes them again.
func (l *Linux) Drives() ([]Drive, func(), error) {
	taken, err := l.taken()
	if err != nil {
		return nil, nil, err
	}
	ds, err := disk.Scan("/sys")
	if err != nil {
		return nil, nil, err
	}
	end := func() {
		for _, d := range ds {
			d.Close()
		}
	}
	ds = slices.DeleteFunc(ds, func(d *disk.Disk) bool {
		return stick.IsOurs(d.Name, "") || taken[d.Name]
	})
	for _, d := range ds {
		d.Open() // one that can't be read has no R, and the pool says so
	}
	out := Scan(ds, inside)
	for _, d := range out {
		for i, x := range d.On {
			if x.Info.Type == "btrfs" {
				es, err := os.ReadDir("/sys/fs/btrfs/" + x.Info.UUID + "/devices")
				d.On[i].Live = err == nil && len(es) > 0
				d.On[i].Out = d.On[i].Live && !slices.ContainsFunc(es, func(e os.DirEntry) bool { return e.Name() == filepath.Base(follow(x.path())) })
			}
		}
	}
	return out, end, nil
}

func (l *Linux) taken() (map[string]bool, error) {
	if l.Taken == nil {
		return nil, nil
	}
	t, err := l.Taken()
	if err != nil { // then no drive is certain not to be the array's
		err = fmt.Errorf("it isn't known which drives belong to the array: %w", err)
	}
	return t, err
}

// mapper is the name of an unlocked partition.
func mapper(node string) string { return "arknas-pool-" + node }

// path is the device with the filesystem.
func (d *Device) path() string {
	if d.Vault {
		return "/dev/mapper/" + mapper(d.Node)
	}
	return "/dev/" + d.Node
}

// opened reports whether a partition is unlocked, and makes sure that the mapping is
// really its own.
func opened(node string) bool { return recrypt.Under(filepath.Base(real(node)), node) }

func real(node string) string { p, _ := os.Readlink("/dev/mapper/" + mapper(node)); return p }

func inside(node string) *fsprobe.Info {
	if !opened(node) {
		return nil
	}
	f, err := os.Open("/dev/mapper/" + mapper(node))
	if err != nil {
		return nil
	}
	defer f.Close()
	disk.Fresh(f)
	n, err := f.Seek(0, 2)
	if err != nil {
		return nil
	}
	i, err := fsprobe.Probe(f, n)
	if err != nil {
		return &fsprobe.Info{State: fsprobe.Damaged, Detail: err.Error()}
	}
	return &i
}

// Unlock opens the encrypted devices of a pool. For looking, ro keeps them unchanged.
// If one key doesn't fit all of them, those that were opened now are closed again.
func (l *Linux) Unlock(p *Pool, key luks.Secret, ro bool) error {
	var done []string
	if !ro {
		if err := release(p); err != nil {
			return err
		}
	}
	for _, d := range p.Devices {
		if !d.Vault {
			continue
		}
		if opened(d.Node) {
			if ro || !readonly(filepath.Base(real(d.Node))) {
				continue
			}
			if err := luks.Run(nil, "close", mapper(d.Node)); err != nil { // left over from a look
				return err
			}
		}
		err := recrypt.Open("/dev/"+d.Node, mapper(d.Node), key, ro, !l.hides.Load())
		if err != nil {
			for _, n := range done {
				err = errors.Join(err, luks.Run(nil, "close", mapper(n)))
			}
			return fmt.Errorf("%s: %w", d.ID, err)
		}
		done = append(done, d.Node)
	}
	return nil
}

// Lock forgets the keys of a pool's devices.
func (l *Linux) Lock(p *Pool) (err error) {
	for _, d := range p.Devices {
		if opened(d.Node) {
			var e error
			for range 50 { // something may look at it for a moment, such as udev
				if e = luks.Run(nil, "close", mapper(d.Node)); e == nil {
					break
				}
				time.Sleep(100 * time.Millisecond)
			}
			err = errors.Join(err, e)
		}
	}
	if err != nil {
		return err
	}
	return hold(p)
}

// tool runs a program. The kernel may take long to open a large pool, but not forever.
func tool(name string, a ...string) (string, error) {
	ctx, stop := context.WithTimeout(context.Background(), 10*time.Minute)
	defer stop()
	c := exec.CommandContext(ctx, name, a...)
	c.Env = append(os.Environ(), "LC_ALL=C")
	var out, bad bytes.Buffer
	c.Stdout, c.Stderr = &out, &bad
	// A program that waits for a broken drive can't even be killed.
	if err := within(11*time.Minute, c.Run); err == errSlow {
		return "", fmt.Errorf("%s %s: %w", name, a[0], err)
	} else if err != nil {
		s := strings.Join(strings.Fields(bad.String()), " ")
		return out.String(), fmt.Errorf("%s %s: %w: %s", name, a[0], err, s[:min(len(s), 500)])
	}
	return strings.TrimSpace(out.String()), nil
}

// Peek opens a pool so that nothing at all is written to its drives: not the journal of
// a filesystem that wasn't closed properly, and not who opened it. What was written last
// may not be visible then. With degraded, missing devices are accepted.
func (l *Linux) Peek(p *Pool, degraded bool) (*View, error) {
	if len(p.Problems) > 0 {
		return nil, errors.New(p.Problems[0])
	}
	if p.Locked {
		return nil, errors.New("it's encrypted, and has to be unlocked first")
	}
	if p.Degraded && !degraded {
		return nil, fmt.Errorf("%s is missing", strings.Join(p.Missing, " and "))
	}
	for _, d := range p.Devices { // it would stay read-only by itself, but that isn't enough to rely on
		if !d.Vault && !readonly(d.Node) {
			return nil, fmt.Errorf("%s (%s) isn't locked against writing", d.ID, d.Node)
		}
	}
	dir := filepath.Join(l.Run, p.UUID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	v := &View{Root: dir}
	var err error
	switch p.FS {
	case "xfs":
		// Without norecovery, XFS refuses if it would have to write its journal first.
		if _, err = tool("mount", "-t", "xfs", "-o", "ro,nouuid,noatime", p.Devices[0].path(), dir); err != nil {
			if _, err = tool("mount", "-t", "xfs", "-o", "ro,norecovery,nouuid,noatime", p.Devices[0].path(), dir); err == nil {
				p.Clean = false
			}
		}
	case "ext4":
		_, err = tool("mount", "-t", "ext4", "-o", "ro,noload,noatime", p.Devices[0].path(), dir)
	case "btrfs":
		err = l.peekBtrfs(p, dir)
	case "zfs":
		err = l.peekZFS(p, dir, v)
	default:
		err = fmt.Errorf("%s can't be opened", p.FS)
	}
	if err == nil {
		err = l.read(p, v)
	}
	if !p.Clean {
		p.note("it wasn't closed properly, so what was written last isn't visible yet")
	}
	if err != nil {
		return nil, errors.Join(err, l.Close(p))
	}
	return v, nil
}

func readonly(node string) bool {
	b, err := os.ReadFile("/sys/class/block/" + node + "/ro")
	return err == nil && strings.TrimSpace(string(b)) == "1"
}

// btrfs names the devices of a pool for a mount, and makes the kernel forget all others.
// Otherwise it might take an old member that was connected earlier.
func btrfs(p *Pool) (opts string, err error) {
	tool("btrfs", "device", "scan", "--forget") // fails for those that are in use
	for _, d := range p.Devices {
		if _, err := tool("btrfs", "device", "scan", d.path()); err != nil {
			return "", err
		}
		opts += ",device=" + d.path()
	}
	return opts, nil
}

func (l *Linux) peekBtrfs(p *Pool, dir string) error {
	o, err := btrfs(p)
	if err != nil {
		return err
	}
	if p.Degraded {
		o += ",degraded"
	}
	_, err = tool("mount", "-t", "btrfs", "-o", "ro,rescue=nologreplay,noatime"+o, p.Devices[0].path(), dir)
	return err
}

func (l *Linux) peekZFS(p *Pool, dir string, v *View) error {
	if err := zfsModule(); err != nil {
		return err
	}
	if out, err := tool("zpool", "list", "-H", "-o", "name"); err != nil {
		return err
	} else if slices.Contains(strings.Fields(out), zpool(p)) {
		return fmt.Errorf("another ZFS pool named %q is open", zpool(p))
	}
	a := []string{"import", "-o", "readonly=on", "-o", "cachefile=none", "-R", dir}
	for _, d := range p.Devices {
		a = append(a, "-d", d.path())
	}
	if !p.Clean {
		a = append(a, "-f") // it writes nothing, so it doesn't matter who used it last
	}
	if _, err := tool("zpool", append(a, p.UUID)...); err != nil {
		return err
	}
	// A pool's folders are where it says, below dir.
	if m, err := tool("zfs", "get", "-H", "-o", "value", "mountpoint", zpool(p)); err == nil && strings.HasPrefix(m, dir) {
		v.Root = m
	}
	return nil
}

func (l *Linux) read(p *Pool, v *View) error {
	if p.FS == "zfs" {
		var err error
		if v.State, err = tool("zpool", "list", "-H", "-o", "health", zpool(p)); err != nil {
			return err
		}
		// Unlike the pool's own numbers, these are known without opening it for writing.
		out, err := tool("zfs", "list", "-Hp", "-d", "0", "-o", "used,available", zpool(p))
		if err != nil {
			return err
		}
		if f := strings.Fields(out); len(f) == 2 {
			free, e1 := strconv.ParseUint(f[1], 10, 64)
			used, e2 := strconv.ParseUint(f[0], 10, 64)
			if err := errors.Join(e1, e2); err != nil {
				return err
			}
			v.Bytes, v.Used = used+free, used
		}
	} else {
		var s syscall.Statfs_t
		if err := syscall.Statfs(v.Root, &s); err != nil {
			return err
		}
		v.Bytes, v.Used = s.Blocks*uint64(s.Bsize), (s.Blocks-s.Bfree)*uint64(s.Bsize)
	}
	if p.FS == "btrfs" {
		out, err := tool("btrfs", "filesystem", "df", v.Root)
		if err != nil {
			return err
		}
		for _, l := range strings.Split(out, "\n") { // Data, RAID1: total=...
			if d, ok := strings.CutPrefix(l, "Data, "); ok {
				kind, _, _ := strings.Cut(d, ":")
				if kind = strings.ToLower(kind); v.Profile != "" && v.Profile != kind {
					kind = v.Profile + " and " + kind
					p.note("a change of its profile wasn't finished")
				}
				v.Profile = kind
			}
		}
	}
	es, err := os.ReadDir(v.Root)
	for _, e := range es {
		v.Folders = append(v.Folders, e.Name())
	}
	return err
}

// Close ends a look. It's safe to call at any time.
func (l *Linux) Close(p *Pool) error {
	dir := filepath.Join(l.Run, p.UUID)
	if p.FS == "zfs" {
		if out, err := tool("zpool", "list", "-H", "-o", "name,guid,altroot"); err == nil {
			for _, x := range strings.Split(out, "\n") {
				if f := strings.Fields(x); len(f) == 3 && f[1] == p.UUID && f[2] == dir {
					if _, err := tool("zpool", "export", f[0]); err != nil {
						return err
					}
				}
			}
		}
	} else if mounted(dir) {
		if _, err := tool("umount", dir); err != nil {
			return err
		}
	}
	if mounted(dir) {
		return fmt.Errorf("%s is still in use", dir)
	}
	// Only empty folders are removed, so that a mistake here can't delete a file.
	var ds []string
	filepath.WalkDir(dir, func(f string, e os.DirEntry, err error) error {
		if err == nil && e.IsDir() {
			ds = append(ds, f)
		}
		return nil
	})
	slices.Reverse(ds)
	for _, d := range ds {
		syscall.Rmdir(d)
	}
	return nil
}

// mounted reports whether anything is mounted at or below a folder.
func mounted(dir string) bool {
	for at := range mnt.Table() {
		if at == dir || strings.HasPrefix(at, dir+"/") {
			return true
		}
	}
	return false
}
