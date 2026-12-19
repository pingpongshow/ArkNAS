package array

import (
	"bytes"
	"encoding/binary"
	"testing"
)

// fat32 makes a tiny FAT32 filesystem with one file in its root folder.
func fat32(name string, data []byte) []byte {
	const sector, reserved, fatSectors = 512, 32, 64
	img := make([]byte, 4<<20)
	b, le := img[:512], binary.LittleEndian
	le.PutUint16(b[11:], sector)
	b[13] = 1 // a sector per cluster
	le.PutUint16(b[14:], reserved)
	b[16] = 1
	le.PutUint32(b[32:], uint32(len(img)/sector))
	le.PutUint32(b[36:], fatSectors)
	le.PutUint32(b[44:], 2)
	copy(b[82:], "FAT32   ")
	b[510], b[511] = 0x55, 0xaa
	fat := img[reserved*sector:]
	le.PutUint32(fat[2*4:], 0x0fffffff) // the root folder
	le.PutUint32(fat[3*4:], 0x0fffffff) // the file
	data0 := (reserved + fatSectors) * sector
	e := img[data0 : data0+32]
	copy(e, name)
	le.PutUint16(e[26:], 3)
	le.PutUint32(e[28:], uint32(len(data)))
	copy(img[data0+sector:], data)
	return img
}

func TestOtherSystem(t *testing.T) {
	img := fat32("CHANGES TXT", []byte("# Version 7.4.1 2026-05-01\n\nChanges ..."))
	if got := otherSystem(bytes.NewReader(img)); got != "Unraid 7.4.1 boot stick" {
		t.Error(got)
	}
	if got := otherSystem(bytes.NewReader(fat32("OTHER   TXT", []byte("x")))); got != "Unraid boot stick" {
		t.Error(got)
	}
	c := &Candidate{Other: "Unraid boot stick", Refuse: []string{OtherStick, OtherBoots}}
	if !c.OnlyOther() {
		t.Error("only another system's stick")
	}
	c.Refuse = append(c.Refuse, "that disk is in use (sdf1)")
	if c.OnlyOther() {
		t.Error("in use")
	}
	if (&Candidate{Refuse: []string{OtherStick}}).OnlyOther() {
		t.Error("not named")
	}
}
