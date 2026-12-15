package array

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"arrayinspect/internal/fsprobe"
	"arrayinspect/internal/mnt"
	"arrayinspect/internal/pool"
)

// Opening and closing the filesystems of data disks. XFS and Btrfs are mounted by the kernel.
// On a disk with ZFS is a whole pool with just this one device, so it's imported first, under
// the disk's own name, and each of its datasets is mounted at its place below the disk's folder.

// zname is how the pool of a disk is called while it's open, as on Unraid. If its own name is
// another one, for example because the disk had another place, that name stays on the disk.
func zname(slot int) string { return "disk" + strconv.Itoa(slot) }

// on reports whether a disk's filesystem is at its place, by a table of what is mounted.
func (y *System) on(m map[string]string, slot int) bool {
	at := m[y.folder(slot)]
	return at != "" && (at == node(slot) || at == zname(slot))
}

func (y *System) mounted(slot int) bool { return y.on(mounts(), slot) }

// attach makes a filesystem visible at a folder.
func attach(slot int, name, dir, fs string, flags uintptr, opt string) error {
	if fs == "zfs" {
		return zattach(node(slot), name, dir, flags&syscall.MS_RDONLY != 0)
	}
	return syscall.Mount(node(slot), dir, fs, flags, opt)
}

// detach ends that. It gives EBUSY, and changes nothing, if somebody uses it.
func detach(dir string) error {
	if fsAt(dir) == "zfs" {
		return zdetach(mounts()[dir], dir)
	}
	return syscall.Unmount(dir, 0)
}

var errStuck = errors.New("it doesn't end, because the disk doesn't answer. Restart the server if it stays like this")

// zrun runs one of ZFS's programs. They wait forever for a disk that doesn't answer, and then
// they can't even be ended, so nobody waits for them longer than this.
func zrun(most time.Duration, name string, a ...string) (string, error) {
	type result struct {
		out string
		err error
	}
	end := make(chan result, 1)
	go func() {
		ctx, stop := context.WithTimeout(context.Background(), most)
		defer stop()
		c := exec.CommandContext(ctx, name, a...)
		c.Env = append(os.Environ(), "LC_ALL=C")
		c.WaitDelay = time.Second
		var bad strings.Builder
		c.Stderr = &bad
		out, err := c.Output()
		if err != nil {
			err = fmt.Errorf("%s %s: %w: %s", name, a[0], err, shorten(strings.Join(strings.Fields(bad.String()), " ")))
		}
		end <- result{strings.TrimSpace(string(out)), err}
	}()
	select {
	case r := <-end:
		return r.out, r.err
	case <-time.After(most + 2*time.Second):
		return "", fmt.Errorf("%s %s: %w", name, a[0], errStuck)
	}
}

// closedByUs marks a pool that was closed against writing only because the array failed.
const closedByUs = "org.arknas:failed"

// alone gives the pool on a device. A disk of the array is a pool of its own.
func alone(dev string) (*fsprobe.ZFSLabel, error) {
	i, err := probe(dev)
	if err != nil {
		return nil, err
	}
	if i.Type != "zfs" || i.ZFS == nil {
		return nil, errors.New("there is no ZFS pool on it")
	}
	if why := several(i.ZFS); why != "" {
		return nil, errors.New(why)
	}
	return i.ZFS, nil
}

// several tells why a ZFS device can't be a disk of the array.
func several(l *fsprobe.ZFSLabel) string {
	if l.Role != "" || l.VdevCount != 1 || len(l.Tree.Children) > 0 {
		return "It's one of several drives of a ZFS pool, and a disk of the array has to be a pool of its own."
	}
	return ""
}

func zattach(dev, name, dir string, ro bool) error {
	if err := pool.Module(); err != nil {
		return err
	}
	l, err := alone(dev)
	if err != nil {
		return err
	}
	open, err := zrun(time.Minute, "zpool", "list", "-H", "-o", "name")
	if err != nil {
		return err
	}
	if slices.Contains(strings.Split(open, "\n"), name) {
		return fmt.Errorf("another ZFS pool called %q is open", name)
	}
	// -f: who used it last doesn't matter. The array says which disk this is, and it's here.
	a := []string{"import", "-N", "-f", "-d", dev, "-o", "cachefile=none"}
	if ro {
		a = append(a, "-o", "readonly=on")
	} else {
		a = append(a, "-o", "failmode=continue") // programs get an error instead of waiting forever
	}
	if l.Pool != name {
		a = append(a, "-t")
	}
	if _, err := zrun(10*time.Minute, "zpool", append(a, strconv.FormatUint(l.PoolGUID, 10), name)...); err != nil {
		return err
	}
	if err = zmount(name, dir, ro); err != nil {
		_, e := zrun(2*time.Minute, "zpool", "export", name)
		return errors.Join(err, e)
	}
	return nil
}

// zset is a dataset and where it belongs.
type zset struct{ name, at string }

// zplaces sorts out which datasets are mounted where. Where they were last is stored on the
// disk, which may have had another place then. What belongs outside of the disk's folder or
// has a key of its own is left out.
func zplaces(list, name, dir string) (out []zset, notes []string) {
	root := ""
	for _, x := range strings.Split(list, "\n") {
		f := strings.SplitN(x, "\t", 4) // mountpoint, canmount, keystatus, name
		if len(f) != 4 {
			continue
		}
		at, can, key, set := f[0], f[1], f[2], f[3]
		if set == name { // always the first one
			root = at
			out = append(out, zset{set, dir})
			continue
		}
		below, ok := strings.CutPrefix(at, strings.TrimSuffix(root, "/")+"/")
		switch {
		case can != "on" || at == "none" || at == "legacy":
		case !strings.HasPrefix(root, "/") || !ok || below == "" || filepath.Clean("/"+below) != "/"+below:
			notes = append(notes, fmt.Sprintf("the dataset %s belongs at %s, outside of this disk, so it isn't open", strings.TrimPrefix(set, name+"/"), at))
		case key == "unavailable":
			notes = append(notes, fmt.Sprintf("the dataset %s has a password of its own, so it isn't open", strings.TrimPrefix(set, name+"/")))
		default:
			out = append(out, zset{set, filepath.Join(dir, below)})
		}
	}
	if len(out) > 1 {
		slices.SortStableFunc(out[1:], func(a, b zset) int { return strings.Compare(a.at, b.at) }) // outer folders first
	}
	return out, notes
}

func zmount(name, dir string, ro bool) error {
	if !ro { // what closing it after a failure left
		if v, err := zrun(time.Minute, "zfs", "get", "-H", "-s", "local", "-o", "value", closedByUs, name); err == nil && v == "on" {
			if _, err := zrun(time.Minute, "zfs", "inherit", "readonly", name); err != nil {
				return err
			}
			zrun(time.Minute, "zfs", "inherit", closedByUs, name)
		}
	}
	list, err := zrun(5*time.Minute, "zfs", "list", "-H", "-r", "-t", "filesystem", "-o", "mountpoint,canmount,keystatus,name", name)
	if err != nil {
		return err
	}
	sets, notes := zplaces(list, name, dir)
	if len(sets) == 0 {
		return errors.New("it has no filesystem")
	}
	// The disk may have had another place in the array. What is stored there is put right, as
	// Unraid does it, so that new datasets appear at the right place. -u: without mounting.
	if at, _, _ := strings.Cut(list, "\t"); !ro && strings.HasPrefix(at, "/") && at != dir {
		if _, err := zrun(time.Minute, "zfs", "set", "-u", "mountpoint="+dir, name); err != nil {
			notes = append(notes, err.Error())
		}
	}
	how := "zfsutil,noatime"
	if ro {
		how += ",ro"
	}
	for i, s := range sets {
		if i > 0 {
			if err := inner(dir, s.at, ro); err != nil {
				notes = append(notes, fmt.Sprintf("the dataset %s isn't open: %v", strings.TrimPrefix(s.name, name+"/"), err))
				continue
			}
		}
		if _, err := zrun(5*time.Minute, "mount", "-t", "zfs", "-o", how, s.name, s.at); err != nil {
			zleave(name, dir)
			return err
		}
	}
	for _, n := range notes {
		log.Printf("%s: %s", name, n)
	}
	return nil
}

// inner makes the folder for a dataset inside of the disk. A link there would lead elsewhere.
func inner(dir, at string, ro bool) error {
	rest := strings.TrimPrefix(at, dir+"/")
	for p := dir; rest != ""; {
		var n string
		n, rest, _ = strings.Cut(rest, "/")
		p = filepath.Join(p, n)
		i, err := os.Lstat(p)
		if os.IsNotExist(err) && !ro {
			err = os.Mkdir(p, 0o777)
		} else if err == nil && !i.IsDir() {
			err = fmt.Errorf("%s isn't a folder", p)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// zmounted lists where the datasets of an open pool are mounted, the innermost first. Snapshots
// that somebody looked into count too.
func zmounted(name string) (out []zset) {
	for at, from := range mounts() {
		if from == name || strings.HasPrefix(from, name+"/") || strings.HasPrefix(from, name+"@") {
			out = append(out, zset{mnt.Plain(from), mnt.Plain(at)})
		}
	}
	slices.SortFunc(out, func(a, b zset) int { return strings.Compare(b.at, a.at) })
	return out
}

// zleave unmounts all of a pool. If that isn't possible, all is as before.
func zleave(name, dir string) error {
	ro := readonly(dir)
	for i, s := range zmounted(name) {
		err := syscall.Unmount(s.at, 0)
		if err == nil {
			continue
		}
		if i > 0 {
			if e := zagain(name, dir, ro); e != nil {
				return errors.Join(err, e)
			}
		}
		return err
	}
	return nil
}

// zagain mounts those datasets that aren't.
func zagain(name, dir string, ro bool) error {
	list, err := zrun(time.Minute, "zfs", "list", "-H", "-r", "-t", "filesystem", "-o", "mountpoint,canmount,keystatus,name", name)
	if err != nil {
		return err
	}
	sets, _ := zplaces(list, name, dir)
	have := zmounted(name)
	how := "zfsutil,noatime"
	if ro {
		how += ",ro"
	}
	var bad []error
	for _, s := range sets {
		if slices.Contains(have, s) {
			continue
		}
		if _, err := zrun(time.Minute, "mount", "-t", "zfs", "-o", how, s.name, s.at); err != nil {
			bad = append(bad, err)
		}
	}
	return errors.Join(bad...)
}

func zdetach(name, dir string) error {
	ro := readonly(dir)
	if err := zleave(name, dir); err != nil {
		return err
	}
	var err error
	for i := 0; i < 25; i++ { // something may look at it for a moment
		if _, err = zrun(10*time.Minute, "zpool", "export", name); err == nil || errors.Is(err, errStuck) || !strings.Contains(err.Error(), "busy") {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if err == nil {
		return nil
	}
	if halted(name) {
		return fmt.Errorf("ZFS can't let go of a disk that failed (%w). Restart the server", err)
	}
	if strings.Contains(err.Error(), "busy") {
		err = syscall.EBUSY
	}
	return errors.Join(err, zagain(name, dir, ro))
}

// halted reports whether ZFS stopped writing to a pool because its disk failed.
func halted(name string) bool {
	b, _ := os.ReadFile("/proc/spl/kstat/zfs/" + name + "/state")
	return strings.TrimSpace(string(b)) == "SUSPENDED"
}

// zclose makes an open pool read-only. Unlike other filesystems ZFS can do that while files are
// open for writing.
func zclose(name string) error {
	if halted(name) { // it writes nothing any more
		return nil
	}
	whole := true
	for _, s := range zmounted(name) {
		if syscall.Mount("", s.at, "", syscall.MS_REMOUNT|syscall.MS_RDONLY|syscall.MS_NOATIME, "") != nil && !strings.Contains(s.name, "@") {
			whole = false
		}
	}
	var err error
	if !whole {
		_, err = zrun(30*time.Second, "zfs", "set", closedByUs+"=on", "readonly=on", name)
	}
	if err == nil {
		_, err = zrun(30*time.Second, "zpool", "sync", name)
	}
	if err != nil && halted(name) {
		return nil
	}
	return err
}

// zcheck reads all that ZFS itself keeps on a disk: every folder, and what is known of every
// file. ZFS compares the checksums and repairs what it can, as it keeps two copies of these.
func zcheck(name, dir string, pulse func() error) (problem string, err error) {
	last, bad := time.Now(), ""
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil {
			_, err = d.Info()
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			if bad == "" {
				bad = err.Error()
			}
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if time.Since(last) > 2*time.Second {
			last = time.Now()
			return pulse()
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return zstate(name, bad)
}

// zstate asks ZFS whether it knows of damage.
func zstate(name, bad string) (string, error) {
	out, err := zrun(time.Minute, "zpool", "status", "-v", name)
	if err != nil {
		return "", err
	}
	_, e, _ := strings.Cut(out, "errors: ")
	if e = strings.TrimSpace(e); bad == "" && (e == "" || strings.HasPrefix(e, "No known data errors")) {
		return "", nil
	}
	if bad != "" && strings.HasPrefix(e, "No known") {
		e = bad
	}
	return tail(e, 8), nil
}

// zscrub lets ZFS read all of a disk and compare it, while it's in use.
func zscrub(name string, pulse func() error) (string, error) {
	if _, err := zrun(time.Minute, "zpool", "scrub", name); err != nil && !strings.Contains(err.Error(), "currently scrubbing") {
		return "", err
	}
	for {
		out, err := zrun(time.Minute, "zpool", "status", name)
		if err != nil {
			return "", err
		}
		if !strings.Contains(out, "scrub in progress") {
			break
		}
		if err := pulse(); err != nil {
			zrun(time.Minute, "zpool", "scrub", "-s", name)
			return "", err
		}
		time.Sleep(2 * time.Second)
	}
	return zstate(name, "")
}

// zlook opens a disk that isn't open for a moment, without writing to it.
func (y *System) zlook(slot int, f func(name, dir string) error) (err error) {
	if err := os.MkdirAll(y.Run, 0o755); err != nil {
		return err
	}
	dir, err := os.MkdirTemp(y.Run, "look-")
	if err != nil {
		return err
	}
	defer os.Remove(dir)
	name := "arknas-look-" + zname(slot)
	if err := attach(slot, name, dir, "zfs", syscall.MS_RDONLY|syscall.MS_NOATIME, ""); err != nil {
		return err
	}
	return errors.Join(f(name, dir), patiently(dir))
}

// patiently detaches what only we used, so it can only be busy for a moment.
func patiently(dir string) (err error) {
	for i := 0; ; i++ {
		if err = detach(dir); err == nil || i == 50 {
			return err
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// zmake makes a pool that Unraid can read since version 7, and closes it again.
func (y *System) zmake(slot int) error {
	if err := pool.Module(); err != nil {
		return err
	}
	// The program mounts it at once, but /mnt can't be written. So that happens below another folder.
	if err := os.MkdirAll(y.Run, 0o755); err != nil {
		return err
	}
	aside, err := os.MkdirTemp(y.Run, "make-")
	if err != nil {
		return err
	}
	dir := y.folder(slot)
	a := append([]string{"create", "-f", "-R", aside}, pool.Portable...)
	if _, err = zrun(10*time.Minute, "zpool", append(a, "-m", dir, zname(slot), node(slot))...); err == nil {
		_, err = zrun(5*time.Minute, "zpool", "export", zname(slot))
	}
	for at := aside + dir; strings.HasPrefix(at, aside); at = filepath.Dir(at) {
		os.Remove(at) // only empty folders go
	}
	return err
}

// zgrow lets a pool use the whole device.
func zgrow(slot int, device uint64) error {
	size := func() (uint64, error) {
		s, err := zrun(time.Minute, "zpool", "get", "-Hp", "-o", "value", "size", zname(slot))
		if err != nil {
			return 0, err
		}
		return strconv.ParseUint(s, 10, 64)
	}
	before, err := size()
	if err != nil {
		return err
	}
	if _, err := zrun(5*time.Minute, "zpool", "online", "-e", zname(slot), strconv.FormatUint(device, 10)); err != nil {
		return err
	}
	after, err := size()
	if err == nil && after <= before {
		err = errors.New("it has the same size as before")
	}
	return err
}
