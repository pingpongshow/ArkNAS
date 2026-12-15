package superblock

import (
	"encoding/binary"
	"errors"
	"os"
	"testing"
	"time"
)

func sample() *Superblock {
	s := &Superblock{Minor: 9, Patch: 35, Created: time.Unix(1700000000, 0).UTC(), Events: 42, Clean: true, NumDisks: 4, Label: "TEST-LABEL"}
	for i := range s.Disks {
		s.Disks[i].Slot = i
	}
	s.Disks[0] = Disk{0, 7, 976762552, "WDC_WD10_P"}
	s.Disks[1] = Disk{1, 7, 976762552, "WDC_WD10_A"}
	s.Disks[2] = Disk{2, 5, 488386552, "WDC_WD05_B"} // disabled
	s.Disks[29] = Disk{29, 7, 976762552, "WDC_WD10_Q"}
	return s
}

func TestRoundTrip(t *testing.T) {
	in := sample()
	got, err := Parse(in.Encode())
	if err != nil {
		t.Fatal(err)
	}
	if got.Disks != in.Disks || got.Label != in.Label || got.Events != 42 || !got.Clean || !got.Created.Equal(in.Created) {
		t.Fatalf("mismatch: %+v", got)
	}
	if n := len(got.Assigned()); n != 4 {
		t.Fatalf("assigned = %d", n)
	}
	if got.Disks[2].Healthy() || !got.Disks[1].Healthy() || got.Disks[29].Name() != "parity2" {
		t.Fatal("disk state decoded wrongly")
	}
}

// Every single-byte change must be rejected.
func TestDamageDetected(t *testing.T) {
	good := sample().Encode()
	for i := range good {
		for _, x := range []byte{0x01, 0x80} {
			b := append([]byte(nil), good...)
			b[i] ^= x
			if _, err := Parse(b); err == nil {
				t.Fatalf("damage at byte %d was accepted", i)
			}
		}
	}
}

func TestWrongSize(t *testing.T) {
	good := sample().Encode()
	for _, n := range []int{0, 1, 512, 4095} {
		if _, err := Parse(good[:n]); !errors.Is(err, ErrSize) {
			t.Fatalf("len %d: %v", n, err)
		}
	}
	if _, err := Parse(append(good, 0)); !errors.Is(err, ErrSize) {
		t.Fatal(err)
	}
}

func TestVersion1(t *testing.T) {
	b := make([]byte, Size)
	le := binary.LittleEndian
	le.PutUint32(b[0:], Magic)
	le.PutUint32(b[4:], 1)
	d := b[128*2:]
	le.PutUint32(d[12:], 7)
	le.PutUint32(d[16:], 1234)
	copy(d[20:60], "ST31000  340AS                          ")
	copy(d[60:80], "            9QJ00001")
	le.PutUint32(b[16:], Checksum(b))
	s, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	if s.Disks[1].ID != "ST31000_340AS__9QJ00001" || s.Disks[1].SizeKB != 1234 {
		t.Fatalf("%+v", s.Disks[1])
	}
}

// Set REAL_SUPER_DAT to check a file from a real server. Nothing from it is printed.
func TestRealFile(t *testing.T) {
	p := os.Getenv("REAL_SUPER_DAT")
	if p == "" {
		t.Skip("REAL_SUPER_DAT not set")
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	s, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("version %d.%d.%d, %d assigned disks, clean=%v", s.Major, s.Minor, s.Patch, len(s.Assigned()), s.Clean)
}

func FuzzParse(f *testing.F) {
	f.Add(sample().Encode())
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, b []byte) {
		if len(b) == Size { // make the checksum valid, to reach the decoder
			binary.LittleEndian.PutUint32(b, Magic)
			binary.LittleEndian.PutUint32(b[16:], Checksum(b))
		}
		if s, err := Parse(b); err == nil {
			s.Assigned()
		}
	})
}
