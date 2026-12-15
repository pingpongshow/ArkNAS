package parttable

import (
	"bytes"
	"io"
	"testing"
)

// thin is a huge disk of which only the written parts take memory.
type thin map[int64][]byte

func (d thin) WriteAt(p []byte, off int64) (int, error) {
	for i := 0; i < len(p); i += 512 {
		d[off+int64(i)] = bytes.Clone(p[i : i+512])
	}
	return len(p), nil
}

func (d thin) ReadAt(p []byte, off int64) (int, error) {
	for i := range p {
		at := off + int64(i)
		p[i] = 0
		if b := d[at/512*512]; b != nil {
			p[i] = b[at%512]
		}
	}
	return len(p), nil
}

func TestNewDisks(t *testing.T) {
	for _, c := range []struct {
		bytes, sector int64
		kinds         string
	}{
		{400 << 20, 512, "mbr gpt "},
		{2000398934016, 512, "mbr gpt "},
		{8001563222016, 512, "gpt "},
		{2 << 40, 512, "gpt "},
		{18000207937536, 4096, "gpt "},
	} {
		kinds := ""
		var before uint64
		for _, l := range Layouts(c.bytes, c.sector) {
			kinds += l.Kind + " "
			if before != 0 && l.KB() >= before {
				t.Error("GPT should leave less room than MBR")
			}
			before = l.KB()
			d := thin{}
			if err := Write(d, c.bytes, c.sector, Layouts(c.bytes, c.sector)[len(Layouts(c.bytes, c.sector))-1]); err != nil { // an older table
				t.Fatal(err)
			}
			if err := Write(d, c.bytes, c.sector, l); err != nil {
				t.Fatal(err)
			}
			for _, spoil := range []bool{false, true} {
				if spoil && l.Kind == "gpt" { // the copy at the end must work too
					d.WriteAt(make([]byte, 512), c.sector)
				}
				got, err := Read(d, c.bytes, c.sector)
				if err != nil || got.Kind != l.Kind || len(got.Parts) != 1 || got.Parts[0] != (Part{Number: 1, Start: 64 * 512, Bytes: l.Bytes}) {
					t.Errorf("%d %s: %v %v", c.bytes, l.Kind, got, err)
				}
			}
			if l.Kind == "mbr" {
				if b := make([]byte, c.sector); true {
					if io.NewSectionReader(d, c.bytes-c.sector, c.sector).Read(b); bytes.Contains(b, []byte("EFI")) {
						t.Error("the old table's copy is still there")
					}
				}
			}
			l.Bytes -= c.sector
			if Write(d, c.bytes, c.sector, l) == nil {
				t.Error("wrote a partition that Unraid wouldn't accept")
			}
		}
		if kinds != c.kinds {
			t.Errorf("%d bytes: %s", c.bytes, kinds)
		}
	}
}
