package files

import (
	"os"

	"golang.org/x/sys/unix"
)

// at opens a path below a folder, if no part of it is a link. People can put links into
// shares, and this service may open everything.
func at(dir int, path string, flags int) (*os.File, error) {
	for {
		fd, err := unix.Openat2(dir, path, &unix.OpenHow{Flags: uint64(flags) | unix.O_CLOEXEC, Resolve: unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_MAGICLINKS | unix.RESOLVE_BENEATH})
		switch {
		case err == unix.EINTR || err == unix.EAGAIN:
		case err != nil:
			return nil, &os.PathError{Op: "open", Path: path, Err: err}
		default:
			return os.NewFile(uintptr(fd), path), nil
		}
	}
}

// clone shares the data of two files, which takes no room and no time.
func clone(to, from *os.File) bool { return unix.IoctlFileClone(int(to.Fd()), int(from.Fd())) == nil }

const seekData, seekHole = unix.SEEK_DATA, unix.SEEK_HOLE
