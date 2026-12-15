package parttable

import (
	"crypto/rand"
	"fmt"
	"hash/crc32"
	"io"
)

// Layout is one partition that fills a whole disk.
type Layout struct {
	Kind  string // "mbr" or "gpt"; "" means the partition is already there
	Start int64  // bytes
	Bytes int64
}

// KB is the size the array driver is told. It works in units of 4 KB, so a
// partition's odd end isn't used.
func (l Layout) KB() uint64 { return uint64(l.Bytes / 4096 * 4) }

// firstByte is where Unraid starts the partition of an array disk: sector 64.
const firstByte = 64 * 512

const gptEntries = 128 * 128 // bytes

// Layouts lists the ways to partition a whole disk so that Unraid accepts it, the
// usual one first: MBR up to 2 TB and GPT above. Unraid wants the partition to
// reach the end of the disk, so a smaller one isn't offered. GPT leaves slightly
// less room, which matters if the parity disk of the same size has GPT.
func Layouts(diskBytes, sector int64) (out []Layout) { return layouts(diskBytes, sector, firstByte) }

// PoolLayout is the usual one for a pool. Unraid starts the partition of an SSD at 1 MB.
func PoolLayout(diskBytes, sector int64, ssd bool) *Layout {
	first := int64(firstByte)
	if ssd {
		first = 1 << 20
	}
	if l := layouts(diskBytes, sector, first); len(l) > 0 {
		return &l[0]
	}
	return nil
}

func layouts(diskBytes, sector, firstByte int64) (out []Layout) {
	if sector < 512 || firstByte%sector != 0 || diskBytes < 2<<20+firstByte {
		return nil
	}
	n := diskBytes / sector
	if diskBytes/512 <= 0xffffffff {
		out = append(out, Layout{"mbr", firstByte, n*sector - firstByte})
	}
	last := n - 2 - (gptEntries+sector-1)/sector // the copy of the table is behind it
	return append(out, Layout{"gpt", firstByte, (last+1)*sector - firstByte})
}

// Disk is an open drive.
type Disk interface {
	io.ReaderAt
	io.WriterAt
}

// Write replaces a disk's partition table. Remains of an earlier table are wiped
// from both ends first, so that no program finds two tables that disagree.
func Write(d Disk, diskBytes, sector int64, l Layout) error {
	ok := false
	for _, x := range append(Layouts(diskBytes, sector), layouts(diskBytes, sector, 1<<20)...) {
		ok = ok || x == l
	}
	if !ok {
		return fmt.Errorf("this partition doesn't fit the disk")
	}
	blank := make([]byte, 1<<20)
	for _, at := range []int64{0, diskBytes - int64(len(blank))} {
		if _, err := d.WriteAt(blank, at); err != nil {
			return err
		}
	}
	first, end, last := l.Start/sector, (l.Start+l.Bytes)/sector-1, diskBytes/sector-1
	boot := make([]byte, sector)
	boot[510], boot[511] = 0x55, 0xaa
	if l.Kind == "mbr" {
		boot[446+4] = 0x83
		le.PutUint32(boot[446+8:], uint32(first))
		le.PutUint32(boot[446+12:], uint32(end-first+1))
		_, err := d.WriteAt(boot, 0)
		return err
	}
	boot[446+4] = 0xee
	le.PutUint32(boot[446+8:], 1)
	le.PutUint32(boot[446+12:], uint32(min(last, 0xffffffff)))
	var ids [32]byte // of the disk and of the partition
	if _, err := rand.Read(ids[:]); err != nil {
		return err
	}
	for i := 0; i < 32; i += 16 { // a random GUID, version 4
		ids[i+7], ids[i+8] = ids[i+7]&0x0f|0x40, ids[i+8]&0x3f|0x80
	}
	list := make([]byte, (gptEntries+sector-1)/sector*sector)
	copy(list, []byte{0xaf, 0x3d, 0xc6, 0x0f, 0x83, 0x84, 0x72, 0x47, 0x8e, 0x79, 0x3d, 0x69, 0xd8, 0x47, 0x7d, 0xe4}) // Linux files
	copy(list[16:], ids[16:])
	le.PutUint64(list[32:], uint64(first))
	le.PutUint64(list[40:], uint64(end))
	size := int64(len(list)) / sector
	head := func(self, other, at int64) []byte {
		h := make([]byte, sector)
		copy(h, "EFI PART")
		le.PutUint32(h[8:], 0x10000)
		le.PutUint32(h[12:], 92)
		le.PutUint64(h[24:], uint64(self))
		le.PutUint64(h[32:], uint64(other))
		le.PutUint64(h[40:], uint64(2+size))
		le.PutUint64(h[48:], uint64(last-1-size))
		copy(h[56:], ids[:16])
		le.PutUint64(h[72:], uint64(at))
		le.PutUint32(h[80:], 128)
		le.PutUint32(h[84:], 128)
		le.PutUint32(h[88:], crc32.ChecksumIEEE(list[:gptEntries]))
		le.PutUint32(h[16:], crc32.ChecksumIEEE(h[:92]))
		return h
	}
	for _, x := range []struct {
		b  []byte
		at int64
	}{{list, last - size}, {head(last, 1, last-size), last}, {list, 2}, {head(1, last, 2), 1}, {boot, 0}} {
		if _, err := d.WriteAt(x.b, x.at*sector); err != nil {
			return err
		}
	}
	return nil
}
