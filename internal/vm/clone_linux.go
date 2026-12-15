package vm

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"

	"arrayinspect/internal/mnt"
)

// Disks works with the files of virtual disks.
type Disks struct{}

func beneath(p string, flags uint64) (*os.File, error) {
	rel, ok := strings.CutPrefix(p, "/mnt/")
	if !ok || !clean(p) {
		return nil, fmt.Errorf("%s isn't below /mnt", p)
	}
	root, err := os.Open("/mnt")
	if err != nil {
		return nil, err
	}
	defer root.Close()
	fd, err := unix.Openat2(int(root.Fd()), rel, &unix.OpenHow{Flags: flags | unix.O_CLOEXEC, Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS})
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: p, Err: err}
	}
	return os.NewFile(uintptr(fd), p), nil
}

func plainFile(p string) (*os.File, os.FileInfo, error) {
	f, err := beneath(p, unix.O_RDONLY|unix.O_NONBLOCK)
	if err != nil {
		return nil, nil, err
	}
	s, err := f.Stat()
	if err == nil && !s.Mode().IsRegular() {
		err = fmt.Errorf("%s isn't a file", p)
	}
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, s, nil
}

func (Disks) Real(file string) (string, int64, error) {
	f, s, err := plainFile(file)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	if !within(file, "/mnt/user") {
		return file, s.Size(), nil
	}
	b := make([]byte, 4096)
	n, err := unix.Fgetxattr(int(f.Fd()), "user.mergerfs.fullpath", b)
	if err != nil {
		return "", 0, fmt.Errorf("it isn't known on which disk %s is: %w", file, err)
	}
	g, t, err := plainFile(string(b[:n]))
	if err != nil {
		return "", 0, err
	}
	g.Close()
	return string(b[:n]), t.Size(), nil
}

// folder opens one, and makes what is missing. What belongs to us can only be used by root.
func folder(dir string) (*os.File, error) {
	if f, err := beneath(dir, unix.O_RDONLY|unix.O_DIRECTORY); err == nil || !errors.Is(err, unix.ENOENT) {
		return f, err
	}
	up, err := folder(filepath.Dir(dir))
	if err != nil {
		return nil, err
	}
	defer up.Close()
	mode := uint32(0o777)
	if strings.Contains(dir+"/", "/.arknas-vms/") {
		mode = 0o711
	}
	if err := unix.Mkdirat(int(up.Fd()), filepath.Base(dir), mode); err != nil && !errors.Is(err, unix.EEXIST) {
		return nil, err
	}
	f, err := beneath(dir, unix.O_RDONLY|unix.O_DIRECTORY)
	if err == nil && mode == 0o777 {
		f.Chown(99, 100)
		f.Chmod(0o777)
	}
	return f, err
}

func (Disks) Clone(ctx context.Context, from, to string, whole bool) (copied bool, err error) {
	src, s, err := plainFile(from)
	if err != nil {
		return false, err
	}
	defer src.Close()
	dir, err := folder(filepath.Dir(to))
	if err != nil {
		return false, err
	}
	defer dir.Close()
	if i := strings.Index(to, "/.arknas-vms/"); i > 0 {
		var u unix.Stat_t
		if d, err := beneath(to[:i+len("/.arknas-vms")], unix.O_RDONLY|unix.O_DIRECTORY); err != nil {
			return false, err
		} else if err = unix.Fstat(int(d.Fd()), &u); d.Close() != nil || err != nil || u.Uid != 0 || u.Mode&0o022 != 0 {
			return false, fmt.Errorf("%s belongs to somebody else, so it can't be used", to[:i+len("/.arknas-vms")])
		}
	}
	part := ".arknas-part-" + filepath.Base(to)
	unix.Unlinkat(int(dir.Fd()), part, 0) // from a former time
	out, err := mnt.MakeFile(dir, part, 0o600)
	if err != nil {
		return false, err
	}
	defer out.Close()
	defer func() {
		if err != nil {
			unix.Unlinkat(int(dir.Fd()), part, 0)
		}
	}()
	err = unix.IoctlFileClone(int(out.Fd()), int(src.Fd()))
	if err != nil {
		var a, b unix.Statfs_t
		zfs := unix.Fstatfs(int(src.Fd()), &a) == nil && unix.Fstatfs(int(out.Fd()), &b) == nil && a.Type == 0x2fc12fc1 && b.Type == a.Type && topOf(from) == topOf(to)
		switch {
		case zfs: // each dataset is a filesystem of its own, but they share data within the pool
			err = blocks(ctx, out, src, s.Size())
		case !whole:
			return false, ErrWhole
		default:
			copied = true
			var u unix.Stat_t
			unix.Fstat(int(src.Fd()), &u)
			if free := int64(b.Bavail) * b.Bsize; free < u.Blocks*512+1<<30 {
				return false, fmt.Errorf("there isn't enough room for a complete copy of %s on %s", filepath.Base(from), topOf(to))
			}
			c := exec.CommandContext(ctx, "cp", "--sparse=always", "--reflink=never", "/proc/self/fd/3", "/proc/self/fd/4")
			c.ExtraFiles = []*os.File{src, out}
			if o, e := c.CombinedOutput(); e != nil {
				err = fmt.Errorf("%s can't be copied: %s", filepath.Base(from), strings.TrimSpace(string(o)+" "+e.Error()))
			} else {
				err = nil
			}
		}
	}
	if err != nil {
		return copied, err
	}
	var u unix.Stat_t
	if err = errors.Join(unix.Fstat(int(src.Fd()), &u), out.Chown(int(u.Uid), int(u.Gid)), out.Chmod(s.Mode().Perm()), out.Sync()); err != nil {
		return copied, err
	}
	return copied, unix.Renameat(int(dir.Fd()), part, int(dir.Fd()), filepath.Base(to))
}

func blocks(ctx context.Context, out, src *os.File, size int64) error {
	for at := int64(0); at < size; {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		a, b := at, at
		n, err := unix.CopyFileRange(int(src.Fd()), &a, int(out.Fd()), &b, int(min(size-at, 1<<30)), 0)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrUnexpectedEOF
		}
		at += int64(n)
	}
	return nil
}

// Alone asks the filesystem which parts of a file are shared. ZFS doesn't say it.
func (Disks) Alone(file string) int64 {
	f, _, err := plainFile(file)
	if err != nil {
		return -1
	}
	defer f.Close()
	const most = 500
	type extent struct {
		Logical, Physical, Length uint64
		_                         [2]uint64
		Flags                     uint32
		_                         [3]uint32
	}
	var q struct {
		Start, Length                  uint64
		Flags, Mapped, Count, Reserved uint32
		Extents                        [most]extent
	}
	total := int64(0)
	for range 100000 {
		q.Length, q.Flags, q.Count = ^uint64(0)-q.Start, 0, most
		if _, _, e := unix.Syscall(unix.SYS_IOCTL, f.Fd(), 0xC020660B, uintptr(unsafe.Pointer(&q))); e != 0 {
			return -1
		}
		if q.Mapped == 0 {
			return total
		}
		for _, x := range q.Extents[:q.Mapped] {
			if x.Flags&0x2000 == 0 { // not shared
				total += int64(x.Length)
			}
			q.Start = x.Logical + x.Length
			if x.Flags&1 != 0 { // the last one
				return total
			}
		}
	}
	return -1
}

func (Disks) Drop(dir string) error {
	up, err := beneath(filepath.Dir(dir), unix.O_RDONLY|unix.O_DIRECTORY)
	if errors.Is(err, unix.ENOENT) {
		return nil
	} else if err != nil {
		return err
	}
	defer up.Close()
	err = os.RemoveAll(fmt.Sprintf("/proc/self/fd/%d/%s", up.Fd(), filepath.Base(dir)))
	os.Remove(filepath.Dir(dir)) // if it was the last one
	return err
}

func (Disks) Move(file, name string) error {
	dir, err := beneath(filepath.Dir(file), unix.O_RDONLY|unix.O_DIRECTORY)
	if err != nil {
		return err
	}
	defer dir.Close()
	if name == "" {
		return unix.Unlinkat(int(dir.Fd()), filepath.Base(file), 0)
	}
	return errors.Join(unix.Renameat(int(dir.Fd()), filepath.Base(file), int(dir.Fd()), name), dir.Sync())
}
