package disk

import (
	"os"
	"syscall"
)

// Fresh drops what the kernel remembers of a device from earlier reads. Filesystems that are
// open write past that memory, so it could be out of date.
func Fresh(f *os.File) {
	syscall.Syscall6(syscall.SYS_FADVISE64, f.Fd(), 0, 0, 4, 0, 0) // POSIX_FADV_DONTNEED for everything
}
