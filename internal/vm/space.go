package vm

import (
	"encoding/binary"
	"io"
	"os"
	"syscall"
)

func space(d Disk) Space {
	s := Space{File: d.File}
	st, err := os.Stat(d.File)
	if err != nil {
		return s
	}
	s.Bytes = st.Size()
	if x, ok := st.Sys().(*syscall.Stat_t); ok {
		s.Used = x.Blocks * 512
	}
	if d.Format == "qcow2" { // the size that the machine sees is in the file
		if f, err := os.Open(d.File); err == nil {
			defer f.Close()
			var h [32]byte
			if _, err := io.ReadFull(f, h[:]); err == nil && string(h[:3]) == "QFI" {
				s.Bytes = int64(binary.BigEndian.Uint64(h[24:]))
			}
		}
	}
	return s
}
