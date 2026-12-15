package fsprobe

import (
	"bytes"
	"testing"
)

func FuzzProbe(f *testing.F) {
	z := make([]byte, 1<<21)
	copy(z[nvOffset:], []byte{1, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 0, 0, 0, 32, 0, 0, 0, 32, 0, 0, 0, 4, 'n', 'a', 'm', 'e', 0, 0, 0, 9})
	f.Add(z[nvOffset:nvOffset+256], uint32(nvOffset))
	f.Add([]byte("XFSB"), uint32(0))
	f.Add([]byte("_BHRfS_M"), uint32(0x10040))
	f.Add([]byte("LUKS\xba\xbe\x00\x02"), uint32(0))
	f.Fuzz(func(t *testing.T, b []byte, at uint32) {
		img := make([]byte, 1<<21)
		copy(img[int(at)%len(img):], b)
		Probe(bytes.NewReader(img), int64(len(img)))
	})
}

func TestEmptyAndJunk(t *testing.T) {
	b := make([]byte, 1<<21)
	if i, _ := Probe(bytes.NewReader(b), int64(len(b))); i.State != Empty {
		t.Fatal(i)
	}
	b[5] = 1
	if i, _ := Probe(bytes.NewReader(b), int64(len(b))); i.State != Damaged {
		t.Fatal(i)
	}
	copy(b[0x10034:], "ReIsEr3Fs")
	if i, _ := Probe(bytes.NewReader(b), int64(len(b))); i.State != Unsupported {
		t.Fatal(i)
	}
}
