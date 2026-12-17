package settings

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"strings"
	"time"
)

// Batch decides when changed settings are saved on the stick. Many changes in a row,
// such as containers being made one after another, give one save: once nothing has
// changed for Quiet, but never later than Most after the first unsaved change, so that
// a crash loses at most that much.
type Batch struct {
	Quiet, Most time.Duration
	Pack        func() ([]byte, error) // the settings as they are now
	Save        func() error
	// Saved, if set, says whether settings were saved by someone else, such as
	// "arknas-system settings save", so that they aren't saved twice.
	Saved func(packed []byte) bool

	saved, seen   []byte
	first, latest time.Time
	pending       bool
}

// Look is called now and then. It saves if it's time, and says whether it did.
func (b *Batch) Look(now time.Time) (bool, error) {
	p, err := b.Pack()
	if err != nil {
		return false, err
	}
	if b.saved != nil && bytes.Equal(p, b.saved) || b.Saved != nil && b.Saved(p) {
		b.saved, b.seen, b.pending = p, p, false
		return false, nil
	}
	if !b.pending {
		b.pending, b.first, b.latest, b.seen = true, now, now, p
	} else if !bytes.Equal(p, b.seen) {
		b.latest, b.seen = now, p
	}
	if now.Sub(b.latest) < b.Quiet && now.Sub(b.first) < b.Most {
		return false, nil
	}
	return true, b.save(p)
}

// Now saves at once whatever isn't saved, as before a shutdown.
func (b *Batch) Now() (bool, error) {
	p, err := b.Pack()
	if err != nil {
		return false, err
	}
	if b.saved != nil && bytes.Equal(p, b.saved) || b.Saved != nil && b.Saved(p) {
		return false, nil
	}
	return true, b.save(p)
}

// Waiting says since when a change waits to be saved.
func (b *Batch) Waiting() (time.Time, bool) { return b.first, b.pending }

func (b *Batch) save(p []byte) error {
	if err := b.Save(); err != nil {
		return err // it stays waiting, and the next look tries again
	}
	b.saved, b.seen, b.pending = p, p, false
	return nil
}

// Mark describes what a save wrote: the settings, the format they were written in for the other
// copy, and the stick. A save with the same mark would write the same again, so it's left out.
func Mark(packed []byte, format int, stick string) string {
	return fmt.Sprintf("%x\n%d %s\n", sha256.Sum256(packed), format, stick)
}

// Unchanged says whether a mark is of these settings, whatever the format and the stick.
func Unchanged(mark string, packed []byte) bool {
	first, _, _ := strings.Cut(mark, "\n")
	return first == fmt.Sprintf("%x", sha256.Sum256(packed))
}
