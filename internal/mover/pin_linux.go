package mover

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"

	"golang.org/x/sys/unix"
)

// Other programs can write in shares, and could put a link to somewhere else in the place of
// a folder at any moment. The mover is root, so it would change files there. That's why it
// works in a view of its own of each pool and disk, in which the kernel follows no links.

type view struct {
	f *os.File
	n int // how many use it
}

var (
	viewing sync.Mutex
	views   = map[string]*view{}
)

// pin makes the views of these places. They have to be let go before anything is unmounted.
func pin(ps ...Place) (release func(), err error) {
	viewing.Lock()
	defer viewing.Unlock()
	var mine []string
	release = func() {
		viewing.Lock()
		defer viewing.Unlock()
		for _, d := range mine {
			if views[d].n--; views[d].n == 0 {
				views[d].f.Close()
				delete(views, d)
			}
		}
		mine = nil
	}
	for _, p := range ps {
		if v := views[p.Dir]; v != nil {
			v.n++
			mine = append(mine, p.Dir)
			continue
		}
		fd, err := unix.OpenTree(unix.AT_FDCWD, p.Dir, unix.OPEN_TREE_CLONE|unix.OPEN_TREE_CLOEXEC|unix.AT_RECURSIVE|unix.AT_SYMLINK_NOFOLLOW)
		if errors.Is(err, unix.ENOENT) {
			continue // then nothing is there
		}
		if err == nil {
			f := os.NewFile(uintptr(fd), p.Dir)
			if err = unix.MountSetattr(fd, "", unix.AT_EMPTY_PATH|unix.AT_RECURSIVE, &unix.MountAttr{Attr_set: unix.MOUNT_ATTR_NOSYMFOLLOW, Propagation: unix.MS_PRIVATE}); err == nil {
				views[p.Dir] = &view{f, 1}
				mine = append(mine, p.Dir)
				continue
			}
			f.Close()
		}
		viewing.Unlock()
		release()
		viewing.Lock()
		return func() {}, fmt.Errorf("%s can't be looked at safely: %w", p.Name, err)
	}
	return release, nil
}

// at is where a file of this place is found.
func (p Place) at(name string) string {
	viewing.Lock()
	defer viewing.Unlock()
	if v := views[p.Dir]; v != nil {
		return filepath.Join(via(v.f), name)
	}
	return filepath.Join(p.Dir, name)
}

// own opens the journal, or a new one. Others could have put something else there.
func own(path string, flags int) (*os.File, error) {
	f, err := os.OpenFile(path, flags|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0o600)
	if err != nil {
		return nil, err
	}
	if s, err := fstat(f); err != nil || s.Mode&syscall.S_IFMT != syscall.S_IFREG || s.Uid != 0 || s.Mode&0o022 != 0 || s.Nlink != 1 {
		f.Close()
		return nil, &fs.PathError{Op: "use", Path: journalName, Err: errors.New("the file " + journalName + " isn't the mover's")}
	}
	return f, nil
}

// sound reports whether all names in an entry are of files in this place.
func (e entry) sound() bool {
	if len(e.Names) != len(e.Old) {
		return false
	}
	for _, o := range append(e.Old[:len(e.Old):len(e.Old)], e.Go...) {
		if !strings.HasPrefix(o, secret) || strings.Contains(o, "/") {
			return false
		}
	}
	for _, n := range append(e.Names[:len(e.Names):len(e.Names)], e.Link) {
		if n != "" && !filepath.IsLocal(n) || n == "" && e.Link == "" && len(e.Names) == 0 && len(e.Go) == 0 {
			return false
		}
	}
	return true
}
