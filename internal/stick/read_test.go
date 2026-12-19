package stick

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestReadFile(t *testing.T) {
	const sector, reserved, fatSectors = 512, 32, 64
	img := make([]byte, 4<<20)
	b, le := img[:512], binary.LittleEndian
	le.PutUint16(b[11:], sector)
	b[13] = 1
	le.PutUint16(b[14:], reserved)
	b[16] = 1
	le.PutUint32(b[32:], uint32(len(img)/sector))
	le.PutUint32(b[36:], fatSectors)
	le.PutUint32(b[44:], 2)
	copy(b[82:], "FAT32   ")
	b[510], b[511] = 0x55, 0xaa
	fat := img[reserved*sector:]
	le.PutUint32(fat[1*4:], 0x0fffffff) // closed in order
	le.PutUint32(fat[2*4:], 0x0fffffff) // the root folder
	le.PutUint32(fat[3*4:], 9)          // the file, in two pieces
	le.PutUint32(fat[9*4:], 0x0fffffff)
	data := (reserved + fatSectors) * sector
	at := func(c int) int { return data + (c-2)*sector }
	e := img[at(2) : at(2)+32]
	copy(e, "MANIFESTJSO")
	content := append(bytes.Repeat([]byte("a"), 512), []byte("bcd")...)
	le.PutUint16(e[26:], 3)
	le.PutUint32(e[28:], uint32(len(content)))
	copy(img[at(3):], content[:512])
	copy(img[at(9):], content[512:])

	got, err := ReadFile(bytes.NewReader(img), "MANIFEST.JSO", 1<<20)
	if err != nil || !bytes.Equal(got, content) {
		t.Fatalf("%q %v", got[len(got)-4:], err)
	}
	if _, err := ReadFile(bytes.NewReader(img), "MANIFEST.JSO", 100); err == nil {
		t.Error("too large")
	}
	s, err := Look(bytes.NewReader(img))
	clusters := int64(len(img)/sector - reserved - fatSectors)
	if err != nil || s.Dirty || s.Size != clusters*sector || s.Free != (clusters-3)*sector {
		t.Errorf("%+v %v", s, err)
	}
	img[65] = 1
	if s, _ := Look(bytes.NewReader(img)); !s.Dirty {
		t.Error("dirty")
	}
}

type memRW struct{ b []byte }

func (m *memRW) ReadAt(p []byte, at int64) (int, error)  { return copy(p, m.b[at:]), nil }
func (m *memRW) WriteAt(p []byte, at int64) (int, error) { return copy(m.b[at:], p), nil }

func TestClean(t *testing.T) {
	const sector, reserved, fatSectors = 512, 32, 64
	img := make([]byte, 4<<20)
	b, le := img[:512], binary.LittleEndian
	le.PutUint16(b[11:], sector)
	b[13] = 1
	le.PutUint16(b[14:], reserved)
	b[16] = 2
	le.PutUint32(b[32:], uint32(len(img)/sector))
	le.PutUint32(b[36:], fatSectors)
	le.PutUint32(b[44:], 2)
	le.PutUint16(b[50:], 6)
	copy(b[82:], "FAT32   ")
	b[510], b[511] = 0x55, 0xaa
	copy(img[6*sector:], b)
	for i := range 2 {
		fat := img[(reserved+i*fatSectors)*sector:]
		le.PutUint32(fat[4:], 0x0fffffff)
		le.PutUint32(fat[8:], 0x0fffffff)
	}
	m := &memRW{img}
	if changed, err := Clean(m); changed || err != nil {
		t.Fatal("a clean one was changed", err)
	}
	img[65] |= 1
	img[6*sector+65] |= 1
	le.PutUint32(img[(reserved+fatSectors)*sector+4:], 0x07ffffff) // Windows' flag in the second table
	if s, _ := Look(bytes.NewReader(img)); !s.Dirty {
		t.Fatal("not dirty")
	}
	if changed, err := Clean(m); !changed || err != nil {
		t.Fatal(changed, err)
	}
	if img[65] != 0 || img[6*sector+65] != 0 || le.Uint32(img[(reserved+fatSectors)*sector+4:]) != 0x0fffffff || img[82] != 'F' {
		t.Error("not cleaned", img[65], img[6*sector+65])
	}
	if s, _ := Look(bytes.NewReader(img)); s.Dirty {
		t.Error("still dirty")
	}
}

func TestDamage(t *testing.T) {
	dirty := `fsck.fat 4.2 (2021-01-31)
There are differences between boot sector and its backup.
This is mostly harmless. Differences: (offset:original/backup)
  65:01/00
  Not automatically fixing this.
Dirty bit is set. Fs was not properly unmounted and some data may be corrupt.
 Automatically removing dirty bit.

Leaving filesystem unchanged.
/dev/sdb1: 2 files, 2/260093 clusters
`
	if d := Damage(dirty); len(d) != 0 {
		t.Error(d)
	}
	broken := `fsck.fat 4.2 (2021-01-31)
FATs differ but appear to be intact.
  Using first FAT.
/X
  Contains a free cluster (3). Assuming EOF.
Dirty bit is set. Fs was not properly unmounted and some data may be corrupt.
 Automatically removing dirty bit.
Free cluster summary wrong (260091 vs. really 260092)
  Auto-correcting.
/dev/sdb1: 2 files, 1/260093 clusters
`
	if d := Damage(broken); len(d) != 4 || d[0] != "FATs differ but appear to be intact." {
		t.Error(d)
	}
	if d := Damage("  12:01/00\n"); len(d) != 1 {
		t.Error("another difference of the backup is damage", d)
	}
}

func TestIOErrors(t *testing.T) {
	log := []string{
		"sd 2:0:0:0: [sdb] tag#0 FAILED Result: hostbyte=DID_OK driverbyte=DRIVER_OK",
		"I/O error, dev sdb, sector 2048 op 0x0:(READ) flags 0x80700 phys_seg 1 prio class 2",
		"blk_update_request: I/O error, dev sdb, sector 8 op 0x1:(WRITE) flags 0x0",
		"Buffer I/O error on dev sdb1, logical block 0, async page read",
		"I/O error, dev sdbc, sector 1 op 0x0:(READ)",
		"I/O error, dev sda, sector 1 op 0x0:(READ)",
		"I/O error, dev nvme0n1p2, sector 1 op 0x0:(READ)",
		"sd 2:0:0:0: [sdb] Mode Sense: 43 00 00 00",
	}
	if n := IOErrors(log, "sdb"); n != 3 {
		t.Error("sdb", n)
	}
	if n := IOErrors(log, "nvme0n1"); n != 1 {
		t.Error("nvme", n)
	}
	if n := IOErrors(log, "sdc"); n != 0 {
		t.Error("sdc", n)
	}
}
