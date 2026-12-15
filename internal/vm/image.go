package vm

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"regexp"
	"strconv"
)

var errNeeds = errors.New("this disk needs another file, because it's only a part or what has changed since a snapshot. Bring it into one file with the program that made it")

// packed looks at the beginning of a disk file. Some kinds can name other files, and those
// would then be read too, whatever they are, so they are refused.
func packed(b []byte) (string, error) {
	has := func(s string) bool { return bytes.HasPrefix(b, []byte(s)) }
	switch {
	case has("\xfd7zXZ\x00"):
		return "xz", nil
	case has("\x1f\x8b"):
		return "gz", nil
	case has("PK\x03\x04"):
		return "", errors.New("this is a packed folder (.zip). Unpack it first, and choose the disk that is in it")
	case has("QFI\xfb") && len(b) >= 80:
		version, backing := binary.BigEndian.Uint32(b[4:]), binary.BigEndian.Uint64(b[8:])
		if backing != 0 || version >= 3 && binary.BigEndian.Uint64(b[72:])&4 != 0 {
			return "", errNeeds
		}
	case has("KDMV") && len(b) >= 20 && binary.LittleEndian.Uint64(b[12:]) == 0:
		return "", errNeeds
	case has("COWD"), bytes.HasPrefix(bytes.TrimSpace(b), []byte("# Disk DescriptorFile")), has("QED\x00"), bytes.HasPrefix(b, []byte("WithoutFreeSpace")):
		return "", errNeeds
	}
	return "", nil
}

// percent reads how far qemu-img is.
type percent struct {
	step  func(done, total int64)
	total int64
	last  string
}

var portion = regexp.MustCompile(`\((\d+\.\d+)/100%\)`)

func (p *percent) Write(b []byte) (int, error) {
	if x := portion.FindAllSubmatch(b, -1); x != nil {
		if s := string(x[len(x)-1][1]); s != p.last {
			p.last = s
			f, _ := strconv.ParseFloat(s, 64)
			p.step(int64(f/100*float64(p.total)), p.total)
		}
	}
	return len(b), nil
}

// through counts what is read.
type through struct {
	r    io.Reader
	n    int64
	step func(int64)
}

func (t *through) Read(b []byte) (int, error) {
	n, err := t.r.Read(b)
	t.n += int64(n)
	t.step(t.n)
	return n, err
}
