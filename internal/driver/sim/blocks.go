package sim

import (
	"bytes"
	"sync"
	"syscall"

	"arrayinspect/internal/driver"
)

// Disk is a disk kept in memory. Blocks never written read as zeros.
type Disk struct {
	mu   sync.Mutex
	b    map[int64][]byte
	size int64
	// Bad may be set in tests: where it says so, a block can't be read or written.
	Bad func(block int64, write bool) bool
}

func NewDisk(bytes int64) *Disk { return &Disk{b: map[int64][]byte{}, size: bytes} }

func (d *Disk) Size() int64 { return d.size }

func (d *Disk) each(p []byte, off int64, write bool, f func(part []byte, n, at int64)) (int, error) {
	if off < 0 || off+int64(len(p)) > d.size {
		return 0, syscall.EIO
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for done := int64(0); done < int64(len(p)); {
		n, at := (off+done)/block, (off+done)%block
		if d.Bad != nil && d.Bad(n, write) {
			return int(done), syscall.EIO
		}
		l := min(block-at, int64(len(p))-done)
		f(p[done:done+l], n, at)
		done += l
	}
	return len(p), nil
}

func (d *Disk) ReadAt(p []byte, off int64) (int, error) {
	return d.each(p, off, false, func(part []byte, n, at int64) {
		clear(part)
		if b := d.b[n]; b != nil {
			copy(part, b[at:])
		}
	})
}

func (d *Disk) WriteAt(p []byte, off int64) (int, error) {
	return d.each(p, off, true, func(part []byte, n, at int64) {
		if d.b[n] == nil {
			if len(bytes.Trim(part, "\x00")) == 0 {
				return
			}
			d.b[n] = make([]byte, block)
		}
		copy(d.b[n][at:], part)
	})
}

// cell is one disk's share of a 4 KB row across the array.
type cell struct {
	slot     int
	trusted  bool // its contents may be used
	writable bool // a working disk that reaches this far
	data     []byte
	read     bool
}

// row is the same 4 KB position on every disk. Data slots come first, in order,
// then both parities.
type row struct {
	s    *Sim
	n    int64
	c    []cell
	p, q int
}

func (s *Sim) row(n int64) *row {
	w := int(s.sb.NumDisks) - 2
	r := &row{s: s, n: n, c: make([]cell, w+2), p: w, q: w + 1}
	for i := range r.c {
		c := &r.c[i]
		c.slot = i + 1
		if i == r.p {
			c.slot = driver.SlotP
		} else if i == r.q {
			c.slot = driver.SlotQ
		}
		d := s.sb.Disks[c.slot]
		c.trusted = d.State&valid != 0 || d.State&active == 0 // an empty slot is all zeros
		c.writable = d.State&enabled != 0 && uint64(n*4) < d.SizeKB
		if d.State&active == 0 {
			c.read = true
		}
	}
	return r
}

func (r *row) bad() (list []int) {
	for i := range r.c {
		if !r.c[i].trusted {
			list = append(list, i)
		}
	}
	return
}

func (r *row) at(m *member) int64 { return int64(m.offset)*512 + r.n*block }

// load reads the wanted cells that are trusted. It reports whether all of them
// were readable; a cell that wasn't is no longer trusted.
func (r *row) load(want func(i int) bool) bool {
	ok := true
	for i := range r.c {
		c, m := &r.c[i], &r.s.m[r.c[i].slot]
		if !c.trusted || c.read || !want(i) {
			continue
		}
		if !c.writable { // past the end of a smaller disk
			c.read = true
			continue
		}
		buf := make([]byte, block)
		m.reads++
		var err error = syscall.EIO
		if d := r.s.Disks[m.name]; d != nil {
			_, err = d.ReadAt(buf, r.at(m))
		}
		if m.failRead || err != nil {
			m.failRead = false
			m.errs++
			c.trusted, ok = false, false
			continue
		}
		c.data, c.read = buf, true
	}
	return ok
}

// store writes a cell to its disk.
func (r *row) store(i int, data []byte) {
	c, m := &r.c[i], &r.s.m[r.c[i].slot]
	c.data = data
	if !c.writable {
		return
	}
	m.writes++
	var err error = syscall.EIO
	if d := r.s.Disks[m.name]; d != nil {
		if data == nil {
			data = make([]byte, block)
		}
		_, err = d.WriteAt(data, r.at(m))
	}
	if m.failWrite || err != nil {
		m.failWrite = false
		r.s.writeFailed(c.slot)
		c.writable, c.trusted = false, false
		return
	}
	c.trusted = true
}

// spoil is called before new parity is worked out in place. A parity slot that
// isn't part of the array at all has the system's shared zeros as its memory.
func (r *row) spoil(i int) {
	if r.s.sb.Disks[r.c[i].slot].State == 0 {
		r.s.crashed = ErrSpoiled
	}
}

// writeFailed takes a disk out of use, unless that would lose data the array
// still needs: a third failure only raises the error count.
func (s *Sim) writeFailed(slot int) {
	d, m := &s.sb.Disks[slot], &s.m[slot]
	m.errs++
	switch {
	case d.State&active == 0:
		if d.State&enabled == 0 {
			return
		}
		d.State &^= enabled // a new disk that was being cleared
		s.fresh--
		s.stop = s.stop || s.fresh == 0
	case d.State&enabled == 0 || s.disabled >= 2:
		return
	case d.State&valid == 0: // a disk that was being rebuilt
		d.State &^= enabled
		m.status = driver.DiskDisabled
		s.disabled++
		s.stop = true
	case s.invalid < 2:
		d.State &^= enabled | valid
		m.status = driver.DiskDisabled
		s.disabled++
		s.invalid++
		s.stop = s.stop || s.disabled == 2
	default:
		return
	}
	s.save()
}

func (r *row) parity() (p, q []byte) {
	if r.c[r.p].trusted {
		p = r.c[r.p].data
		if p == nil {
			p = make([]byte, block)
		}
	}
	if r.c[r.q].trusted {
		q = r.c[r.q].data
		if q == nil {
			q = make([]byte, block)
		}
	}
	return
}

// solve works out the untrusted data cells from the rest. At most two cells of
// the row may be untrusted.
func (r *row) solve() [][]byte {
	data := make([][]byte, r.p)
	var lost []int
	for i := range data {
		data[i] = r.c[i].data
		if !r.c[i].trusted {
			lost = append(lost, i)
		}
	}
	p, q := r.parity()
	restore(data, p, q, lost)
	return data
}

func all(int) bool { return true }

func same(a, b []byte) bool {
	if a == nil {
		a = make([]byte, block)
	}
	return bytes.Equal(a, b)
}

// syncBlock checks, rebuilds or clears one row.
func (s *Sim) syncBlock(n int64) {
	r := s.row(n)
	if s.fresh != 0 { // clearing new disks; nothing else is touched
		for i := range r.c[:r.p] {
			if s.sb.Disks[r.c[i].slot].State&(active|enabled) == enabled {
				r.store(i, nil)
			}
		}
		return
	}
	if len(r.bad()) <= 2 {
		r.load(all)
	}
	bad := r.bad()
	if len(bad) > 2 {
		s.sb.SyncErrors++
		return
	}
	data := r.solve()
	p, q := sums(data)
	if len(bad) == 0 || len(bad) == 1 && !r.c[bad[0]].writable {
		// Compare. With a data disk absent, the first parity stands in for it.
		checkP := len(bad) == 0 || bad[0] == r.q
		checkQ := len(bad) == 0 || bad[0] != r.q
		wrongP := checkP && !same(r.c[r.p].data, p)
		wrongQ := checkQ && !same(r.c[r.q].data, q)
		if wrongP || wrongQ {
			s.sb.SyncErrors++
		}
		if wrongP && s.fix {
			r.spoil(r.p)
			r.store(r.p, p)
		}
		if wrongQ && s.fix {
			r.spoil(r.q)
			r.store(r.q, q)
		}
		return
	}
	for _, i := range bad {
		switch i {
		case r.p:
			r.store(i, p)
		case r.q:
			r.store(i, q)
		default:
			r.store(i, data[i])
		}
	}
}

// Device is the array's view of one data slot, /dev/nmdNp1.
type Device struct {
	s      *Sim
	slot   int
	closed bool
}

// Open opens a slot's device. While any is open the array can't stop.
func (s *Sim) Open(slot int) (*Device, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.running || slot < 1 || slot >= driver.SlotQ || s.device[slot] == 0 {
		return nil, syscall.ENOENT
	}
	s.open++
	return &Device{s: s, slot: slot}, nil
}

func (d *Device) Close() error {
	d.s.mu.Lock()
	defer d.s.mu.Unlock()
	if !d.closed {
		d.closed = true
		d.s.open--
	}
	return nil
}

func (d *Device) span(p []byte, off int64, f func(part []byte, n int64) error) (int, error) {
	d.s.mu.Lock()
	defer d.s.mu.Unlock()
	if d.s.crashed != nil {
		return 0, d.s.crashed
	}
	disk := d.s.sb.Disks[d.slot]
	if off%block != 0 || len(p)%block != 0 {
		return 0, syscall.EINVAL
	}
	if disk.State&active == 0 || off < 0 || off+int64(len(p)) > int64(d.s.device[d.slot])*1024 {
		return 0, syscall.EIO
	}
	for i := 0; i < len(p); i += block {
		if err := f(p[i:i+block], (off+int64(i))/block); err != nil {
			return i, err
		}
	}
	return len(p), nil
}

func (d *Device) ReadAt(p []byte, off int64) (int, error) {
	return d.span(p, off, func(part []byte, n int64) error {
		r, me := d.s.row(n), d.slot-1
		for {
			bad := r.bad()
			if len(bad) > 2 && !r.c[me].trusted {
				return syscall.EIO
			}
			want := all
			if r.c[me].trusted {
				want = func(i int) bool { return i == me }
			}
			if r.load(want) {
				break
			}
		}
		clear(part)
		if r.c[me].trusted {
			copy(part, r.c[me].data)
			return nil
		}
		// Rebuild it, and repair what can be repaired on the way.
		data := r.solve()
		p, q := sums(data)
		copy(part, data[me])
		for _, i := range r.bad() {
			switch {
			case i == r.p:
				r.store(i, p)
			case i == r.q:
				r.store(i, q)
			default:
				r.store(i, data[i])
			}
		}
		return nil
	})
}

func (d *Device) WriteAt(p []byte, off int64) (int, error) {
	return d.span(p, off, func(part []byte, n int64) error {
		r, me, fresh := d.s.row(n), d.slot-1, append([]byte(nil), part...)
		done := func() error {
			if !r.c[me].trusted && len(r.bad()) > 2 {
				return syscall.EIO // it failed, and parity can't stand in for it
			}
			return nil
		}
		for {
			bad := r.bad()
			if len(bad) > 2 && !r.c[me].trusted {
				return syscall.EIO
			}
			usable, spoiled := 0, false
			for _, i := range []int{r.p, r.q} {
				on := d.s.sb.Disks[r.c[i].slot].State&enabled != 0
				if on {
					usable++
					spoiled = spoiled || !r.c[i].trusted
				}
			}
			if usable > 0 && r.p > 1 && !d.s.rebuildMode && r.c[me].trusted && !spoiled {
				// Small change: fold the difference into each parity.
				if !r.load(func(i int) bool { return i == me || i >= r.p }) {
					continue
				}
				diff := append([]byte(nil), fresh...)
				addTo(diff, r.c[me].data, 1)
				p, q := make([]byte, block), make([]byte, block)
				copy(p, r.c[r.p].data)
				copy(q, r.c[r.q].data)
				addTo(p, diff, 1)
				addTo(q, diff, weight(me))
				r.store(me, fresh)
				r.store(r.p, p)
				r.store(r.q, q)
				return done()
			}
			if usable == 0 || len(bad) > 2 {
				r.store(me, fresh) // there's no parity that could be kept right
				return done()
			}
			// Work out the parity from all the data.
			lostData := false
			for _, i := range bad {
				lostData = lostData || i < r.p && i != me
			}
			if !r.load(func(i int) bool {
				if lostData || len(bad) == 2 {
					return i != r.q || len(bad) == 2
				}
				return i < r.p && i != me
			}) {
				continue
			}
			data := r.solve()
			// The missing blocks are known now, so if this write fails it doesn't
			// count as one failure too many. The driver reports success, although
			// the new data exists only as parity.
			for i := range r.c[:r.p] {
				r.c[i].trusted = true
			}
			data[me] = fresh
			p, q := sums(data)
			r.spoil(r.p)
			r.spoil(r.q)
			if d.s.crashed != nil {
				return d.s.crashed
			}
			r.store(me, fresh)
			r.store(r.p, p)
			r.store(r.q, q)
			return done()
		}
	})
}
