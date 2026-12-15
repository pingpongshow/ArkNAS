// Package fsprobe identifies filesystems by reading their on-disk headers. It
// never mounts anything, because mounting can write even when asked not to.
package fsprobe

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"io"
	"strings"
)

type State string

const (
	Clean       State = "clean"
	NeedsReplay State = "needs-replay" // not shut down cleanly
	Damaged     State = "damaged"
	Locked      State = "locked" // encrypted
	Unsupported State = "unsupported"
	Unknown     State = "unknown" // recognised, but its state can't be told from headers
	Empty       State = "empty"
)

type Info struct {
	Type   string // xfs, btrfs, zfs, ext4, reiserfs, luks or ""
	State  State
	Label  string
	UUID   string
	Bytes  int64 // size the filesystem says it has
	Detail string
	Notes  []string

	Members uint64 // btrfs: devices in the filesystem
	Number  uint64 // btrfs: this device's number. 0 is a new one that is still being filled
	// Written counts how often Btrfs has stored a state of everything. It's the same on
	// all its devices, so one that is behind was away meanwhile.
	Written uint64
	ZFS     *ZFSLabel
}

var (
	castagnoli = crc32.MakeTable(crc32.Castagnoli)
	be         = binary.BigEndian
	le         = binary.LittleEndian
)

func uuid(b []byte) string {
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func text(b []byte) string {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		b = b[:i]
	}
	return string(b)
}

// Probe examines one partition of the given size.
func Probe(r io.ReaderAt, size int64) (Info, error) {
	head := make([]byte, 128*1024)
	n, err := r.ReadAt(head, 0)
	if err != nil && err != io.EOF {
		return Info{}, err
	}
	clear(head[n:])
	// ZFS goes first: its labels leave the start of the partition alone, so an
	// old filesystem header can survive there.
	if l, err := readZFS(r, size); err == nil && l != nil {
		return zfsInfo(l, size), nil
	} else if err != nil {
		return Info{Type: "zfs", State: Damaged, Detail: err.Error()}, nil
	}
	switch {
	case bytes.HasPrefix(head, []byte("LUKS\xba\xbe")):
		i := Info{Type: "luks", State: Locked, Detail: "Encrypted. It must be unlocked before the filesystem inside can be checked."}
		v := be.Uint16(head[6:])
		i.UUID = text(head[168:208])
		if v == 2 {
			i.Label = text(head[24:72])
		}
		if v != 1 && v != 2 {
			i.State, i.Detail = Unsupported, fmt.Sprintf("LUKS version %d isn't supported.", v)
		}
		return i, nil
	case bytes.HasPrefix(head, []byte("XFSB")):
		return xfs(head, size), nil
	case string(head[0x10040:0x10048]) == "_BHRfS_M":
		return btrfs(head[0x10000:0x11000], size), nil
	case bytes.HasPrefix(head[0x10034:], []byte("ReIsEr")):
		return Info{Type: "reiserfs", State: Unsupported, Detail: "Linux removed ReiserFS in version 6.13. Convert this disk to XFS or ZFS in Unraid first."}, nil
	case string(head[0x52:0x57]) == "FAT32":
		return Info{Type: "vfat", State: Clean, Label: strings.TrimSpace(string(head[0x47:0x52]))}, nil
	case string(head[0x36:0x3b]) == "FAT16" || string(head[0x36:0x3b]) == "FAT12":
		return Info{Type: "vfat", State: Clean, Label: strings.TrimSpace(string(head[0x2b:0x36]))}, nil
	case le.Uint16(head[1080:]) == 0xef53:
		return ext4(head[1024:2048], size), nil
	}
	for _, b := range head {
		if b != 0 {
			return Info{State: Damaged, Detail: "No known filesystem was found, but there is data here."}, nil
		}
	}
	return Info{State: Empty, Detail: "No filesystem was found."}, nil
}

func tooBig(i *Info, size int64) {
	if i.Bytes > size {
		i.State = Damaged
		i.Detail = fmt.Sprintf("The filesystem says it has %d bytes but the partition has only %d.", i.Bytes, size)
	}
}

const xfsKnown = 0x7ff // incompatible features Linux 6.18 understands

func xfs(b []byte, size int64) Info {
	i := Info{Type: "xfs", State: Unknown, UUID: uuid(b[32:]), Label: text(b[108:120]),
		Detail: "The header is good. Whether it was shut down cleanly needs the log check."}
	i.Bytes = int64(be.Uint64(b[8:])) * int64(be.Uint32(b[4:]))
	sect := int(be.Uint16(b[102:]))
	switch v := be.Uint16(b[100:]) & 0xf; v {
	case 5:
		if sect < 512 || sect > 32768 {
			i.State, i.Detail = Damaged, "The header has an impossible sector size."
			return i
		}
		c := append([]byte(nil), b[:sect]...)
		copy(c[224:228], []byte{0, 0, 0, 0})
		if crc32.Checksum(c, castagnoli) != le.Uint32(b[224:]) {
			i.State, i.Detail = Damaged, "The header checksum is wrong."
			return i
		}
		f := be.Uint32(b[216:])
		if x := f &^ xfsKnown; x != 0 {
			i.State, i.Detail = Unsupported, fmt.Sprintf("Uses XFS features this system doesn't know (%#x).", x)
			return i
		}
		if f&0x10 != 0 {
			i.State, i.Detail = Damaged, "The filesystem is marked as needing repair."
			return i
		}
	case 4:
		i.Notes = append(i.Notes, "This uses the old XFS v4 format, which Linux plans to drop in 2030. It works for now.")
	default:
		i.State, i.Detail = Damaged, fmt.Sprintf("Unexpected XFS version %d.", v)
		return i
	}
	tooBig(&i, size)
	return i
}

const btrfsKnown = 0x11fff // incompatible features a normal Linux 6.18 build understands

func btrfs(b []byte, size int64) Info {
	i := Info{Type: "btrfs", State: Clean, UUID: uuid(b[0x20:]), Label: text(b[0x12b:0x22b]), Members: le.Uint64(b[0x88:]), Number: le.Uint64(b[0xc9:]), Written: le.Uint64(b[0x48:])}
	if le.Uint16(b[0xc4:]) == 0 && crc32.Checksum(b[0x20:], castagnoli) != le.Uint32(b) {
		i.State, i.Detail = Damaged, "The header checksum is wrong."
		return i
	}
	if x := le.Uint64(b[0xbc:]) &^ btrfsKnown; x != 0 {
		i.State, i.Detail = Unsupported, fmt.Sprintf("Uses Btrfs features this system doesn't know (%#x).", x)
		return i
	}
	i.Bytes = int64(le.Uint64(b[0xc9+8:])) // this device's share
	if le.Uint64(b[0x60:]) != 0 {
		i.State, i.Detail = NeedsReplay, "It wasn't shut down cleanly."
	}
	tooBig(&i, size)
	return i
}

func ext4(b []byte, size int64) Info {
	i := Info{Type: "ext4", State: Clean, UUID: uuid(b[0x68:]), Label: text(b[0x78:0x88])}
	i.Bytes = int64(le.Uint32(b[4:])) * (1024 << (le.Uint32(b[0x18:]) & 7))
	switch st := le.Uint16(b[0x3a:]); {
	case st&2 != 0:
		i.State, i.Detail = Damaged, "The filesystem recorded errors."
	case le.Uint32(b[0x60:])&4 != 0 || st&1 == 0:
		i.State, i.Detail = NeedsReplay, "It wasn't shut down cleanly."
	}
	tooBig(&i, size)
	return i
}

const zfsEnds = 4<<20 + 512<<10 // labels and the room for a boot program, which ZFS keeps at both ends

func zfsInfo(l *ZFSLabel, size int64) Info {
	i := Info{Type: "zfs", Label: l.Pool, UUID: fmt.Sprint(l.PoolGUID), ZFS: l}
	switch l.State {
	case 0:
		i.State, i.Detail = NeedsReplay, "The pool is in use, or wasn't closed by its last system."
	case 1:
		i.State = Clean
	default:
		i.State, i.Detail = Damaged, fmt.Sprintf("The label has state %d: this device isn't part of a live pool.", l.State)
	}
	var bad []string
	for _, f := range l.Features {
		if !zfsKnown[f] {
			bad = append(bad, f)
		}
	}
	if l.Role == "" && len(l.Tree.Children) == 0 && l.Tree.Asize > 0 { // a device of its own
		i.Bytes = int64(l.Tree.Asize) + zfsEnds
		if i.State != Damaged {
			tooBig(&i, size)
		}
	}
	if len(bad) > 0 {
		i.State, i.Detail = Unsupported, "Needs ZFS features this system doesn't have: "+strings.Join(bad, ", ")
	}
	return i
}
