// Package parity checks, by reading only, that the disks really do line up as
// the array file says. If sizes or offsets were wrong, the sums would not match.
package parity

import (
	"fmt"
	"io"
	"math/rand"
	"sort"
)

// Column is one disk's data area. Index is the data slot minus one; parity
// columns don't use it.
type Column struct {
	Name  string
	Index int
	Bytes int64
	R     io.ReaderAt
}

type Result struct {
	Samples     int
	Informative int // samples where at least one disk held data
	PBad, QBad  int
	HasP, HasQ  bool
	FirstBad    int64
	TailSamples int // samples at a disk's very end
	TailInform  int
}

// mul2 doubles each byte in the GF(2^8) field RAID 6 uses.
var mul2 = func() (t [256]byte) {
	for i := range t {
		t[i] = byte(i << 1)
		if i&0x80 != 0 {
			t[i] ^= 0x1d
		}
	}
	return
}()

// Compute returns both parities for equal-length blocks, indexed by data slot
// minus one. A nil block counts as zeros.
func Compute(data [][]byte, n int) (p, q []byte) {
	p, q = make([]byte, n), make([]byte, n)
	for z := len(data) - 1; z >= 0; z-- {
		for i := range q {
			q[i] = mul2[q[i]]
		}
		if data[z] == nil {
			continue
		}
		for i, b := range data[z] {
			p[i] ^= b
			q[i] ^= b
		}
	}
	return
}

// Offsets picks positions to check: the start, an even spread, random places,
// and the last and first blocks either side of every disk's end.
func Offsets(cols []Column, parityBytes int64, count int, block int64) (list []int64, tail map[int64]bool) {
	set := map[int64]bool{}
	tail = map[int64]bool{}
	add := func(o int64) bool {
		o = o / block * block
		if o < 0 || o >= parityBytes {
			return false
		}
		set[o] = true
		return true
	}
	for i := int64(0); i < 16; i++ {
		add(i * block)
	}
	for _, c := range cols {
		for i := int64(1); i <= 4; i++ {
			if o := c.Bytes - i*block; add(o) {
				tail[o/block*block] = true
			}
			add(c.Bytes + (i-1)*block)
		}
	}
	rnd := rand.New(rand.NewSource(1))
	blocks := parityBytes / block
	for i := 0; i < count/2 && blocks > 0; i++ {
		add(int64(i) * (blocks / int64(max(count/2, 1))) * block)
		add(rnd.Int63n(blocks) * block)
	}
	for o := range set {
		list = append(list, o)
	}
	sort.Slice(list, func(i, j int) bool { return list[i] < list[j] })
	return
}

func readCol(c *Column, buf []byte, off int64) error {
	clear(buf)
	if off >= c.Bytes {
		return nil
	}
	n := min(int64(len(buf)), c.Bytes-off)
	m, err := c.R.ReadAt(buf[:n], off)
	if int64(m) == n {
		return nil
	}
	return fmt.Errorf("could not read %s at %d: %w", c.Name, off, err)
}

func zero(b []byte) bool {
	for _, x := range b {
		if x != 0 {
			return false
		}
	}
	return true
}

// Check samples the array. p or q may be nil. Offsets are visited in order so
// hard disks don't seek back and forth.
func Check(data []Column, p, q *Column, count int, block int64, progress func(done, total int)) (Result, error) {
	r := Result{HasP: p != nil, HasQ: q != nil, FirstBad: -1}
	var size int64
	for _, c := range []*Column{p, q} {
		if c != nil && (size == 0 || c.Bytes < size) {
			size = c.Bytes
		}
	}
	if size == 0 || len(data) == 0 {
		return r, fmt.Errorf("nothing to check")
	}
	width := 0
	for _, c := range data {
		width = max(width, c.Index+1)
		if c.Bytes > size {
			return r, fmt.Errorf("%s is larger than parity", c.Name)
		}
	}
	all := append([]Column(nil), data...)
	offs, tail := Offsets(all, size, count, block)
	bufs := make([][]byte, width)
	store := make([][]byte, len(data))
	for i := range store {
		store[i] = make([]byte, block)
		bufs[data[i].Index] = store[i]
	}
	have := make([]byte, block)
	for i, off := range offs {
		if progress != nil {
			progress(i, len(offs))
		}
		n := min(block, size-off)
		info := false
		for j := range data {
			if err := readCol(&data[j], store[j], off); err != nil {
				return r, err
			}
			info = info || !zero(store[j])
		}
		wp, wq := Compute(bufs, int(block))
		bad := false
		for _, x := range []struct {
			c    *Column
			want []byte
			n    *int
		}{{p, wp, &r.PBad}, {q, wq, &r.QBad}} {
			if x.c == nil {
				continue
			}
			if err := readCol(x.c, have, off); err != nil {
				return r, err
			}
			info = info || !zero(have[:n])
			if string(have[:n]) != string(x.want[:n]) {
				*x.n++
				bad = true
			}
		}
		if bad && r.FirstBad < 0 {
			r.FirstBad = off
		}
		r.Samples++
		if info {
			r.Informative++
		}
		if tail[off] {
			r.TailSamples++
			if info {
				r.TailInform++
			}
		}
	}
	return r, nil
}

type Verdict int

const (
	Proven Verdict = iota // everything sampled agrees
	Stale                 // isolated differences: right layout, parity out of date
	Wrong                 // widespread differences: wrong layout
	TooFew                // the disks are nearly empty, so agreement proves little
)

// Judge turns counts into a verdict. Wrong sizes or offsets break most samples
// that hold data, while an unclean shutdown breaks only a few.
func (r Result) Judge() (Verdict, string) {
	frac := func(n int) float64 { return float64(n) / float64(max(r.Informative, 1)) }
	switch {
	case r.PBad > 0 || r.QBad > 0:
		pf, qf := frac(r.PBad), frac(r.QBad)
		if pf < 0.02 && qf < 0.02 && r.Informative >= 100 {
			return Stale, fmt.Sprintf("%d of %d samples differ. The disks line up, but parity is out of date in places.", max(r.PBad, r.QBad), r.Samples)
		}
		if r.HasP && r.PBad == 0 {
			return Wrong, "First parity agrees but second parity doesn't. The disks are probably in a different order than the array file says."
		}
		return Wrong, fmt.Sprintf("%d of %d samples with data don't match parity. The layout is not what the array file says.", max(r.PBad, r.QBad), r.Informative)
	case r.Informative < 20:
		return TooFew, "The sampled areas are almost empty, so matching parity proves little."
	}
	return Proven, fmt.Sprintf("All %d samples match, %d of them with data.", r.Samples, r.Informative)
}
