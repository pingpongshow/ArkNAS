package files

import (
	"os"

	"golang.org/x/sys/unix"
)

// This is only for tests on the computers of developers.

func at(dir int, path string, flags int) (*os.File, error) {
	fd, err := unix.Openat(dir, path, flags|unix.O_NOFOLLOW_ANY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(fd), path), nil
}

func clone(to, from *os.File) bool { return false }

const seekData, seekHole = 4, 3
