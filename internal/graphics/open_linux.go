package graphics

import (
	"encoding/binary"
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/unix"
)

type counter struct{ *os.File }

func (c counter) Read() (uint64, error) {
	var b [8]byte
	if n, err := c.File.Read(b[:]); err != nil || n != 8 {
		return 0, fmt.Errorf("the kernel doesn't tell the number: %w", err)
	}
	return binary.NativeEndian.Uint64(b[:]), nil
}

// Open asks the kernel to count something for the whole computer.
func Open(kind, cpu int, config uint64) (Counter, error) {
	a := unix.PerfEventAttr{Type: uint32(kind), Config: config}
	a.Size = uint32(unsafe.Sizeof(a))
	fd, err := unix.PerfEventOpen(&a, -1, cpu, -1, unix.PERF_FLAG_FD_CLOEXEC)
	if err != nil {
		return nil, err
	}
	return counter{os.NewFile(uintptr(fd), "count")}, nil
}
