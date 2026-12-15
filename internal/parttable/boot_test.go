package parttable

import (
	"hash/crc32"
	"testing"
	"unicode/utf16"
)

type mem []byte

func (m mem) ReadAt(b []byte, at int64) (int, error) { return copy(b, m[at:]), nil }

func TestUnraidBoot(t *testing.T) {
	const size = 600 << 20
	type entry struct {
		kind  [16]byte
		a, b  uint64 // sectors
		label string
	}
	linux := [16]byte{0xaf, 0x3d, 0xc6, 0x0f, 0x83, 0x84, 0x72, 0x47, 0x8e, 0x79, 0x3d, 0x69, 0xd8, 0x47, 0x7d, 0xe4}
	table := func(es []entry) Table {
		m := make(mem, size)
		m[510], m[511], m[446+4] = 0x55, 0xaa, 0xee
		le.PutUint32(m[446+12:], 1)
		list := m[1024 : 1024+128*128]
		for i, e := range es {
			x := list[128*i:]
			copy(x, e.kind[:])
			x[16] = byte(i + 1)
			le.PutUint64(x[32:], e.a)
			le.PutUint64(x[40:], e.b)
			for k, u := range utf16.Encode([]rune(e.label)) {
				le.PutUint16(x[56+2*k:], u)
			}
		}
		h := m[512:604]
		copy(h, "EFI PART")
		le.PutUint32(h[12:], 92)
		le.PutUint64(h[72:], 2)
		le.PutUint32(h[80:], 128)
		le.PutUint32(h[84:], 128)
		le.PutUint32(h[88:], crc32.ChecksumIEEE(list))
		le.PutUint32(h[16:], crc32.ChecksumIEEE(h))
		got, err := Read(m, size, 512)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	mb := uint64(2048)
	layout := []entry{{bios, mb, 2*mb - 1, "BIOS Boot Partition"}, {efi, 2 * mb, 512*mb - 1, "EFI System Partition"},
		{linux, 512 * mb, 520*mb - 1, "Unraid Boot Partition"}, {linux, 520 * mb, 590 * mb, ""}}
	for name, c := range map[string]struct {
		change func([]entry) []entry
		want   bool
	}{
		"as made":          {func(e []entry) []entry { return e }, true},
		"without names":    {func(e []entry) []entry { e[2].label = ""; return e }, true},
		"another Linux":    {func(e []entry) []entry { e[2].label, e[1].b = "", 400*mb; return e }, false},
		"one for data":     {func(e []entry) []entry { return e[3:] }, false},
		"Windows, no EF02": {func(e []entry) []entry { e[0].kind, e[2].label = linux, ""; return e }, false},
	} {
		x := table(c.change(append([]entry(nil), layout...)))
		if x.Unraid() != c.want {
			t.Errorf("%s: %+v", name, x)
		}
	}
	if x := table(layout); !x.Parts[0].Starts || !x.Parts[1].Starts || x.Parts[2].Starts || x.Parts[1].Name != "EFI System Partition" {
		t.Errorf("%+v", x)
	}
}
