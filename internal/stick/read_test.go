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
