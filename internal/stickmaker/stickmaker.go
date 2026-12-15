// Package stickmaker writes the image of a boot stick to a USB stick, on Windows, a Mac or
// Linux. It only ever offers sticks, so that nobody erases a disk by mistake.
package stickmaker

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"

	"arrayinspect/internal/bundle"
)

// Disk is a whole drive of the computer on which this runs.
type Disk struct {
	ID        string   // for the computer, such as "disk4", "sdb" or "2"
	Name      string   // for people
	Serial    string   // may be empty
	Bytes     int64    //
	USB       bool     //
	Removable bool     // a stick says so, and a USB hard disk doesn't
	System    bool     // the computer runs from it, or uses it for something of its own
	ReadOnly  bool     //
	Volumes   []string // names or places of what is on it
}

// Why says why a drive isn't offered, or "".
func (d Disk) Why(need int64) string {
	switch {
	case d.System:
		return "this computer is using it"
	case !d.USB:
		return "it isn't connected by USB"
	case !d.Removable:
		return "it's a hard disk or SSD, not a stick"
	case d.ReadOnly:
		return "it's write-protected"
	case d.Bytes < need:
		return "it's too small"
	case d.Bytes > 2<<40:
		return "it's far larger than any stick"
	}
	return ""
}

// Same reports whether this is still the same drive, and not another that was plugged in.
func (d Disk) Same(o Disk) bool {
	return d.ID == o.ID && d.Name == o.Name && d.Serial == o.Serial && d.Bytes == o.Bytes
}

// Size is how people know their sticks.
func (d Disk) Size() string {
	if d.Bytes >= 1e12 {
		return fmt.Sprintf("%.1f TB", float64(d.Bytes)/1e12)
	}
	return fmt.Sprintf("%.0f GB", float64(d.Bytes)/1e9)
}

// Raw is an open drive. Offsets and lengths are whole megabytes, except at the end.
type Raw interface {
	io.ReaderAt
	io.WriterAt
	// Settle waits until everything is on the drive, and forgets what is in memory, so that
	// reading it again really asks the drive.
	Settle() error
	Close() error
}

const step = 1 << 20

// Check looks at an image before anything is erased.
func Check(image string, t bundle.Trust, tell func(done, all int64)) (bundle.Stick, error) {
	var s bundle.Stick
	b, err := os.ReadFile(image + ".sig")
	if os.IsNotExist(err) {
		return s, fmt.Errorf("the file %s.sig is missing. It belongs to the image, so get it from the same place", image)
	} else if err != nil {
		return s, err
	}
	if s, err = bundle.VerifyStick(b, t); err != nil {
		return s, err
	}
	f, err := os.Open(image)
	if err != nil {
		return s, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := copyTo(h, io.LimitReader(f, s.Size+1), s.Size, tell)
	if err != nil {
		return s, err
	}
	if n != s.Size || hex.EncodeToString(h.Sum(nil)) != s.SHA256 {
		return s, errors.New("the image is damaged or was changed. Get it again")
	}
	return s, nil
}

func copyTo(w io.Writer, r io.Reader, all int64, tell func(done, all int64)) (n int64, err error) {
	b := make([]byte, step)
	for {
		k, err := io.ReadFull(r, b)
		if k > 0 {
			if _, err := w.Write(b[:k]); err != nil {
				return n, err
			}
			n += int64(k)
			tell(min(n, all), all)
		}
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			return n, nil
		} else if err != nil {
			return n, err
		}
	}
}

// Write puts the image on the drive and reads it again. The first megabyte, without which
// nothing on the stick can be found or started, is written when everything else was proved to
// be right. So a stick that was pulled out too early never looks like a good one, and the
// computer doesn't begin to use it in between.
func Write(d Raw, size int64, image io.ReaderAt, s bundle.Stick, writing, reading func(done, all int64)) error {
	if s.Size < 2*step || size < s.Size {
		return errors.New("the image doesn't fit on this stick")
	}
	b, o := buffer(step), buffer(step)
	zero := func(at, n int64) error {
		clear(b)
		_, err := d.WriteAt(b[:n], at)
		return err
	}
	if err := zero(0, step); err != nil {
		return fmt.Errorf("the stick can't be written to: %w", err)
	}
	// What an earlier use left at the very end would confuse some computers.
	if end := size / step * step; end-step >= s.Size {
		if err := zero(end-step, step); err != nil {
			return fmt.Errorf("the stick can't be written to at its end. It may be smaller than it claims: %w", err)
		}
		if n := (size - end) / 512 * 512; n > 0 {
			if err := zero(end, n); err != nil {
				return err
			}
		}
	}
	h := sha256.New()
	first := make([]byte, step)
	if _, err := image.ReadAt(first, 0); err != nil {
		return err
	}
	h.Write(first)
	for at := int64(step); at < s.Size; at += step {
		n := min(step, s.Size-at)
		if _, err := image.ReadAt(b[:n], at); err != nil && err != io.EOF {
			return fmt.Errorf("the image can't be read: %w", err)
		}
		h.Write(b[:n])
		if _, err := d.WriteAt(b[:n], at); err != nil {
			return fmt.Errorf("writing failed after %d MB. Try another stick: %w", at>>20, err)
		}
		writing(at+n, s.Size)
	}
	if hex.EncodeToString(h.Sum(nil)) != s.SHA256 {
		return errors.New("the image was changed while it was written. Start again")
	}
	if err := d.Settle(); err != nil {
		return fmt.Errorf("the stick didn't take everything: %w", err)
	}
	for at := int64(step); at < s.Size; at += step {
		n := min(step, s.Size-at)
		if _, err := image.ReadAt(b[:n], at); err != nil && err != io.EOF {
			return err
		}
		if err := same(d, o[:n], b[:n], at); err != nil {
			return err
		}
		reading(at+n, s.Size)
	}
	copy(b, first)
	if _, err := d.WriteAt(b, 0); err != nil {
		return fmt.Errorf("the beginning of the stick can't be written: %w", err)
	}
	if err := d.Settle(); err != nil {
		return fmt.Errorf("the stick didn't take everything: %w", err)
	}
	return same(d, o, b, 0)
}

func same(d Raw, got, want []byte, at int64) error {
	if _, err := d.ReadAt(got, at); err != nil && err != io.EOF {
		return fmt.Errorf("the stick can't be read again after %d MB, so it's broken. Use another one: %w", at>>20, err)
	}
	if !bytes.Equal(got, want) {
		return fmt.Errorf("the stick gives back something else than was written, after %d MB. It's broken or smaller than it claims. Use another one", at>>20)
	}
	return nil
}
