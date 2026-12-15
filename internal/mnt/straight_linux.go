package mnt

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// Other programs can write in shares, and could put a link to somewhere else in the place of
// a folder at any moment. So what runs as root opens these paths without following links, and
// then works with what it has opened.

var errLink = errors.New("a part of this path is a link. Use the folder that it leads to")

func open(dir int, path string, flags uint64) (*os.File, error) {
	for {
		fd, err := unix.Openat2(dir, path, &unix.OpenHow{Flags: flags | unix.O_CLOEXEC, Resolve: unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_MAGICLINKS})
		switch {
		case err == unix.EINTR || err == unix.EAGAIN:
		case err == unix.ELOOP:
			return nil, fmt.Errorf("%s: %w", path, errLink)
		case err != nil:
			return nil, &os.PathError{Op: "open", Path: path, Err: err}
		default:
			return os.NewFile(uintptr(fd), path), nil
		}
	}
}

// Straight holds on to a file or folder, if no part of its path is a link. It can't be read
// or written through this.
func Straight(path string) (*os.File, error) { return open(unix.AT_FDCWD, path, unix.O_PATH) }

// MakeFolder makes a folder below a pool or disk of at, and those above it, owned like the
// files of shares. One that is there stays as it is.
func MakeFolder(at, path string) (*os.File, error) {
	rest, ok := strings.CutPrefix(filepath.Clean(path), at+"/")
	if !ok {
		return nil, fmt.Errorf("%s isn't below %s", path, at)
	}
	names := strings.Split(rest, "/")
	f, err := Straight(filepath.Join(at, names[0]))
	if err != nil {
		return nil, err
	}
	for _, n := range names[1:] {
		next, err := open(int(f.Fd()), n, unix.O_RDONLY|unix.O_DIRECTORY)
		if errors.Is(err, os.ErrNotExist) {
			if err = unix.Mkdirat(int(f.Fd()), n, 0o777); err == nil {
				if next, err = open(int(f.Fd()), n, unix.O_RDONLY|unix.O_DIRECTORY); err == nil {
					err = errors.Join(next.Chmod(0o777), next.Chown(99, 100))
				}
			}
		}
		f.Close()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		f = next
	}
	return f, nil
}

// MakeFile makes a new file in a folder from MakeFolder.
func MakeFile(dir *os.File, name string, mode os.FileMode) (*os.File, error) {
	if name == "" || strings.Contains(name, "/") || name == ".." {
		return nil, os.ErrInvalid
	}
	fd, err := unix.Openat(int(dir.Fd()), name, unix.O_CREAT|unix.O_EXCL|unix.O_RDWR|unix.O_NOFOLLOW|unix.O_CLOEXEC, uint32(mode))
	if err != nil {
		return nil, &os.PathError{Op: "create", Path: name, Err: err}
	}
	f := os.NewFile(uintptr(fd), name)
	if err := errors.Join(f.Chmod(mode), f.Chown(99, 100)); err != nil {
		f.Close()
		unix.Unlinkat(int(dir.Fd()), name, 0)
		return nil, err
	}
	return f, nil
}
