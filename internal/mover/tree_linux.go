package mover

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// A tree is a whole folder that gets another home while people go on using it. Copy is
// called again and again until nothing was different any more. Then the copy takes the
// folder's place, and Settle brings what somebody wrote in the last moment, and removes the
// old files.

// Weigh counts what is in a folder, and refuses what couldn't be taken along.
func Weigh(ctx context.Context, dir string) (files, size int64, err error) {
	top, err := stat(dir)
	if err != nil {
		return 0, 0, err
	}
	links := map[uint64]uint64{} // how many names of a file are still somewhere else
	one := map[uint64]string{}
	err = filepath.WalkDir(dir, func(p string, _ fs.DirEntry, err error) error {
		if err = errors.Join(err, ctx.Err()); err != nil {
			return err
		}
		s, err := stat(p)
		if errors.Is(err, syscall.ENOENT) && p != dir {
			return nil
		} else if err != nil {
			return err
		}
		if s.Dev != top.Dev {
			return fmt.Errorf("another dataset or filesystem is in it: %s", rel(dir, p))
		}
		if s.Mode&syscall.S_IFMT == syscall.S_IFDIR {
			return nil
		}
		files++
		if s.Nlink > 1 {
			if n, ok := links[s.Ino]; ok {
				links[s.Ino] = n - 1
				return nil
			}
			links[s.Ino], one[s.Ino] = uint64(s.Nlink)-1, rel(dir, p)
		}
		size += s.Blocks * 512
		return nil
	})
	if err != nil {
		return 0, 0, err
	}
	for i, n := range links {
		if n > 0 {
			return 0, 0, fmt.Errorf("the file %s has another name outside of this folder (a hard link), and both would become files of their own", one[i])
		}
	}
	return files, size, nil
}

func rel(dir, p string) string { r, _ := filepath.Rel(dir, p); return r }

func typ(s *syscall.Stat_t) uint32 { return s.Mode & syscall.S_IFMT }

// matches reports whether a copy is like its original, judged by everything that is cheap.
func matches(from, to string, a, b *syscall.Stat_t) bool {
	if a.Mode != b.Mode || a.Uid != b.Uid || a.Gid != b.Gid {
		return false
	}
	switch typ(a) {
	case syscall.S_IFREG:
		return a.Size == b.Size && a.Mtim == b.Mtim
	case syscall.S_IFLNK:
		x, e1 := os.Readlink(from)
		y, e2 := os.Readlink(to)
		return e1 == nil && e2 == nil && x == y && a.Mtim == b.Mtim
	case syscall.S_IFCHR, syscall.S_IFBLK:
		return a.Rdev == b.Rdev
	}
	return true
}

func after(t syscall.Timespec, at time.Time) bool { return !time.Unix(t.Sec, t.Nsec).Before(at) }

// Copy makes "to" like "from", with owners, permissions, times, links, attributes and holes.
// It compares each file with its original after copying it. What is alike already, and wasn't
// changed since the given time, is left alone. It returns how much was different.
func Copy(ctx context.Context, from, to string, since time.Time, step func(size int64)) (changed int, err error) {
	stop := func() bool { return ctx.Err() != nil }
	buf := make([]byte, 1<<20)
	type seen struct {
		name string
		anew bool
	}
	names := map[uint64]seen{} // of files with more than one
	type dir struct {
		from, to string
		was      *syscall.Stat_t
	}
	var dirs []dir
	err = filepath.WalkDir(from, func(p string, _ fs.DirEntry, err error) error {
		if err = errors.Join(err, ctx.Err()); err != nil {
			return err
		}
		a, err := stat(p)
		if errors.Is(err, syscall.ENOENT) && p != from { // somebody removed it just now
			return nil
		} else if err != nil {
			return err
		}
		at := filepath.Join(to, rel(from, p))
		b, err := stat(at)
		if err != nil && !errors.Is(err, syscall.ENOENT) {
			return err
		}
		if err == nil && p != from && typ(a) != typ(b) {
			if err := os.RemoveAll(at); err != nil {
				return err
			}
			b = nil
		} else if err != nil {
			b = nil
		}
		if typ(a) == syscall.S_IFDIR {
			if b == nil {
				changed++
				if err := os.Mkdir(at, 0o700); err != nil {
					return err
				}
			}
			dirs = append(dirs, dir{p, at, a})
			// What was removed meanwhile goes here too.
			old, err := os.ReadDir(at)
			if err != nil {
				return err
			}
			for _, e := range old {
				if _, err := stat(filepath.Join(p, e.Name())); errors.Is(err, syscall.ENOENT) {
					changed++
					if err := os.RemoveAll(filepath.Join(at, e.Name())); err != nil {
						return err
					}
				} else if err != nil {
					return err
				}
			}
			return nil
		}
		if a.Nlink > 1 {
			if n, ok := names[a.Ino]; ok {
				if first, err := stat(n.name); err == nil && b != nil && !n.anew && same(first, b) {
					return nil
				}
				changed++
				if err := os.Remove(at); err != nil && !os.IsNotExist(err) {
					return err
				}
				return link(n.name, at, 0)
			}
		}
		fine := b != nil && matches(p, at, a, b) && !after(a.Ctim, since)
		if a.Nlink > 1 {
			names[a.Ino] = seen{at, !fine}
		}
		if fine {
			return nil
		}
		changed++
		if b != nil {
			if err := os.Remove(at); err != nil {
				return err
			}
		}
		if err := single(p, at, a, buf, stop); errors.Is(err, errLeave) {
			return ctx.Err()
		} else if errors.Is(err, syscall.ENOENT) {
			return nil // the next turn notices it
		} else if err != nil {
			return fmt.Errorf("%s: %w", rel(from, p), err)
		}
		if step != nil {
			step(a.Blocks * 512)
		}
		return nil
	})
	if err != nil {
		return changed, err
	}
	for i := len(dirs) - 1; i >= 0; i-- { // the inner ones first, because each change sets the outer one's time
		d := dirs[i]
		if err := errors.Join(attributes(d.from, d.to, d.was), times(d.to, d.was, 0)); err != nil && !errors.Is(err, syscall.ENOENT) {
			return changed, err
		}
	}
	return changed, flush(to)
}

// single copies something that isn't a folder.
func single(from, to string, a *syscall.Stat_t, buf []byte, stop func() bool) error {
	switch typ(a) {
	case syscall.S_IFREG:
	case syscall.S_IFLNK:
		l, err := os.Readlink(from)
		if err != nil {
			return err
		}
		return errors.Join(os.Symlink(l, to), os.Lchown(to, int(a.Uid), int(a.Gid)), times(to, a, 0x100))
	default:
		if err := syscall.Mknod(to, a.Mode, int(a.Rdev)); err != nil {
			return err
		}
		return errors.Join(attributes(from, to, a), times(to, a, 0))
	}
	f, err := os.OpenFile(from, os.O_RDONLY|noAtime, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	t, err := os.OpenFile(to, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer t.Close()
	if err := contents(t, f, a.Size, buf, stop); err != nil {
		if err.Error() == changed { // the next turn takes it again
			return nil
		}
		return err
	}
	if ok, err := equal(f, t, stop); err != nil {
		return err
	} else if now, err := fstat(f); err != nil {
		return err
	} else if !ok && alike(a, now) {
		return errors.New("its copy isn't the same when it's read back. One of the drives may have a fault")
	}
	return errors.Join(attributes(from, to, a), times(to, a, 0))
}

// Settle looks through the old files after the copy took their place. What was written since
// the given time, and isn't in the copy, is brought there. What nobody changed in the copy
// since it was put into place gets the newer contents; if both were changed, both are kept.
// Then the old files are removed, but not the folder itself. It can be interrupted and
// called again at any time.
func Settle(ctx context.Context, old, now string, since, placed time.Time) (brought []string, err error) {
	stop := func() bool { return ctx.Err() != nil }
	buf := make([]byte, 1<<20)
	err = filepath.WalkDir(old, func(p string, _ fs.DirEntry, err error) error {
		if err = errors.Join(err, ctx.Err()); err != nil {
			return err
		}
		a, err := stat(p)
		if err != nil {
			return err
		}
		if typ(a) == syscall.S_IFDIR || !after(a.Ctim, since) {
			return nil
		}
		at := filepath.Join(now, rel(old, p))
		if b, err := stat(at); err == nil {
			if typ(a) == typ(b) && matches(p, at, a, b) {
				return nil
			}
			if typ(a) != typ(b) || after(b.Ctim, placed) { // nobody's work is lost
				ext := filepath.Ext(at)
				at = strings.TrimSuffix(at, ext) + " (other version)" + ext
				if b, err := stat(at); err == nil && matches(p, at, a, b) {
					return nil
				}
			}
		} else if !errors.Is(err, syscall.ENOENT) {
			return err
		}
		if err := lead(filepath.Dir(p), filepath.Dir(at)); err != nil {
			return err
		}
		part := filepath.Join(filepath.Dir(at), secret+"late")
		os.Remove(part)
		if err := single(p, part, a, buf, stop); err != nil {
			os.Remove(part)
			return err
		}
		if err := os.Rename(part, at); err != nil {
			return err
		}
		brought = append(brought, rel(now, at))
		return nil
	})
	if err != nil {
		return brought, err
	}
	if len(brought) > 0 {
		if err := flush(now); err != nil {
			return brought, err
		}
	}
	es, err := os.ReadDir(old)
	for _, e := range es {
		err = errors.Join(err, gone(ctx, filepath.Join(old, e.Name())))
	}
	return brought, err
}

// lead makes a folder like another one, and those around it.
func lead(like, dir string) error {
	if s, err := os.Stat(dir); err == nil && s.IsDir() {
		return nil
	}
	if err := lead(filepath.Dir(like), filepath.Dir(dir)); err != nil {
		return err
	}
	s, err := stat(like)
	if err != nil {
		return err
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		return err
	}
	return attributes(like, dir, s)
}

// gone removes a folder or file, and stops between two of them when it has to.
func gone(ctx context.Context, p string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s, err := os.Lstat(p)
	if err != nil {
		return err
	}
	if s.IsDir() {
		es, err := os.ReadDir(p)
		if err != nil {
			return err
		}
		for _, e := range es {
			if err := gone(ctx, filepath.Join(p, e.Name())); err != nil {
				return err
			}
		}
	}
	return os.Remove(p)
}
