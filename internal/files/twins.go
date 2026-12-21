package files

import (
	"cmp"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

const (
	twinsSeen = 3_000_000 // files that are looked at, at most
	twinsMost = 5000      // groups that are kept
	twinsHead = 64 << 10  // what is compared first
)

type twinFile struct {
	in       string
	dev, ino uint64
	time     time.Time
}

// twins finds files with the same content: first by their size, then by how they begin, and
// at last by all of it. A file with several names is one file.
func (r *run) twins() error {
	sizes := map[int64][]twinFile{}
	seen := 0
	var look func(d *os.File, name, in string) error
	look = func(d *os.File, name, in string) error {
		if err := r.over(); err != nil {
			return err
		}
		if strings.HasPrefix(name, ".arknas") {
			return nil
		}
		s, err := lstat(d, name)
		if err != nil {
			return nil
		}
		switch s.kind() {
		case "folder":
			f, err := at(int(d.Fd()), name, unix.O_RDONLY|unix.O_DIRECTORY)
			if err != nil {
				return r.bad(in, err)
			}
			defer f.Close()
			r.note(func(j *Job) { j.Now = in })
			return each(f, func(n string) error { return look(f, n, in+"/"+n) })
		case "file":
			if seen++; seen > twinsSeen {
				return errors.New("there are too many files. Choose fewer folders")
			}
			if s.Size >= r.j.least {
				sizes[s.Size] = append(sizes[s.Size], twinFile{in, uint64(s.Dev), uint64(s.Ino), s.Time})
			}
			if seen%500 == 0 {
				r.note(func(j *Job) { j.Files = int64(seen) })
			}
		}
		return nil
	}
	for _, in := range r.j.From {
		d, err := r.parent(in)
		if err != nil {
			if err := r.bad(in, err); err != nil {
				return err
			}
			continue
		}
		err = look(d, path.Base(in), in)
		d.Close()
		if err != nil {
			return err
		}
	}
	// Only sizes that more than one file has are of interest.
	type group struct {
		size  int64
		files []twinFile
	}
	var groups []group
	var all, n int64
	for size, l := range sizes {
		l = slices.CompactFunc(slices.SortedFunc(slices.Values(l), func(a, b twinFile) int {
			return cmp.Or(cmp.Compare(a.dev, b.dev), cmp.Compare(a.ino, b.ino), strings.Compare(a.in, b.in))
		}), func(a, b twinFile) bool { return a.dev == b.dev && a.ino == b.ino })
		if len(l) > 1 {
			groups = append(groups, group{size, l})
			all += size * int64(len(l))
			n += int64(len(l))
		}
	}
	sizes = nil
	r.note(func(j *Job) { j.Files, j.All, j.AllBytes, j.Bytes, j.Now = 0, n, all, 0, "" })
	var found []Twin
	for _, g := range groups {
		some := [][]twinFile{g.files}
		if g.size > twinsHead { // how they begin, before all of it is read
			var next [][]twinFile
			for _, l := range some {
				next = append(next, r.alike(l, twinsHead, true)...)
			}
			some = next
		}
		for _, l := range some {
			for _, same := range r.alike(l, g.size, false) {
				t := Twin{Bytes: g.size}
				slices.SortFunc(same, func(a, b twinFile) int { return strings.Compare(a.in, b.in) })
				for _, f := range same {
					t.Paths, t.Times = append(t.Paths, path.Join(r.m.Root, f.in)), append(t.Times, f.time.UTC())
				}
				found = append(found, t)
			}
		}
		if err := r.over(); err != nil {
			return err
		}
		r.note(func(j *Job) { j.Files += int64(len(g.files)) })
	}
	slices.SortFunc(found, func(a, b Twin) int {
		return cmp.Or(cmp.Compare(b.Bytes*int64(len(b.Paths)-1), a.Bytes*int64(len(a.Paths)-1)), strings.Compare(a.Paths[0], b.Paths[0]))
	})
	r.note(func(j *Job) {
		j.Files, j.Bytes, j.Twins = j.All, j.AllBytes, found[:min(len(found), twinsMost)]
	})
	return nil
}

// alike splits files by the first bytes of their content. Groups of one are left out.
func (r *run) alike(l []twinFile, n int64, head bool) [][]twinFile {
	by := map[[32]byte][]twinFile{}
	var order [][32]byte
	for _, f := range l {
		if r.over() != nil {
			return nil
		}
		x, err := r.m.get(f.in, unix.O_RDONLY|unix.O_NONBLOCK)
		if err != nil {
			r.bad(f.in, err)
			continue
		}
		h := sha256.New()
		got, err := io.Copy(h, io.LimitReader(&counted{File{File: x, ctx: r.ctx}, r, head}, n))
		x.Close()
		if err != nil || got != n {
			if err == nil {
				err = errors.New("it changed meanwhile")
			}
			r.bad(f.in, err)
			continue
		}
		k := [32]byte(h.Sum(nil))
		if by[k] == nil {
			order = append(order, k)
		}
		by[k] = append(by[k], f)
	}
	var out [][]twinFile
	for _, k := range order {
		if len(by[k]) > 1 {
			out = append(out, by[k])
		}
	}
	return out
}

// counted reads, and adds what was read to the progress unless it's only the beginning.
type counted struct {
	File
	r    *run
	head bool
}

func (c *counted) Read(b []byte) (int, error) {
	n, err := c.File.Read(b)
	if !c.head && n > 0 {
		c.r.note(func(j *Job) { j.Bytes += int64(n) })
	}
	return n, err
}
