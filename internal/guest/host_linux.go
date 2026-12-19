package guest

import (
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
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"arrayinspect/internal/disk"
	"arrayinspect/internal/guard"
	"arrayinspect/internal/luks"
	"arrayinspect/internal/mnt"
	"arrayinspect/internal/stick"
	"arrayinspect/internal/users"
)

// Linux is the running system.
type Linux struct {
	Mnt string // "/mnt"
	Run string // a folder in memory that only root can read
	// Used names the drives of the array and the pools, which are left alone.
	Used  func() (map[string]bool, error)
	Leave func(dir string) (done func())

	mu   sync.Mutex
	seen map[string][]Part // by drive and the number that the kernel gave to this plugging in
}

func word(f string) string { b, _ := os.ReadFile(f); return strings.TrimSpace(string(b)) }

// turn changes each time something is plugged in, also under the same name, and when its
// partitions change, as when a drive is erased or made a boot drive.
func turn(name string) string {
	return name + " " + word("/sys/block/"+name+"/diskseq") + layout("/sys", name)
}

// Setup makes the folder. Like the one above it, nobody can write there while nothing is open.
func (l *Linux) Setup() error {
	d := filepath.Join(l.Mnt, Drives)
	if _, err := os.Stat(d); os.IsNotExist(err) {
		if err := mnt.Make(d); err != nil {
			return err
		}
	}
	return mnt.Shield(d, filepath.Join(l.Run, "guests", Drives))
}

func (l *Linux) Scan() ([]Drive, error) {
	used, err := l.Used()
	if err != nil {
		return nil, err // then it isn't certain which drives are free
	}
	ds, err := disk.Scan("/sys")
	if err != nil {
		return nil, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	old := l.seen
	l.seen = map[string][]Part{}
	var out []Drive
	for _, d := range ds {
		if used[d.Name] || strings.HasPrefix(d.Name, "nmd") || strings.HasPrefix(d.Name, "zd") {
			continue
		}
		k := turn(d.Name)
		ps, ok := old[k]
		if !ok {
			ps = read(d.Name)
		}
		l.seen[k] = ps
		if ps == nil { // it's the server's own
			continue
		}
		out = append(out, Drive{Device: d.Name, Model: d.Model, Serial: d.Serial, Bytes: d.Bytes, USB: d.Transport == "usb", Parts: ps})
	}
	return out, nil
}

// read finds the filesystems on a drive. nil says that the server starts from it.
func read(name string) []Part {
	if stick.IsOurs(name, "") {
		return nil
	}
	out := []Part{}
	devs := []string{}
	ps, _ := filepath.Glob("/sys/block/" + name + "/" + name + "*/partition")
	for _, p := range ps {
		devs = append(devs, filepath.Base(filepath.Dir(p)))
	}
	slices.SortFunc(devs, func(a, b string) int {
		if len(a) != len(b) {
			return len(a) - len(b)
		}
		return strings.Compare(a, b)
	})
	if len(devs) == 0 {
		devs = []string{name}
	}
	for _, dev := range devs {
		ctx, done := context.WithTimeout(context.Background(), time.Minute)
		b, _ := exec.CommandContext(ctx, "blkid", "-p", "-o", "export", "/dev/"+dev).Output()
		done()
		v := map[string]string{}
		for _, x := range strings.Split(string(b), "\n") {
			if k, x, ok := strings.Cut(x, "="); ok {
				v[k] = unescape(x)
			}
		}
		n, _ := strconv.ParseInt(word("/sys/class/block/"+dev+"/size"), 10, 64)
		if p, ok := judge(v, len(devs) == 1); ok {
			p.Device, p.Bytes = dev, n*512
			out = append(out, p)
		}
	}
	return out
}

func unescape(s string) string { return strings.ReplaceAll(s, `\`, "") }

func (l *Linux) Open(drive string, p Part, dir string, write bool) (err error) {
	k, ok := kinds[p.FS]
	if !ok && !(p.FS == "encrypted" && len(p.key) > 0) {
		return refuse("%s can't be opened here", p.FS)
	}
	if hs, _ := os.ReadDir("/sys/class/block/" + p.Device + "/holders"); len(hs) > 0 || guard.Busy(p.Device) {
		return refuse("something else uses this drive")
	}
	if err := mnt.Make(dir); err != nil && !os.IsExist(err) {
		return err
	}
	if write {
		if err := guard.UnlockPart(drive, p.Device); err != nil {
			return errors.Join(err, l.relock(drive), mnt.Drop(dir))
		}
	}
	from := "/dev/" + p.Device
	if p.FS == "encrypted" {
		from = "/dev/mapper/" + sealed + p.Device
		a := []string{"open", "--type", "luks", "--key-file", "KEY0", "/dev/" + p.Device, sealed + p.Device}
		if !write {
			a = append([]string{"--readonly"}, a...)
		}
		err := luks.Run([]luks.Secret{p.key}, a...)
		if errors.Is(err, luks.ErrKey) {
			err = refuse("this key doesn't open the drive")
		}
		if err == nil {
			b, _ := exec.Command("blkid", "-p", "-o", "value", "-s", "TYPE", from).Output()
			p.FS = strings.TrimSpace(string(b))
			if k, ok = kinds[p.FS]; !ok {
				err = refuse("what is on the encrypted drive isn't known here")
			}
		}
		if err != nil {
			unseal(p.Device)
			return errors.Join(err, l.relock(drive), mnt.Drop(dir))
		}
	}
	// What fails from here on locks it again.
	defer func() {
		if err != nil {
			unseal(p.Device)
		}
	}()
	flags, how := uintptr(unix.MS_NOSUID|unix.MS_NODEV|unix.MS_NOATIME), k.write
	if !write {
		flags, how = flags|unix.MS_RDONLY, k.read
	}
	if k.owner {
		how = strings.Trim(how+fmt.Sprintf(",uid=%d,gid=%d,umask=0", users.Guest, users.Group), ",")
	}
	if err := exec.Command("modprobe", "-q", "--", k.module).Run(); err != nil && k.module != "vfat" {
		return errors.Join(fmt.Errorf("the system can't read %s: %w", p.FS, err), l.relock(drive), mnt.Drop(dir))
	}
	if err := unix.Mount(from, dir, k.module, flags, how); err != nil {
		return errors.Join(why(p.FS, write, err), l.relock(drive), mnt.Drop(dir))
	}
	if err := l.note(dir, turn(drive)+map[bool]string{true: "\nwrite"}[write]); err != nil {
		return errors.Join(err, l.Close(dir, true))
	}
	if write && mnt.ReadOnly(dir) {
		return errors.Join(refuse("the drive only lets itself be read. It may have a switch for that"), l.Close(dir, true))
	}
	return nil
}

// sealed begins the names of encrypted drives that are open.
const sealed = "arknas-guest-"

// unseal forgets the key of an encrypted drive. Nothing happens with others.
func unseal(dev string) {
	if _, err := os.Lstat("/dev/mapper/" + sealed + dev); err != nil {
		return
	}
	for range 20 {
		if luks.Run(nil, "close", sealed+dev) == nil {
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
	luks.Run(nil, "close", "--deferred", sealed+dev)
}

// Prepare erases a drive and makes one filesystem on it.
func (l *Linux) Prepare(drive, label string, key luks.Secret) (err error) {
	hs, _ := filepath.Glob("/sys/block/" + drive + "/holders/*")
	more, _ := filepath.Glob("/sys/block/" + drive + "/" + drive + "*/holders/*")
	if len(hs)+len(more) > 0 || guard.Busy(drive) {
		return refuse("something else uses this drive")
	}
	if err := guard.Unlock(drive); err != nil {
		return errors.Join(err, l.relock(drive))
	}
	defer func() {
		l.mu.Lock()
		delete(l.seen, turn(drive))
		l.mu.Unlock()
		err = errors.Join(err, l.relock(drive))
	}()
	run := func(name string, a ...string) error {
		ctx, done := context.WithTimeout(context.Background(), 10*time.Minute)
		defer done()
		if out, err := exec.CommandContext(ctx, name, a...).CombinedOutput(); err != nil {
			return fmt.Errorf("%s: %w: %s", name, err, strings.Join(strings.Fields(string(out)), " "))
		}
		return nil
	}
	disk := "/dev/" + drive
	ps, _ := filepath.Glob("/sys/block/" + drive + "/" + drive + "*/partition")
	for _, p := range ps {
		if err := run("wipefs", "-a", "-q", "/dev/"+filepath.Base(filepath.Dir(p))); err != nil {
			return err
		}
	}
	if err := run("wipefs", "-a", "-q", disk); err != nil {
		return err
	}
	if err := run("sgdisk", "-Z", "-o", "-n", "1:0:0", "-t", "1:8300", "-c", "1:"+Mine, disk); err != nil {
		return err
	}
	run("partprobe", disk)
	run("udevadm", "settle", "-t", "20")
	ps, _ = filepath.Glob("/sys/block/" + drive + "/" + drive + "*/partition")
	if len(ps) != 1 {
		return errors.New("the system doesn't see the new partition. Unplug the drive, and plug it in again")
	}
	dev := filepath.Base(filepath.Dir(ps[0]))
	if err := guard.UnlockPart(drive, dev); err != nil {
		return err
	}
	at := "/dev/" + dev
	if len(key) > 0 {
		if err := luks.Run([]luks.Secret{key}, "luksFormat", "--type", "luks2", "--key-file", "KEY0", at); err != nil {
			return err
		}
		if err := luks.Run([]luks.Secret{key}, "open", "--type", "luks", "--key-file", "KEY0", at, sealed+dev); err != nil {
			return err
		}
		defer unseal(dev)
		at = "/dev/mapper/" + sealed + dev
	}
	if err := run("mkfs.xfs", "-q", "-f", "-L", label, at); err != nil {
		return err
	}
	return run("blockdev", "--flushbufs", disk)
}

// relock makes a drive impossible to change again, if nothing on it's open for that.
func (l *Linux) relock(drive string) error {
	for dir, dev := range l.Here() {
		if of(dev) == drive && !mnt.ReadOnly(dir) {
			return nil
		}
	}
	if _, err := os.Stat("/sys/block/" + drive); err != nil {
		return nil // it's gone
	}
	return guard.LockNew(drive)
}

// of names the drive that a partition is on.
func of(dev string) string {
	if at, err := filepath.EvalSymlinks("/sys/class/block/" + dev); err == nil {
		if _, err := os.Stat(at + "/partition"); err == nil {
			return filepath.Base(filepath.Dir(at))
		}
	}
	return dev
}

func why(fs string, write bool, err error) error {
	switch {
	case fs == "ntfs" && write:
		return refuse("Windows hasn't let go of this drive, so it can only be read. In Windows, switch “Fast startup” off, shut it down, and eject the drive there")
	case errors.Is(err, unix.EUCLEAN), errors.Is(err, unix.EIO), errors.Is(err, unix.EINVAL):
		return refuse("the files on it can't be opened. The filesystem (%s) may be damaged: %v", fs, err)
	}
	return fmt.Errorf("it can't be opened: %w", err)
}
func (l *Linux) Close(dir string, now bool) error {
	dev := l.Here()[dir]
	if now {
		if err := unix.Unmount(dir, unix.MNT_DETACH); err != nil {
			return err
		}
	} else {
		var err error
		for range 20 {
			if err = unix.Unmount(dir, 0); err != unix.EBUSY {
				break
			}
			time.Sleep(250 * time.Millisecond)
		}
		if err == unix.EBUSY {
			return refuse("it's still being used by %s", strings.Join(mnt.Users(dir), ", "))
		} else if err != nil {
			return err
		}
	}
	err := mnt.Drop(dir)
	l.note(dir, "")
	if dev != "" {
		unseal(dev)
		drive := of(dev)
		if err := exec.Command("blockdev", "--flushbufs", "/dev/"+drive).Run(); err != nil && !now {
			return fmt.Errorf("the last changes may not be on the drive: %w", err)
		}
		return errors.Join(err, l.relock(drive))
	}
	return err
}

// Here also finds what an earlier run of the daemon opened.
func (l *Linux) Here() map[string]string {
	out := map[string]string{}
	for at, from := range mnt.Table() {
		if filepath.Dir(at) == filepath.Join(l.Mnt, Drives) {
			out[at] = strings.TrimPrefix(strings.TrimPrefix(from, "/dev/mapper/"+sealed), "/dev/")
		}
	}
	return out
}

// note remembers which drive was opened somewhere, also for the next run of the daemon.
func (l *Linux) note(dir, as string) error {
	f := filepath.Join(l.Run, "guests", "open-"+filepath.Base(dir))
	if as == "" {
		os.Remove(f)
		return nil
	}
	return os.WriteFile(f, []byte(as), 0o600)
}

func (l *Linux) Plugged(dir string) bool {
	dev := l.Here()[dir]
	if dev == "" {
		return false
	}
	d := of(dev)
	if _, err := os.Stat("/sys/block/" + d); err != nil {
		return false
	}
	// Another drive may have got the name since.
	was, _, _ := strings.Cut(l.noted(dir), "\n")
	return was == "" || was == turn(d)
}

func (l *Linux) noted(dir string) string {
	return word(filepath.Join(l.Run, "guests", "open-"+filepath.Base(dir)))
}

func (l *Linux) Wrote(dir string) bool { return strings.HasSuffix(l.noted(dir), "\nwrite") }

func (*Linux) Writable(dir string) bool { return !mnt.ReadOnly(dir) }

func (*Linux) Room(dir string) uint64 {
	var st syscall.Statfs_t
	if syscall.Statfs(dir, &st) != nil {
		return 0
	}
	return uint64(st.Blocks-st.Bfree) * uint64(st.Bsize)
}

func (l *Linux) Leaving(dir string) func() {
	if l.Leave == nil {
		return func() {}
	}
	return l.Leave(dir)
}
