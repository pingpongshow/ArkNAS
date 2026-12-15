// Package recrypt adds encryption to a filesystem that is in use, or takes it away, without
// copying the files elsewhere.
//
// LUKS2 needs 16 MB at the start of a partition. To make room, the filesystem is made
// smaller first, and then its contents move by that much. cryptsetup does this so that it
// can be cut short at any moment. Two moments are left to us, because the start of the
// partition is overwritten in one go then:
//
//	              start                                    end
//	plain:        | filesystem ............................ | free ......... |
//	encrypting:   | header | filesystem, moving to the right ................ |
//	encrypted:    | header | filesystem ................................ free |
//	decrypting:   | filesystem, moving to the left ......... | old start | header |
//
// Before the start is overwritten, it's copied to the free space at the end. Until the first
// file is written after that, Undo brings everything back. While encryption is taken
// away, the header can't be at the start any more, so it's in the last 16 MB.
package recrypt

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
)

const (
	// Slot is the size of a header.
	Slot = 16 << 20
	// Free is what has to be free behind the filesystem.
	Free = 3 * Slot
)

// Device is a partition that can be written.
type Device interface {
	io.ReaderAt
	io.WriterAt
	Sync() error
}

// keep says where the old start is kept.
func keep(size int64, encrypt bool) int64 {
	if encrypt { // cryptsetup puts the same there itself
		return size - Slot
	}
	return size - 2*Slot
}

// move copies a slot and makes sure that it has arrived.
func move(d Device, from, to int64) error {
	a, b := make([]byte, Slot), make([]byte, Slot)
	if _, err := d.ReadAt(a, from); err != nil {
		return err
	}
	if _, err := d.WriteAt(a, to); err != nil {
		return err
	}
	if err := d.Sync(); err != nil {
		return err
	}
	if _, err := d.ReadAt(b, to); err != nil {
		return err
	}
	if !bytes.Equal(a, b) {
		return errors.New("what was written to the drive isn't what is read back")
	}
	return nil
}

// Save copies the start of the partition to where Undo finds it. Nothing in use is changed.
func Save(d Device, size int64, encrypt bool) error {
	if size < 4*Free {
		return errors.New("the partition is too small")
	}
	return move(d, 0, keep(size, encrypt))
}

// Undo brings the start back. It may only be used after Save, and before the filesystem
// was opened again. The copy stays, so this can be repeated after another cut.
func Undo(d Device, size int64, encrypt bool) error {
	if err := move(d, keep(size, encrypt), 0); err != nil {
		return err
	}
	if encrypt {
		return nil
	}
	if _, err := d.WriteAt(make([]byte, Slot), size-Slot); err != nil { // the header at the end
		return err
	}
	return d.Sync()
}

// Wipe removes what is left at the end once encryption has been taken away.
func Wipe(d Device, size int64) error {
	zero := make([]byte, Slot)
	for _, o := range []int64{size - Slot, size - 2*Slot} {
		if _, err := d.WriteAt(zero, o); err != nil {
			return err
		}
	}
	return d.Sync()
}

// State is what the headers of a partition say.
type State struct {
	// Moving means that encryption is being added or taken away, perhaps after a cut.
	Moving bool
	// Tail means that the header is at the end: encryption is being taken away, or was.
	Tail bool
	// Share is how much of it is encrypted, from 0 to 1.
	Share float64
	// Offset is where the contents begin once it's encrypted.
	Offset int64
	// Keyless means that nothing can ever open it, because making it was cut short before it
	// got a key.
	Keyless bool

	spent bool // no slot has a key any more
}

// Look reads the state of a partition. A partition without a LUKS2 header has none.
func Look(r io.ReaderAt, size int64) State {
	s, ok := read(r, 0, size)
	if ok {
		s.spent = false
		return s
	}
	if size > Free {
		if s, ok = read(r, size-Slot, size); ok && (s.Moving || s.Share == 0) {
			s.Tail = true
			// cryptsetup ends in two steps: it removes the keys once everything is plain, and
			// then the note that it's at work. After a cut in between, nothing is left to do,
			// and the note alone would make us ask for a key that can't exist any more.
			if s.spent && s.Share == 0 {
				s.Moving = false
			}
			s.spent = false
			return s
		}
	}
	return State{}
}

type segment struct {
	Type   string   `json:"type"`
	Offset string   `json:"offset"`
	Size   string   `json:"size"`
	Flags  []string `json:"flags"`
}

// header reads the newest valid copy of a header, and where in the header that is.
func header(r io.ReaderAt, at int64) (best []byte, where int64) {
	var seq uint64
	for _, h := range []struct {
		at    int64
		magic string
	}{{0, "LUKS\xba\xbe"}, {16 << 10, "SKUL\xba\xbe"}} {
		b := make([]byte, 16<<10)
		if _, err := r.ReadAt(b, at+h.at); err != nil || string(b[:6]) != h.magic || binary.BigEndian.Uint16(b[6:]) != 2 {
			continue
		}
		n := binary.BigEndian.Uint64(b[8:])
		if n < 16<<10 || n > 4<<20 || n&(n-1) != 0 {
			continue
		}
		if n > 16<<10 { // the second copy is elsewhere then, and the first has to do
			b = make([]byte, n)
			if _, err := r.ReadAt(b, at+h.at); err != nil {
				continue
			}
		}
		x := bytes.Clone(b)
		clear(x[448 : 448+64])
		if sum := sha256.Sum256(x); !bytes.Equal(b[448:448+32], sum[:]) { // it's being written, or damaged
			continue
		}
		if s := binary.BigEndian.Uint64(b[16:]); best == nil || s > seq {
			best, seq, where = b, s, h.at
		}
	}
	return best, where
}

func read(r io.ReaderAt, at, size int64) (s State, ok bool) {
	b, _ := header(r, at)
	if b == nil {
		return s, false
	}
	text := b[4096:]
	var j struct {
		Segments map[string]segment `json:"segments"`
		Keyslots map[string]struct {
			Type string `json:"type"`
		} `json:"keyslots"`
		Config struct {
			Requirements struct {
				Mandatory []string `json:"mandatory"`
			} `json:"requirements"`
		} `json:"config"`
	}
	if i := bytes.IndexByte(text, 0); i >= 0 {
		text = text[:i]
	}
	if json.Unmarshal(text, &j) != nil {
		return s, false
	}
	s.Moving = slices.ContainsFunc(j.Config.Requirements.Mandatory, func(x string) bool { return strings.HasPrefix(x, "online-reencrypt") })
	s.Keyless, s.spent = len(j.Keyslots) == 0, true
	for _, k := range j.Keyslots {
		s.spent = s.spent && k.Type == "reencrypt" // that one is for its own notes
	}
	var all, dark int64
	for _, x := range j.Segments {
		if len(x.Flags) > 0 {
			for _, f := range x.Flags {
				if f == "backup-final" && x.Type == "crypt" {
					s.Offset, _ = strconv.ParseInt(x.Offset, 10, 64)
				}
			}
			continue
		}
		o, _ := strconv.ParseInt(x.Offset, 10, 64)
		n, err := strconv.ParseInt(x.Size, 10, 64)
		if err != nil { // "dynamic"
			n = max(0, size-o)
		}
		all += n
		if x.Type == "crypt" {
			dark += n
			if !s.Moving {
				s.Offset = o
			}
		}
	}
	if all > 0 {
		s.Share = float64(dark) / float64(all)
	}
	return s, true
}

// Ready says why encryption can't be taken away from a partition in place.
func Ready(r io.ReaderAt, size int64) error {
	switch s, ok := read(r, 0, size); {
	case !ok:
		return errors.New("it has the older encryption LUKS 1, or a damaged header. Only LUKS 2 can be taken away in place")
	case s.Keyless:
		return errors.New("nothing can open it, because its header has no key")
	case s.Moving:
		return errors.New("its encryption is being changed already")
	case s.Offset != Slot:
		return fmt.Errorf("its header is %d MB long, not 16 as usual", s.Offset>>20)
	}
	return nil
}
