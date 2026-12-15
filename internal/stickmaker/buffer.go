package stickmaker

import "unsafe"

// buffer is memory that begins at a whole page, as Windows wants it for drives.
func buffer(n int) []byte {
	b := make([]byte, n+4096)
	off := int(-uintptr(unsafe.Pointer(&b[0])) & 4095)
	return b[off : off+n : off+n]
}
