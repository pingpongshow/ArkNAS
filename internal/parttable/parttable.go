// Package parttable reads MBR and GPT partition tables, and writes simple ones
// for test disks.
package parttable

import (
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"io"
	"sort"
	"strings"
	"unicode/utf16"
)

type Part struct {
	Number int
	Start  int64 // bytes from the start of the disk
	Bytes  int64
	// Starts means that the computer's firmware looks here for a system to start.
	Starts bool
	Name   string // only GPT has names
}

type Table struct {
	Kind  string // "gpt", "mbr" or "" when there is no table
	Parts []Part
}

// Unraid reports whether Unraid itself starts from this drive, which is possible since its
// version 7.3: the first two partitions start the computer, the third holds the system,
// and a pool may use the fourth.
func (t Table) Unraid() bool {
	at := map[int]Part{}
	for _, p := range t.Parts {
		at[p.Number] = p
	}
	return t.Kind == "gpt" && (at[3].Name == "Unraid Boot Partition" || at[1].Starts && at[2].Starts && at[2].Bytes == 510<<20 && at[3].Bytes > 0)
}

var le = binary.LittleEndian

// Read parses the table on a disk. sector is the logical sector size.
func Read(r io.ReaderAt, diskBytes, sector int64) (Table, error) {
	if sector < 512 || sector > 65536 || sector&(sector-1) != 0 {
		return Table{}, fmt.Errorf("unexpected sector size %d", sector)
	}
	if diskBytes < 2*sector {
		return Table{}, nil
	}
	mbr := make([]byte, 512)
	if _, err := r.ReadAt(mbr, 0); err != nil {
		return Table{}, err
	}
	if mbr[510] != 0x55 || mbr[511] != 0xaa {
		return Table{}, nil
	}
	t := Table{Kind: "mbr"}
	for i := 0; i < 4; i++ {
		e := mbr[446+16*i:][:16]
		if e[4] == 0xee {
			return readGPT(r, diskBytes, sector)
		}
		n := int64(le.Uint32(e[12:]))
		if e[4] == 0 || n == 0 {
			continue
		}
		t.Parts = append(t.Parts, Part{i + 1, int64(le.Uint32(e[8:])) * sector, n * sector, e[4] == 0xef, ""})
	}
	return t, check(t, diskBytes)
}

func readGPT(r io.ReaderAt, diskBytes, sector int64) (Table, error) {
	t, err := gptAt(r, diskBytes, sector, 1)
	if err == nil {
		return t, nil
	}
	if b, err2 := gptAt(r, diskBytes, sector, diskBytes/sector-1); err2 == nil {
		return b, nil // main copy damaged, backup copy good
	}
	return Table{Kind: "gpt"}, err
}

// The types of partitions for starting a computer, with UEFI and with an older BIOS.
var (
	efi  = [16]byte{0x28, 0x73, 0x2a, 0xc1, 0x1f, 0xf8, 0xd2, 0x11, 0xba, 0x4b, 0x00, 0xa0, 0xc9, 0x3e, 0xc9, 0x3b}
	bios = [16]byte([]byte("Hah!IdontNeedEFI"))
)

func gptAt(r io.ReaderAt, diskBytes, sector, lba int64) (Table, error) {
	t := Table{Kind: "gpt"}
	h := make([]byte, 512)
	if _, err := r.ReadAt(h, lba*sector); err != nil {
		return t, err
	}
	if string(h[:8]) != "EFI PART" {
		return t, fmt.Errorf("GPT header is missing")
	}
	size := le.Uint32(h[12:])
	if size < 92 || size > 512 {
		return t, fmt.Errorf("GPT header is damaged")
	}
	want := le.Uint32(h[16:])
	c := append([]byte(nil), h[:size]...)
	copy(c[16:20], []byte{0, 0, 0, 0})
	if crc32.ChecksumIEEE(c) != want {
		return t, fmt.Errorf("GPT header checksum is wrong")
	}
	count, esz := int64(le.Uint32(h[80:])), int64(le.Uint32(h[84:]))
	if count > 1024 || esz < 128 || esz > 4096 {
		return t, fmt.Errorf("GPT entry list is damaged")
	}
	ents := make([]byte, count*esz)
	if _, err := r.ReadAt(ents, int64(le.Uint64(h[72:]))*sector); err != nil {
		return t, err
	}
	if crc32.ChecksumIEEE(ents) != le.Uint32(h[88:]) {
		return t, fmt.Errorf("GPT entry checksum is wrong")
	}
	for i := int64(0); i < count; i++ {
		e := ents[i*esz:]
		if [16]byte(e[:16]) == [16]byte{} {
			continue
		}
		a, b := int64(le.Uint64(e[32:])), int64(le.Uint64(e[40:]))
		if a < 0 || b < a || b >= diskBytes/sector {
			return t, fmt.Errorf("partition %d lies outside the disk", i+1)
		}
		name := make([]uint16, 36)
		for k := range name {
			name[k] = le.Uint16(e[56+2*k:])
		}
		t.Parts = append(t.Parts, Part{int(i + 1), a * sector, (b - a + 1) * sector, [16]byte(e[:16]) == efi || [16]byte(e[:16]) == bios, strings.TrimRight(string(utf16.Decode(name)), "\x00")})
	}
	return t, check(t, diskBytes)
}

func check(t Table, diskBytes int64) error {
	p := append([]Part(nil), t.Parts...)
	sort.Slice(p, func(i, j int) bool { return p[i].Start < p[j].Start })
	for i, x := range p {
		if x.Start+x.Bytes > diskBytes {
			return fmt.Errorf("partition %d runs past the end of the disk", x.Number)
		}
		if i > 0 && p[i-1].Start+p[i-1].Bytes > x.Start {
			return fmt.Errorf("partitions %d and %d overlap", p[i-1].Number, x.Number)
		}
	}
	return nil
}

// WriteMBR writes one partition starting at the given sector, to the disk's end.
func WriteMBR(w io.WriterAt, diskBytes, start int64) (Part, error) {
	b := make([]byte, 512)
	n := diskBytes/512 - start
	e := b[446:]
	e[4] = 0x83
	le.PutUint32(e[8:], uint32(start))
	le.PutUint32(e[12:], uint32(n))
	b[510], b[511] = 0x55, 0xaa
	_, err := w.WriteAt(b, 0)
	return Part{Number: 1, Start: start * 512, Bytes: n * 512}, err
}

// WriteGPT writes one partition starting at the given sector. Only the main
// copy and its backup header are written.
func WriteGPT(w io.WriterAt, diskBytes, start int64) (Part, error) {
	last := diskBytes/512 - 1
	end := last - 33
	pm := make([]byte, 512)
	pm[446+4] = 0xee
	le.PutUint32(pm[446+8:], 1)
	le.PutUint32(pm[446+12:], uint32(min(last, 0xffffffff)))
	pm[510], pm[511] = 0x55, 0xaa
	ents := make([]byte, 128*128)
	copy(ents, []byte{0xaf, 0x3d, 0xc6, 0x0f, 0x83, 0x84, 0x72, 0x47, 0x8e, 0x79, 0x3d, 0x69, 0xd8, 0x47, 0x7d, 0xe4})
	ents[16] = 1
	le.PutUint64(ents[32:], uint64(start))
	le.PutUint64(ents[40:], uint64(end))
	head := func(self, other, list int64) []byte {
		h := make([]byte, 512)
		copy(h, "EFI PART")
		le.PutUint32(h[8:], 0x10000)
		le.PutUint32(h[12:], 92)
		le.PutUint64(h[24:], uint64(self))
		le.PutUint64(h[32:], uint64(other))
		le.PutUint64(h[40:], 34)
		le.PutUint64(h[48:], uint64(end))
		le.PutUint64(h[72:], uint64(list))
		le.PutUint32(h[80:], 128)
		le.PutUint32(h[84:], 128)
		le.PutUint32(h[88:], crc32.ChecksumIEEE(ents))
		le.PutUint32(h[16:], crc32.ChecksumIEEE(h[:92]))
		return h
	}
	for _, x := range []struct {
		b  []byte
		at int64
	}{{pm, 0}, {head(1, last, 2), 1}, {ents, 2}, {ents, last - 32}, {head(last, 1, last-32), last}} {
		if _, err := w.WriteAt(x.b, x.at*512); err != nil {
			return Part{}, err
		}
	}
	return Part{Number: 1, Start: start * 512, Bytes: (end - start + 1) * 512}, nil
}
