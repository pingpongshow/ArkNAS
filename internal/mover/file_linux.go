package mover

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"
)

const (
	setLease, getLease = 1024, 1025
	seekData, seekHole = 3, 4
	tmpFile            = 0x400000 | syscall.O_DIRECTORY
	noAtime            = 0x40000
)

func fcntl(f *os.File, cmd, arg int) (int, error) {
	r, _, e := syscall.Syscall(syscall.SYS_FCNTL, f.Fd(), uintptr(cmd), uintptr(arg))
	if e != 0 {
		return 0, e
	}
	return int(r), nil
}

// hold takes a lease on a file. It fails if anyone else has it open.
func hold(f *os.File) error {
	_, err := fcntl(f, setLease, syscall.F_WRLCK)
	return err
}

// What someone wants with a file that we hold.
const (
	nothing = iota
	reading
	writing // or we don't hold it any more, so nobody knows
)

func wanted(f *os.File) int {
	switch t, err := fcntl(f, getLease, 0); {
	case err == nil && t == syscall.F_WRLCK:
		return nothing
	case err == nil && t == syscall.F_RDLCK:
		return reading
	}
	return writing
}

// drop lets go of a file, and whoever waits for it goes on.
func drop(f *os.File) {
	if f != nil {
		fcntl(f, setLease, syscall.F_UNLCK)
		f.Close()
	}
}

func via(f *os.File) string { return fmt.Sprintf("/proc/self/fd/%d", f.Fd()) }

var here = -100 // AT_FDCWD

// link gives a file another name. It never replaces anything.
func link(from, to string, follow int) error {
	a, err := syscall.BytePtrFromString(from)
	if err != nil {
		return err
	}
	b, err := syscall.BytePtrFromString(to)
	if err != nil {
		return err
	}
	_, _, e := syscall.Syscall6(syscall.SYS_LINKAT, uintptr(here), uintptr(unsafe.Pointer(a)), uintptr(here), uintptr(unsafe.Pointer(b)), uintptr(follow), 0)
	if e != 0 {
		return &os.LinkError{Op: "link", Old: from, New: to, Err: e}
	}
	return nil
}

// flush writes everything of one filesystem to its drives. In a pool with ZFS, each share is
// one of its own, and flushing the pool's folder does nothing for them: see flushAll.
func flush(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	var s syscall.Statfs_t
	if err := syscall.Fstatfs(int(f.Fd()), &s); err == nil && s.Type == fuse { // it doesn't hand this on to the disks below
		syscall.Sync()
		return nil
	}
	nr := map[string]uintptr{"amd64": 306, "arm64": 267}[runtime.GOARCH]
	if _, _, e := syscall.Syscall(nr, f.Fd(), 0, 0); e != 0 {
		return &os.PathError{Op: "flush", Path: dir, Err: e}
	}
	return nil
}

const fuse = 0x65735546

// flushAll does so for every filesystem of a place in which these names are.
func flushAll(p Place, names []string) error {
	looked, done := map[string]bool{}, map[uint64]bool{}
	for _, n := range append([]string{"x"}, names...) { // the place itself too
		d := filepath.Dir(n)
		for !looked[d] {
			looked[d] = true
			s, err := stat(p.at(d))
			if errors.Is(err, fs.ErrNotExist) && d != "." { // nothing is there, so what is above it says so
				d = filepath.Dir(d)
				continue
			} else if err != nil {
				return err
			}
			if !done[s.Dev] {
				if err := flush(p.at(d)); err != nil {
					return err
				}
				done[s.Dev] = true
			}
		}
	}
	return nil
}

func stat(path string) (*syscall.Stat_t, error) {
	var s syscall.Stat_t
	if err := syscall.Lstat(path, &s); err != nil {
		return nil, &os.PathError{Op: "stat", Path: path, Err: err}
	}
	return &s, nil
}

func fstat(f *os.File) (*syscall.Stat_t, error) {
	var s syscall.Stat_t
	return &s, syscall.Fstat(int(f.Fd()), &s)
}

func same(a, b *syscall.Stat_t) bool { return a.Dev == b.Dev && a.Ino == b.Ino }

// alike reports whether neither the contents nor anything else of a file was changed.
func alike(a, b *syscall.Stat_t) bool {
	return same(a, b) && a.Size == b.Size && a.Mtim == b.Mtim && a.Ctim == b.Ctim && a.Nlink == b.Nlink
}

// attributes copies everything about a file or folder except its contents and times:
// owner, permissions, access lists and other attributes.
func attributes(from, to string, s *syscall.Stat_t) error {
	if err := syscall.Chown(to, int(s.Uid), int(s.Gid)); err != nil {
		return fmt.Errorf("its owner can't be kept: %w", err)
	}
	if err := syscall.Chmod(to, s.Mode&0o7777); err != nil { // after the owner, which resets some of it
		return fmt.Errorf("its permissions can't be kept: %w", err)
	}
	names := make([]byte, 64<<10)
	n, err := syscall.Listxattr(from, names)
	if errors.Is(err, syscall.ENOTSUP) {
		return nil
	} else if err != nil {
		return err
	}
	had := map[string]bool{}
	value := make([]byte, 64<<10)
	for _, k := range strings.Split(strings.TrimRight(string(names[:n]), "\x00"), "\x00") {
		// These belong to the filesystem (XFS shows its access lists a second time), or to a security system that sets them itself.
		if k == "" || strings.HasPrefix(k, "btrfs.") || k == "security.selinux" || strings.HasPrefix(k, "trusted.SGI_ACL_") || strings.HasPrefix(k, "system.") && !strings.HasPrefix(k, "system.posix_acl_") {
			continue
		}
		v, err := syscall.Getxattr(from, k, value)
		if errors.Is(err, syscall.ENODATA) {
			continue
		} else if err != nil {
			return err
		}
		if err := syscall.Setxattr(to, k, value[:v], 0); err != nil {
			return fmt.Errorf("its attribute %s can't be kept: %w", k, err)
		}
		had[k] = true
	}
	// A new file may inherit an access list from its folder.
	for _, k := range []string{"system.posix_acl_access", "system.posix_acl_default"} {
		if !had[k] {
			syscall.Removexattr(to, k)
		}
	}
	return nil
}

func times(path string, s *syscall.Stat_t, flags int) error {
	t := [2]syscall.Timespec{s.Atim, s.Mtim}
	p, err := syscall.BytePtrFromString(path)
	if err != nil {
		return err
	}
	if _, _, e := syscall.Syscall6(syscall.SYS_UTIMENSAT, uintptr(here), uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&t)), uintptr(flags), 0, 0); e != 0 {
		return &os.PathError{Op: "set the times of", Path: path, Err: e}
	}
	return nil
}

// contents copies a file, and leaves out what is empty, as in the disks of virtual
// machines. It ends early when stop says so.
func contents(to, from *os.File, size int64, buf []byte, stop func() bool) error {
	for at := int64(0); at < size; {
		data, err := from.Seek(at, seekData)
		if errors.Is(err, syscall.ENXIO) {
			break // nothing but emptiness
		} else if err != nil {
			data = at
		}
		end, err := from.Seek(data, seekHole)
		if err != nil {
			end = size
		}
		for at = data; at < end; {
			if stop() {
				return errLeave
			}
			n, err := from.ReadAt(buf[:min(int64(len(buf)), end-at)], at)
			if n == 0 && err == io.EOF {
				return errors.New(changed)
			} else if n == 0 {
				return err
			}
			if _, err := to.WriteAt(buf[:n], at); err != nil {
				return err
			}
			at += int64(n)
		}
	}
	return to.Truncate(size)
}

// needs is how much room a copy takes: the size without the holes.
func needs(f *os.File, size int64) (sum int64) {
	for at := int64(0); at < size; {
		data, err := f.Seek(at, seekData)
		if errors.Is(err, syscall.ENXIO) {
			break
		} else if err != nil {
			return size
		}
		end, err := f.Seek(data, seekHole)
		if err != nil || end <= at {
			return size
		}
		sum += end - data
		at = end
	}
	return sum
}

// equal reads both files from the drives and compares them.
func equal(a, b *os.File, stop func() bool) (bool, error) {
	x, y := make([]byte, 1<<20), make([]byte, 1<<20)
	for _, f := range []*os.File{a, b} {
		syscall.Syscall6(syscall.SYS_FADVISE64, f.Fd(), 0, 0, 4, 0, 0) // not from memory
	}
	for at := int64(0); ; {
		if stop() {
			return false, errLeave
		}
		n, e1 := a.ReadAt(x, at)
		m, e2 := b.ReadAt(y, at)
		if e1 != nil && e1 != io.EOF {
			return false, e1
		} else if e2 != nil && e2 != io.EOF {
			return false, e2
		}
		if n != m || !bytes.Equal(x[:n], y[:m]) {
			return false, nil
		}
		if at += int64(n); e1 == io.EOF {
			return true, nil
		}
	}
}

// folders makes a file's folders at the target, like those at the source.
func (c *carrier) folders(from, to Place, rel string) error {
	if rel == "." || rel == "" {
		return nil
	}
	at := to.at(rel)
	if s, err := stat(at); err == nil {
		if s.Mode&syscall.S_IFMT != syscall.S_IFDIR {
			return fmt.Errorf("%s is in the way", filepath.Join(to.Dir, rel))
		}
		return nil
	}
	if err := c.folders(from, to, filepath.Dir(rel)); err != nil {
		return err
	}
	s, err := stat(from.at(rel))
	if err != nil {
		return err
	}
	if s.Mode&syscall.S_IFMT != syscall.S_IFDIR {
		return fmt.Errorf("%s isn't a folder", filepath.Join(from.Dir, rel))
	}
	if err := os.Mkdir(at, 0o700); os.IsExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	was := c.first[rel]
	if was == nil {
		was = s
	}
	c.made = append(c.made, folder{at, was})
	return attributes(from.at(rel), at, s)
}
