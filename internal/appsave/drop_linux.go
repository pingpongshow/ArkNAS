package appsave

import (
	"os"

	"golang.org/x/sys/unix"
)

func drop(f *os.File) { unix.Fadvise(int(f.Fd()), 0, 0, unix.FADV_DONTNEED) }
