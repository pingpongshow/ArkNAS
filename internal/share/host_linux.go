package share

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"arrayinspect/internal/mnt"
)

// Linux shows the shares with mergerfs. It runs as a service of its own, so that a restart
// of the daemon doesn't take the files away from anyone.
type Linux struct {
	At  string // such as /mnt/user
	Run string // a folder for the rules
	// Start starts mergerfs. If it's nil, it's a service.
	Start func(args []string) error

	rules, dirs string // as they were last set
}

const unit = "arknas-shares"

const control = ".mergerfs"

// owner is who files on Unraid's shares belong to: nobody, in the group users.
const uid, gid = 99, 100

func (l *Linux) Where() string { return l.At }

func (l *Linux) Free(dir string) (size, free int64, err error) {
	var st syscall.Statfs_t
	err = syscall.Statfs(dir, &st)
	return int64(st.Blocks) * st.Frsize, int64(st.Bavail) * st.Frsize, err
}

// Make uses a dataset of its own on a ZFS pool, so that there can be snapshots of one share.
func (l *Linux) Make(dir string) error {
	if set := dataset(filepath.Dir(dir)); set != "" && zfsName.MatchString(filepath.Base(dir)) {
		if _, err := os.Lstat(dir); err == nil {
			return &os.PathError{Op: "mkdir", Path: dir, Err: os.ErrExist}
		}
		if err := zfs("create", set+"/"+filepath.Base(dir)); err != nil {
			return err
		}
		if dataset(dir) == "" {
			return fmt.Errorf("the dataset of %s isn't where it should be", dir)
		}
	} else if err := os.Mkdir(dir, 0o777); err != nil {
		return err
	}
	return errors.Join(os.Chmod(dir, 0o777), os.Chown(dir, uid, gid))
}

var zfsName = regexp.MustCompile(`^[A-Za-z0-9_.:][A-Za-z0-9 _.:-]*$`)

// dataset is the one whose folder this is, or "".
func dataset(dir string) string {
	var s syscall.Statfs_t
	if syscall.Statfs(dir, &s) != nil || s.Type != 0x2fc12fc1 {
		return ""
	}
	return strings.ReplaceAll(mnt.Table()[strings.ReplaceAll(dir, " ", `\040`)], `\040`, " ")
}

func zfs(a ...string) error {
	out, err := exec.Command("zfs", a...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("zfs %s: %w: %s", a[0], err, strings.Join(strings.Fields(string(out)), " "))
	}
	return nil
}

// Remove removes an empty folder. A dataset with snapshots isn't empty.
func (l *Linux) Remove(dir string) error {
	set := dataset(dir)
	if set == "" {
		return os.Remove(dir)
	}
	out, err := exec.Command("zfs", "list", "-H", "-d", "1", "-t", "snapshot", "-o", "name", set).Output()
	if err != nil {
		return err
	} else if n := len(strings.Fields(string(out))); n > 0 {
		return no("there are still snapshots of %s, which hold its former files. Remove them on the page ZFS first", dir)
	}
	if err := zfs("destroy", set); err != nil {
		return err
	}
	if err := os.Remove(dir); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// Rename gives a share's folder another name.
func (l *Linux) Rename(dir, to string) error {
	set := dataset(dir)
	if set == "" {
		return os.Rename(dir, to)
	}
	if !zfsName.MatchString(filepath.Base(to)) {
		return errors.New("on a ZFS pool the name of a share can only have letters from a to z, digits, spaces and the characters _ . : -")
	}
	return zfs("rename", set, path.Dir(set)+"/"+filepath.Base(to))
}

func (l *Linux) set(key, value string) error {
	if err := syscall.Setxattr(filepath.Join(l.At, control), "user.mergerfs."+key, []byte(value), 0); err != nil {
		return fmt.Errorf("the shares can't be changed (%s): %w", key, err)
	}
	return nil
}

func (l *Linux) get(key string) (string, error) {
	b := make([]byte, 64<<10)
	n, err := syscall.Getxattr(filepath.Join(l.At, control), "user.mergerfs."+key, b)
	return string(b[:max(n, 0)]), err
}

func (l *Linux) Show(dirs []string, rules string) error {
	_, up := mnt.Table()[l.At]
	if up {
		if _, err := l.get("version"); err != nil { // it ended, and its place is still there
			if err := syscall.Unmount(l.At, syscall.MNT_DETACH); err != nil {
				return err
			}
			up = false
		}
	}
	if len(dirs) == 0 {
		l.rules, l.dirs = "", ""
		if !up {
			return nil
		}
		err := syscall.Unmount(l.At, 0)
		if err == nil {
			mnt.Drop(l.At)
			return nil
		}
		// Someone looks at it. It goes on without any storage, so that can be unmounted.
		return l.set("branches", "")
	}
	file := filepath.Join(l.Run, "shares")
	var all []string
	for _, d := range dirs {
		all = append(all, d+"=RW")
	}
	branches := strings.Join(all, ":")
	if !up {
		l.rules, l.dirs = "", ""
		if err := os.MkdirAll(l.Run, 0o755); err != nil {
			return err
		}
		if err := replace(file, []byte(rules)); err != nil {
			return err
		}
		if err := mnt.Make(l.At); err != nil && !os.IsExist(err) {
			return err
		}
		if err := l.start(branches, file); err != nil {
			mnt.Drop(l.At)
			return err
		}
		l.rules, l.dirs = rules, branches
		return nil
	}
	if l.rules != rules {
		if err := replace(file, []byte(rules)); err != nil {
			return err
		}
		if err := l.set("shares", file); err != nil {
			return err
		}
		l.rules = rules
	}
	// It may have changed this by itself: a disk that can't be written any more becomes
	// read-only there, and has to be told when it's in order again.
	if now, err := l.get("branches"); err != nil {
		return err
	} else if now != branches {
		if err := l.set("branches", branches); err != nil {
			return err
		}
	}
	l.dirs = branches
	return nil
}

func (l *Linux) start(branches, file string) error {
	args := []string{"-f", "-o", strings.Join([]string{
		"shares=" + file, "category.create=share", "moveonenospc=false", "minfreespace=0",
		"fsname=user", "cache.files=auto-full", "passthrough.io=rw", "func.readdir=cor:4",
		// Asking every time costs little, and a file is never placed by an old number.
		"cache.statfs=0",
	}, ","), branches, l.At}
	start := l.Start
	if start == nil {
		start = func(a []string) error { return service(filepath.Join(l.Run, "start"), a) }
	}
	if err := start(args); err != nil {
		return err
	}
	for range 100 {
		if _, err := l.get("version"); err == nil {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return errors.New("the shares can't be shown: mergerfs didn't start. See journalctl -u " + unit)
}

// service starts mergerfs as a service. Its unit is in the system image; see
// arknas-shares.service. When the server is switched off, it ends after everything that
// uses the shares, and before the storage daemon unmounts the disks.
func service(file string, args []string) error {
	exec.Command("systemctl", "stop", unit+".service").Run() // one that hangs
	exec.Command("systemctl", "reset-failed", unit+".service").Run()
	// The last three say what is shown, and where.
	n := len(args) - 3
	text := fmt.Sprintf("OPTIONS=%q\nBRANCHES=%q\nAT=%q\n", args[n], args[n+1], args[n+2])
	if err := replace(file, []byte(text)); err != nil {
		return err
	}
	if out, err := exec.Command("systemctl", "start", unit+".service").CombinedOutput(); err != nil {
		return fmt.Errorf("the shares can't be shown: %s", strings.TrimSpace(string(out)))
	}
	return nil
}
