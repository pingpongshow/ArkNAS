// Package superblock reads Unraid's array configuration file (super.dat).
//
// The layout comes from the GPLv2 md_unraid driver header (md_unraid.h), as
// published in the NonRAID project. The file is 4096 bytes: 32 descriptors of
// 128 bytes each. The first holds array-wide fields, the next 30 hold one disk
// slot each, and the last is reserved. All integers are little-endian.
package superblock

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	Size  = 4096 // bytes in the file
	Magic = 0xb92b4efc
	Slots = 30
	SlotP = 0  // first parity disk
	SlotQ = 29 // second parity disk

	descBytes = 128
	idBytes   = 80
)

// Disk state bits.
const (
	stateValid   = 1 << 0
	stateEnabled = 1 << 1
	stateActive  = 1 << 2
)

var (
	ErrSize     = errors.New("array file is not exactly 4096 bytes")
	ErrMagic    = errors.New("not an Unraid array file (wrong signature)")
	ErrChecksum = errors.New("array file is damaged (checksum does not match)")
	ErrVersion  = errors.New("array file version is not supported")
)

// Disk is one slot of the array.
type Disk struct {
	Slot   int
	State  uint32
	SizeKB uint64 // usable size in 1024-byte blocks
	ID     string // normally MODEL_SERIAL
}

func (d Disk) Active() bool   { return d.State&stateActive != 0 }
func (d Disk) Enabled() bool  { return d.State&stateEnabled != 0 }
func (d Disk) Valid() bool    { return d.State&stateValid != 0 }
func (d Disk) Parity() bool   { return d.Slot == SlotP || d.Slot == SlotQ }
func (d Disk) Assigned() bool { return d.Active() && (d.SizeKB != 0 || d.ID != "") }

// Healthy reports whether the slot is in normal use with trusted contents.
func (d Disk) Healthy() bool { return d.Active() && d.Enabled() && d.Valid() }

// Name is the name Unraid shows for the slot.
func (d Disk) Name() string {
	switch d.Slot {
	case SlotP:
		return "parity"
	case SlotQ:
		return "parity2"
	}
	return fmt.Sprintf("disk%d", d.Slot)
}

// Superblock is the decoded array file.
type Superblock struct {
	Major, Minor, Patch uint32
	Created, Updated    time.Time
	Events              uint32
	Clean               bool
	NumDisks            uint32
	SyncStart, SyncEnd  time.Time
	SyncErrors          uint32
	SyncExit            int32
	// Label holds the identity of the Unraid boot stick on real systems. It is
	// tied to the owner's licence, so treat it as private.
	Label string
	Disks [Slots]Disk
}

// Checksum computes the kernel's csum_partial over the file, with the stored
// checksum field treated as zero. b must be Size bytes.
func Checksum(b []byte) uint32 {
	var sum uint64
	for i := 0; i+4 <= len(b); i += 4 {
		if i == 16 {
			continue
		}
		sum += uint64(binary.LittleEndian.Uint32(b[i:]))
	}
	for sum>>32 != 0 {
		sum = sum&0xffffffff + sum>>32
	}
	return uint32(sum)
}

// sameSum compares ones-complement sums, where 0 and 0xffffffff are equal.
func sameSum(a, b uint32) bool { return a%0xffffffff == b%0xffffffff }

func cstr(b []byte) string {
	if i := strings.IndexByte(string(b), 0); i >= 0 {
		b = b[:i]
	}
	return string(b)
}

func unix(v uint32) time.Time {
	if v == 0 {
		return time.Time{}
	}
	return time.Unix(int64(v), 0).UTC()
}

// Parse decodes and checks an array file. It never accepts a damaged file.
func Parse(b []byte) (*Superblock, error) {
	if len(b) != Size {
		return nil, fmt.Errorf("%w (found %d)", ErrSize, len(b))
	}
	u := func(word int) uint32 { return binary.LittleEndian.Uint32(b[word*4:]) }
	if u(0) != Magic {
		return nil, ErrMagic
	}
	if !sameSum(Checksum(b), u(4)) {
		return nil, ErrChecksum
	}
	s := &Superblock{
		Major: u(1), Minor: u(2), Patch: u(3),
		Created: unix(u(5)), Updated: unix(u(6)), Events: u(7),
		Clean: u(9)&1 != 0, NumDisks: u(10),
		SyncStart: unix(u(11)), SyncErrors: u(12),
	}
	if s.Major != 2 && s.Major != 1 && s.Major != 0 {
		return nil, fmt.Errorf("%w (%d.%d.%d)", ErrVersion, s.Major, s.Minor, s.Patch)
	}
	if s.Major == 2 {
		s.SyncEnd = unix(u(13))
		s.SyncExit = int32(u(14))
		s.Label = cstr(b[64:96])
	}
	for i := range s.Disks {
		d := b[descBytes*(i+1):][:descBytes]
		w := func(n int) uint32 { return binary.LittleEndian.Uint32(d[n*4:]) }
		x := &s.Disks[i]
		x.Slot, x.State = i, w(3)
		if s.Major == 2 {
			x.SizeKB = binary.LittleEndian.Uint64(d[16:])
			x.ID = cstr(d[24 : 24+idBytes])
		} else {
			// Files from before version 2 store model and serial separately,
			// padded with spaces. The driver joins them the same way.
			x.SizeKB = uint64(w(4))
			m, n := squeeze(d[20:60]), squeeze(d[60:80])
			if m != "" || n != "" {
				x.ID = m + "_" + n
			}
		}
	}
	return s, nil
}

// squeeze copies the driver's strcat_sb_old_id: each run of spaces becomes one
// underscore, and trailing spaces are dropped.
func squeeze(b []byte) string {
	var out strings.Builder
	space := false
	for _, c := range b {
		if c == 0 {
			break
		}
		if c == ' ' {
			space = true
			continue
		}
		if space {
			out.WriteByte('_')
			space = false
		}
		out.WriteByte(c)
	}
	return out.String()
}

// Assigned lists the slots in use.
func (s *Superblock) Assigned() []Disk {
	var out []Disk
	for _, d := range s.Disks {
		if d.Assigned() {
			out = append(out, d)
		}
	}
	return out
}

// Encode writes a version 2 file. It exists for test arrays only.
func (s *Superblock) Encode() []byte {
	b := make([]byte, Size)
	p := func(word int, v uint32) { binary.LittleEndian.PutUint32(b[word*4:], v) }
	ts := func(t time.Time) uint32 {
		if t.IsZero() {
			return 0
		}
		return uint32(t.Unix())
	}
	p(0, Magic)
	p(1, 2)
	p(2, s.Minor)
	p(3, s.Patch)
	p(5, ts(s.Created))
	p(6, ts(s.Updated))
	p(7, s.Events)
	if s.Clean {
		p(9, 1)
	}
	p(10, s.NumDisks)
	p(11, ts(s.SyncStart))
	p(12, s.SyncErrors)
	p(13, ts(s.SyncEnd))
	p(14, uint32(s.SyncExit))
	copy(b[64:95], s.Label)
	for i, d := range s.Disks {
		o := b[descBytes*(i+1):][:descBytes]
		binary.LittleEndian.PutUint32(o[8:], uint32(i))
		binary.LittleEndian.PutUint32(o[12:], d.State)
		binary.LittleEndian.PutUint64(o[16:], d.SizeKB)
		copy(o[24:24+idBytes-1], d.ID)
	}
	p(4, Checksum(b))
	return b
}
