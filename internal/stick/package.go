package stick

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// PackagePath is a reserved place on the stick for one package that has to work while storage
// is closed. Like the settings, it's written in place, so the stick's file table stays untouched.
const PackagePath = "config/packages.bin"

// packHead begins each of the two halves of the place. A new package goes into the half that
// isn't needed, and its head is written last. So a power cut leaves the one before.
const packHead = "ARKNASK1"

const packStart = 4096

// ErrNoPackage means that nothing was put there.
var ErrNoPackage = errors.New("there is no package on the stick")

// Place is what is needed of the reserved place.
type Place interface {
	io.ReaderAt
	io.WriterAt
	Sync() error
	Size() int64
}

type half struct {
	Place
	base, size int64
}

func (h half) ReadAt(b []byte, at int64) (int, error)  { return h.Place.ReadAt(b, h.base+at) }
func (h half) WriteAt(b []byte, at int64) (int, error) { return h.Place.WriteAt(b, h.base+at) }
func (h half) Size() int64                             { return h.size }

func halves(p Place) [2]half {
	n := p.Size() / 2 / packStart * packStart
	return [2]half{{p, 0, n}, {p, n, n}}
}

type head struct {
	size int64
	sum  []byte
	turn uint64 // the higher one is newer
}

func (h half) head() (x head, err error) {
	b := make([]byte, 512)
	if _, err := h.ReadAt(b, 0); err != nil {
		return x, err
	}
	if string(b[:8]) != packHead {
		return x, ErrNoPackage
	}
	x = head{int64(binary.BigEndian.Uint64(b[8:])), b[16:48], binary.BigEndian.Uint64(b[48:])}
	if x.size <= 0 || x.size > h.size-packStart {
		return x, errDamaged
	}
	return x, nil
}

var errDamaged = errors.New("the package on the stick is damaged. Install it again")

// PutPackage writes size bytes from r, and reads them again.
func PutPackage(all Place, r io.Reader, size int64) error {
	hs := halves(all)
	p, turn := hs[0], uint64(1)
	if a, e1 := hs[0].head(); e1 == nil {
		p, turn = hs[1], a.turn+1
		if b, e2 := hs[1].head(); e2 == nil && b.turn > a.turn {
			p, turn = hs[0], b.turn+1
		}
	} else if b, e2 := hs[1].head(); e2 == nil {
		turn = b.turn + 1
	}
	if size <= 0 || size > p.Size()-packStart {
		return fmt.Errorf("the boot stick has room for a package of %d MB, and this one has %d MB", (p.Size()-packStart)>>20, size>>20+1)
	}
	if err := wipe(p); err != nil {
		return err
	}
	h := sha256.New()
	buf := make([]byte, 1<<20)
	for at := int64(0); at < size; {
		n := int(min(int64(len(buf)), size-at))
		if _, err := io.ReadFull(r, buf[:n]); err != nil {
			return err
		}
		h.Write(buf[:n])
		full := (n + 511) / 512 * 512
		clear(buf[n:full])
		if _, err := p.WriteAt(buf[:full], packStart+at); err != nil {
			return err
		}
		at += int64(n)
	}
	if err := p.Sync(); err != nil {
		return err
	}
	again := sha256.New()
	if err := packBody(p, again, size); err != nil {
		return err
	}
	if !bytes.Equal(h.Sum(nil), again.Sum(nil)) {
		return errors.New("the stick didn't keep the package. Replace it soon")
	}
	b := make([]byte, 512)
	copy(b, packHead)
	binary.BigEndian.PutUint64(b[8:], uint64(size))
	copy(b[16:], h.Sum(nil))
	binary.BigEndian.PutUint64(b[48:], turn)
	if _, err := p.WriteAt(b, 0); err != nil {
		return err
	}
	return p.Sync()
}

func packBody(p Place, w io.Writer, size int64) error {
	buf := make([]byte, 1<<20)
	for at := int64(0); at < size; {
		n := int(min(int64(len(buf)), size-at))
		if _, err := p.ReadAt(buf[:n], packStart+at); err != nil {
			return err
		}
		if _, err := w.Write(buf[:n]); err != nil {
			return err
		}
		at += int64(n)
	}
	return nil
}

// GetPackage reads what is there, the older one if the newer one is damaged. fresh is called
// before each, and gives where it goes. What arrived there only counts if there was no error.
func GetPackage(all Place, fresh func() (io.Writer, error)) error {
	type one struct {
		half
		head
	}
	var l []one
	bad := ErrNoPackage
	for _, h := range halves(all) {
		x, err := h.head()
		if err == nil {
			l = append(l, one{h, x})
		} else if !errors.Is(err, ErrNoPackage) {
			bad = err
		}
	}
	if len(l) == 2 && l[1].turn > l[0].turn {
		l[0], l[1] = l[1], l[0]
	}
	for _, x := range l {
		w, err := fresh()
		if err != nil {
			return err
		}
		h := sha256.New()
		if err := packBody(x.half, io.MultiWriter(w, h), x.head.size); err != nil {
			bad = err
		} else if !bytes.Equal(h.Sum(nil), x.sum) {
			bad = errDamaged
		} else {
			return nil
		}
	}
	return bad
}

// WipePackage forgets what is there.
func WipePackage(p Place) error {
	hs := halves(p)
	return errors.Join(wipe(hs[0]), wipe(hs[1]))
}

func wipe(p Place) error {
	if _, err := p.WriteAt(make([]byte, 512), 0); err != nil {
		return err
	}
	return p.Sync()
}
