// Package stick reads and writes the ArkNAS boot stick without mounting it.
//
// Files that change while the server runs are created once, at a fixed size, when
// the stick is made. Writing over their contents in place leaves the stick's file
// table untouched, so pulling the stick or losing power can't damage it.
package stick

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strings"
)

// Extent is where a file's bytes sit, counted from the start of the partition.
type Extent struct{ Offset, Size int64 }

type fat struct {
	r                   io.ReaderAt
	sector, cluster     int64 // bytes
	fatStart, dataStart int64
	root, clusters      uint32
	part                []byte // of the file table, as read last
	partAt              int64
}

const maxChain = 1 << 20

func openFAT(r io.ReaderAt) (*fat, error) {
	b := make([]byte, 512)
	if _, err := r.ReadAt(b, 0); err != nil {
		return nil, err
	}
	le := binary.LittleEndian
	if b[510] != 0x55 || b[511] != 0xaa || string(b[82:87]) != "FAT32" {
		return nil, errors.New("not a FAT32 partition")
	}
	f := &fat{r: r, sector: int64(le.Uint16(b[11:]))}
	per := int64(b[13])
	if (f.sector != 512 && f.sector != 4096) || per == 0 || per&(per-1) != 0 {
		return nil, errors.New("damaged FAT32 header")
	}
	reserved, fats, size := int64(le.Uint16(b[14:])), int64(b[16]), int64(le.Uint32(b[36:]))
	total := int64(le.Uint32(b[32:]))
	f.cluster, f.fatStart = per*f.sector, reserved*f.sector
	f.dataStart = (reserved + fats*size) * f.sector
	f.root = le.Uint32(b[44:])
	n := (total - reserved - fats*size) / per
	if fats == 0 || size == 0 || n <= 0 || n > size*f.sector/4 {
		return nil, errors.New("damaged FAT32 header")
	}
	f.clusters = uint32(n)
	return f, nil
}

func (f *fat) next(c uint32) (uint32, error) {
	// A long file has many entries next to each other.
	at := f.fatStart + int64(c)*4
	if f.part == nil || at < f.partAt || at+4 > f.partAt+int64(len(f.part)) {
		b := make([]byte, 4096)
		from := at / int64(len(b)) * int64(len(b))
		if _, err := f.r.ReadAt(b, from); err != nil {
			var one [4]byte
			if _, err := f.r.ReadAt(one[:], at); err != nil {
				return 0, err
			}
			return binary.LittleEndian.Uint32(one[:]) & 0x0fffffff, nil
		}
		f.part, f.partAt = b, from
	}
	return binary.LittleEndian.Uint32(f.part[at-f.partAt:]) & 0x0fffffff, nil
}

func (f *fat) valid(c uint32) bool   { return c >= 2 && c < f.clusters+2 }
func (f *fat) offset(c uint32) int64 { return f.dataStart + int64(c-2)*f.cluster }

type entry struct {
	dir   bool
	start uint32
	size  int64
}

func (f *fat) find(dir uint32, name string) (entry, error) {
	var long string
	buf := make([]byte, f.cluster)
	for n := 0; f.valid(dir) && n < 4096; n++ {
		if _, err := f.r.ReadAt(buf, f.offset(dir)); err != nil {
			return entry{}, err
		}
		for i := 0; i < len(buf); i += 32 {
			e := buf[i : i+32]
			switch {
			case e[0] == 0:
				return entry{}, fmt.Errorf("%s: not found", name)
			case e[0] == 0xe5:
				long = ""
				continue
			case e[11] == 0x0f: // part of a long name; parts come last first
				var p []rune
				for _, r := range [][2]int{{1, 11}, {14, 26}, {28, 32}} {
					for j := r[0]; j < r[1]; j += 2 {
						if c := binary.LittleEndian.Uint16(e[j:]); c != 0 && c != 0xffff {
							p = append(p, rune(c))
						}
					}
				}
				long = string(p) + long
				continue
			}
			short := strings.TrimRight(string(e[:8]), " ")
			if x := strings.TrimRight(string(e[8:11]), " "); x != "" {
				short += "." + x
			}
			if e[11]&0x08 == 0 && (strings.EqualFold(short, name) || strings.EqualFold(long, name)) {
				le := binary.LittleEndian
				return entry{e[11]&0x10 != 0, uint32(le.Uint16(e[20:]))<<16 | uint32(le.Uint16(e[26:])), int64(le.Uint32(e[28:]))}, nil
			}
			long = ""
		}
		var err error
		if dir, err = f.next(dir); err != nil {
			return entry{}, err
		}
	}
	return entry{}, fmt.Errorf("%s: not found", name)
}

// Locate finds a file and checks that it is stored in one unbroken piece.
func Locate(r io.ReaderAt, path string) (Extent, error) {
	f, err := openFAT(r)
	if err != nil {
		return Extent{}, err
	}
	e := entry{dir: true, start: f.root}
	for _, p := range strings.Split(strings.Trim(path, "/"), "/") {
		if !e.dir {
			return Extent{}, fmt.Errorf("%s: not found", path)
		}
		if e, err = f.find(e.start, p); err != nil {
			return Extent{}, err
		}
	}
	if e.dir || e.size == 0 {
		return Extent{}, fmt.Errorf("%s: not a file with contents", path)
	}
	need := (e.size + f.cluster - 1) / f.cluster
	if need > maxChain {
		return Extent{}, fmt.Errorf("%s: too large", path)
	}
	c := e.start
	for i := int64(0); i < need; i++ {
		if !f.valid(c) {
			return Extent{}, fmt.Errorf("%s: damaged file table", path)
		}
		n, err := f.next(c)
		if err != nil {
			return Extent{}, err
		}
		if i < need-1 && n != c+1 {
			return Extent{}, fmt.Errorf("%s: stored in several pieces", path)
		}
		c = n
	}
	return Extent{f.offset(e.start), e.size}, nil
}

// ReadFile reads a whole file of at most n bytes from any FAT32 filesystem, also one stored
// in several pieces. Nothing is mounted, so nothing is written.
func ReadFile(r io.ReaderAt, path string, n int64) ([]byte, error) {
	f, e, err := lookup(r, path)
	if err != nil {
		return nil, err
	}
	if e.size > n {
		return nil, fmt.Errorf("%s: too large", path)
	}
	out := make([]byte, 0, e.size)
	for c := e.start; int64(len(out)) < e.size; {
		if !f.valid(c) {
			return nil, fmt.Errorf("%s: damaged file table", path)
		}
		b := make([]byte, min(f.cluster, e.size-int64(len(out))))
		if _, err := r.ReadAt(b, f.offset(c)); err != nil {
			return nil, err
		}
		out = append(out, b...)
		if c, err = f.next(c); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Peek reads the beginning of a file, at most one cluster and n bytes, from any FAT32
// filesystem. It's for telling what a stick is, such as another system's version.
func Peek(r io.ReaderAt, path string, n int) ([]byte, error) {
	f, e, err := lookup(r, path)
	if err != nil {
		return nil, err
	}
	b := make([]byte, min(int64(n), e.size, f.cluster))
	if _, err := r.ReadAt(b, f.offset(e.start)); err != nil {
		return nil, err
	}
	return b, nil
}

func lookup(r io.ReaderAt, path string) (*fat, entry, error) {
	f, err := openFAT(r)
	if err != nil {
		return nil, entry{}, err
	}
	e := entry{dir: true, start: f.root}
	for _, p := range strings.Split(strings.Trim(path, "/"), "/") {
		if !e.dir {
			return nil, e, fmt.Errorf("%s: not found", path)
		}
		if e, err = f.find(e.start, p); err != nil {
			return nil, e, err
		}
	}
	if e.dir || !f.valid(e.start) {
		return nil, e, fmt.Errorf("%s: not a file with contents", path)
	}
	return f, e, nil
}

// Space is what a FAT32 filesystem says about itself.
type Space struct {
	Size  int64 `json:"size"`
	Free  int64 `json:"free"`
	Dirty bool  `json:"dirty,omitempty"` // it wasn't closed properly, as after pulling the stick while it was written
}

// Look counts the free room of a FAT32 filesystem, and whether it was left in order.
func Look(r io.ReaderAt) (Space, error) {
	f, err := openFAT(r)
	if err != nil {
		return Space{}, err
	}
	var boot [66]byte
	if _, err := r.ReadAt(boot[:], 0); err != nil {
		return Space{}, err
	}
	s := Space{Size: int64(f.clusters) * f.cluster, Dirty: boot[65]&1 != 0}
	b := make([]byte, (int64(f.clusters)+2)*4)
	if _, err := r.ReadAt(b, f.fatStart); err != nil {
		return s, err
	}
	if binary.LittleEndian.Uint32(b[4:])&0x08000000 == 0 {
		s.Dirty = true
	}
	for i := 2; i < len(b)/4; i++ {
		if binary.LittleEndian.Uint32(b[i*4:])&0x0fffffff == 0 {
			s.Free += f.cluster
		}
	}
	return s, nil
}

// Clean takes away the flags that say that the filesystem wasn't closed: Linux's in the boot
// sector and its backup, and Windows' in each file table. Only call it when nothing has it
// open, and fsck found nothing else (Damage). It says whether something was changed.
func Clean(rw interface {
	io.ReaderAt
	io.WriterAt
}) (bool, error) {
	f, err := openFAT(rw)
	if err != nil {
		return false, err
	}
	le := binary.LittleEndian
	b := make([]byte, 512)
	if _, err := rw.ReadAt(b, 0); err != nil {
		return false, err
	}
	changed := false
	clear := func(at int64) error {
		var one [1]byte
		if _, err := rw.ReadAt(one[:], at); err != nil {
			return err
		}
		if one[0]&1 == 0 {
			return nil
		}
		one[0] &^= 1
		changed = true
		_, err := rw.WriteAt(one[:], at)
		return err
	}
	if err := clear(65); err != nil {
		return changed, err
	}
	if backup := int64(le.Uint16(b[50:])); backup > 0 && backup*f.sector < f.fatStart {
		if err := clear(backup*f.sector + 65); err != nil {
			return changed, err
		}
	}
	fats, size := int64(b[16]), int64(le.Uint32(b[36:]))*f.sector
	for i := range fats {
		at := f.fatStart + i*size + 4
		var v [4]byte
		if _, err := rw.ReadAt(v[:], at); err != nil {
			return changed, err
		}
		if x := le.Uint32(v[:]); x&0x08000000 == 0 {
			le.PutUint32(v[:], x|0x08000000)
			if _, err := rw.WriteAt(v[:], at); err != nil {
				return changed, err
			}
			changed = true
		}
	}
	return changed, nil
}
