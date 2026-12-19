package guard

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"
)

const (
	blkROSet = 0x125d
	blkROGet = 0x125e
)

// devices lists a drive and its partitions.
func devices(name string) []string {
	out := []string{name}
	m, _ := filepath.Glob("/sys/block/" + name + "/" + name + "*/partition")
	for _, f := range m {
		out = append(out, filepath.Base(filepath.Dir(f)))
	}
	return out
}

func setRO(dev string) error {
	f, err := os.OpenFile("/dev/"+dev, os.O_RDONLY, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	on := int32(1)
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), blkROSet, uintptr(unsafe.Pointer(&on))); e != 0 {
		return e
	}
	var got int32
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), blkROGet, uintptr(unsafe.Pointer(&got))); e != 0 {
		return e
	}
	if got == 0 {
		return errors.New("the kernel didn't keep the read-only setting")
	}
	return nil
}

// Busy reports whether something on this system is already using the device. An
// exclusive open fails for mounted filesystems, pools and arrays alike.
func Busy(dev string) bool {
	f, err := os.OpenFile("/dev/"+dev, os.O_RDONLY|syscall.O_EXCL, 0)
	if err != nil {
		return errors.Is(err, syscall.EBUSY)
	}
	f.Close()
	return false
}

// Lock makes every named drive read-only. If any is in use it changes nothing:
// locking a running server's disks would break that server.
func Lock(names []string) ([]Result, error) {
	for _, n := range names {
		for _, d := range devices(n) {
			if Busy(d) {
				return nil, fmt.Errorf("%s is in use on this system, so nothing was locked", d)
			}
		}
	}
	var out []Result
	var bad error
	for _, n := range names {
		for _, d := range devices(n) {
			err := setRO(d)
			out = append(out, Result{d, err == nil, err})
			if err != nil {
				bad = fmt.Errorf("%s could not be made read-only: %w", d, err)
			}
		}
	}
	return out, bad
}

// LockNew makes one newly found drive read-only, before anything else sees it.
func LockNew(name string) error {
	for _, d := range devices(name) {
		if err := setRO(d); err != nil {
			return fmt.Errorf("%s could not be made read-only: %w", d, err)
		}
	}
	return nil
}

// Unlock lets a drive be written again. Only the storage daemon should call it,
// after checking what the drive is.
func Unlock(name string) error { return writable(devices(name)) }

// UnlockPart lets only one partition of a drive be written, and leaves the others locked.
func UnlockPart(drive, part string) error { return writable([]string{drive, part}) }

// UnlockParts lets some partitions of a drive be written, and leaves the others locked.
func UnlockParts(drive string, parts ...string) error {
	return writable(append([]string{drive}, parts...))
}

func writable(devs []string) error {
	if err := May(devs[0]); err != nil {
		return err
	}
	for _, d := range devs {
		f, err := os.OpenFile("/dev/"+d, os.O_RDONLY, 0)
		if err != nil {
			return err
		}
		off := int32(0)
		_, _, e := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), blkROSet, uintptr(unsafe.Pointer(&off)))
		f.Close()
		if e != 0 {
			return e
		}
	}
	return nil
}
