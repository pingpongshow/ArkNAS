package bays

import (
	"context"
	"math/rand/v2"
	"os"
	"syscall"
	"unsafe"
)

// Read reads 64 KB from anywhere on a drive. It changes nothing.
func Read(_ context.Context, device string) error {
	f, err := os.OpenFile("/dev/"+device, os.O_RDONLY|syscall.O_DIRECT|syscall.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	end, err := f.Seek(0, 2)
	if err != nil {
		return err
	}
	const part, whole = 64 << 10, 4096
	b := make([]byte, part+whole) // the kernel wants it at a whole page
	i := int(whole-uintptr(unsafe.Pointer(&b[0]))%whole) % whole
	_, err = f.ReadAt(b[i:i+part], rand.Int64N(max(end/part, 1))*part)
	return err
}
