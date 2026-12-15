package stick

import (
	"errors"
	"os"
	"strings"
	"syscall"
)

// ID is the number of the stick from which the system was started.
func ID() (id string) {
	b, _ := os.ReadFile("/proc/cmdline")
	for _, f := range strings.Fields(string(b)) {
		if x, ok := strings.CutPrefix(f, "arknas.id="); ok {
			id = x
		}
	}
	return id
}

// ErrNoRoom is about sticks from before there were such packages.
var ErrNoRoom = errors.New("this boot stick has no room for packages, because it was made by an earlier version. Make a new one from the present version, and bring the settings over")

// WithPackage opens the reserved place on the stick that the system runs from. Lock is the
// file by which a copy onto another drive waits until nobody writes.
func WithPackage(lock string, write bool, do func(Place) error) error {
	l, err := os.OpenFile(lock, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer l.Close()
	if err := syscall.Flock(int(l.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	disk, err := Find(ID())
	if err != nil {
		return err
	}
	r, err := OpenRegion(disk, PackagePath, write)
	if err != nil {
		if strings.Contains(err.Error(), "not found") {
			return ErrNoRoom
		}
		return err
	}
	defer r.Close()
	return do(r)
}
