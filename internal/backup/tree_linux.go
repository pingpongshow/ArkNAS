package backup

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"hash/fnv"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"arrayinspect/internal/mover"
)

// Copying makes a version. Nothing in the source is ever changed.
type Copying struct {
	Dir     string // the job's folder at the destination
	Prev    string // the version before, if there is one
	Units   []Unit
	Leave   []string
	Avoid   []string // folders that are never part of it, such as the destination itself
	Damaged []string // files of the version before that must not be used again
	// Skip leaves out more, by its path in the unit, as another part of ArkNAS says it.
	Skip func(rel string, dir bool) bool
	Step func(Step)
	// Full is asked to make room. It says whether it did.
	Full func() bool

	ctx     context.Context
	v       *Version
	s       Step
	told    time.Time
	prev    time.Time // when the version before began
	linked  bool      // it has files with several names
	avoid   map[[2]uint64]bool
	damaged map[string]bool
	names   map[[2]uint64]string // of files with several names: the first one's copy
	taken   map[uint64][2]uint64 // which file of the source a file of the version before was used for
	waiting []late
	weight  int64
	flushed time.Time
	list    *bufio.Writer
	buf     []byte
	now     *Unit
	before  map[string]int64 // files of each unit in the version before
}

// late is a copy that is complete, but not yet safe on its drive. Only when it is, it gets its
// time. So a copy with the right time can be trusted, also after a power cut.
type late struct {
	path string
	was  *syscall.Stat_t
}

type folder struct {
	from, to string
	was      *syscall.Stat_t
}

// errTarget is a fault at the destination, which ends the run. Faults in the source are noted.
type errTarget struct{ error }

func (e errTarget) Unwrap() error { return e.error }

func target(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT) {
		return ErrFull
	}
	return errTarget{err}
}

// Make copies everything into .inprogress, or goes on with it there, and gives it its name at
// the end.
func (c *Copying) Make(ctx context.Context, name string, now func() time.Time) (*Version, error) {
	c.ctx, c.buf, c.flushed = ctx, make([]byte, 1<<20), now()
	c.names, c.taken, c.avoid, c.damaged = map[[2]uint64]string{}, map[uint64][2]uint64{}, map[[2]uint64]bool{}, map[string]bool{}
	for _, d := range append([]string{c.Dir}, c.Avoid...) {
		if s, err := os.Stat(d); err == nil {
			t := s.Sys().(*syscall.Stat_t)
			c.avoid[[2]uint64{uint64(t.Dev), t.Ino}] = true
		}
	}
	for _, d := range c.Damaged {
		c.damaged[d] = true
	}
	if c.Prev != "" {
		p, err := ReadVersion(filepath.Join(c.Dir, c.Prev))
		if err != nil {
			return nil, target(err)
		}
		c.prev, c.linked = p.Began, p.Links || p.Began.IsZero()
		for _, d := range p.Damaged {
			c.damaged[d] = true
		}
		c.before = map[string]int64{}
		for _, u := range p.Units {
			c.before[u.Name] = u.Files
		}
	}
	at := filepath.Join(c.Dir, working)
	if err := os.Mkdir(at, 0o700); err != nil && !os.IsExist(err) {
		return nil, target(err)
	}
	// A run that goes on has begun when the first part did: what changed since then is new.
	c.v = &Version{Name: name, Began: now().UTC()}
	if b, err := os.ReadFile(filepath.Join(at, infoFile)); err == nil {
		var was Version
		if json.Unmarshal(b, &was) == nil && !was.Began.IsZero() && was.Began.Before(c.v.Began) {
			c.v.Began = was.Began
		}
	}
	for _, u := range c.Units {
		c.v.Units = append(c.v.Units, Unit{Name: u.Name, Of: u.Of, From: u.Of, Flat: u.Flat})
	}
	if err := writeInfo(at, c.v); err != nil {
		return nil, target(err)
	}
	if err := c.clean(at); err != nil {
		return nil, target(err)
	}
	f, err := os.OpenFile(filepath.Join(at, listFile), os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, target(err)
	}
	defer f.Close()
	z := gzip.NewWriter(f)
	c.list = bufio.NewWriterSize(z, 64<<10)
	var dirs []folder
	for i, u := range c.Units {
		c.now = &c.v.Units[i]
		if err := c.unit(u, at, &dirs); err != nil {
			if e := c.settle(); e != nil && !errors.As(err, new(errTarget)) && !errors.Is(err, ErrFull) {
				return nil, e
			}
			return nil, err
		}
	}
	if err := c.settle(); err != nil {
		return nil, err
	}
	for _, d := range slices.Backward(dirs) { // the inner ones first, because each change sets the outer one's time
		if err := errors.Join(mover.Attributes(d.from, d.to, d.was), mover.Times(d.to, d.was)); err != nil && !errors.Is(err, syscall.ENOENT) {
			return nil, target(fmt.Errorf("%s: %w", d.to, err))
		}
	}
	for i := range c.v.Units {
		u := &c.v.Units[i]
		if n := c.before[u.Name]; n > 0 {
			u.Gone = max(0, n-(u.Files-u.fresh))
		}
	}
	c.v.Ended = now().UTC()
	if err := errors.Join(c.list.Flush(), z.Close(), f.Sync(), writeInfo(at, c.v), mover.Flush(at)); err != nil {
		return nil, target(err)
	}
	if err := ctx.Err(); err != nil {
		return nil, context.Cause(ctx)
	}
	trace("named")
	if err := os.Rename(at, filepath.Join(c.Dir, name)); err != nil {
		return nil, target(err)
	}
	// The name is only a help for people.
	latest := filepath.Join(c.Dir, "latest")
	if s, err := os.Lstat(latest); err != nil || s.Mode()&os.ModeSymlink != 0 {
		os.Remove(latest + ".new")
		if os.Symlink(name, latest+".new") == nil {
			os.Rename(latest+".new", latest)
		}
	}
	return c.v, target(mover.Flush(c.Dir))
}

// trace lets the tests end it at certain points.
var trace = func(string) {}

// clean removes units from an unfinished version that aren't part of it any more.
func (c *Copying) clean(at string) error {
	keep := map[string]bool{}
	for _, u := range c.Units {
		for p := u.Name; p != "."; p = filepath.Dir(p) {
			keep[p] = true
		}
	}
	var in func(rel string) error
	in = func(rel string) error {
		es, err := os.ReadDir(filepath.Join(at, rel))
		if err != nil {
			return err
		}
		for _, e := range es {
			p := filepath.Join(rel, e.Name())
			whole := slices.ContainsFunc(c.Units, func(u Unit) bool { return u.Name == p })
			if rel == "" && (p == infoFile || p == listFile) || whole {
				continue
			}
			if keep[p] && e.IsDir() {
				if err := in(p); err != nil {
					return err
				}
			} else if !slices.ContainsFunc(c.Units, func(u Unit) bool { return u.Flat && u.Name == rel }) {
				if err := os.RemoveAll(filepath.Join(at, p)); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return in("")
}

func (c *Copying) unit(u Unit, at string, dirs *[]folder) error {
	s, err := mover.Stat(u.From)
	if err != nil {
		return fmt.Errorf("%s can't be read: %w", u.Of, plain(err))
	}
	to := filepath.Join(at, u.Name)
	if mover.Kind(s) != syscall.S_IFDIR {
		return fmt.Errorf("%s isn't a folder", u.Of)
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return target(err)
	}
	return c.walk(u, u.From, to, "", s, dirs)
}

// walk copies one folder. rel is its path in the unit.
func (c *Copying) walk(u Unit, from, to, rel string, was *syscall.Stat_t, dirs *[]folder) error {
	if s, err := mover.Stat(to); err == nil && mover.Kind(s) != syscall.S_IFDIR {
		if err := os.Remove(to); err != nil {
			return target(err)
		}
	}
	if err := os.Mkdir(to, 0o700); err == nil {
	} else if !os.IsExist(err) {
		if errors.Is(err, syscall.ENOSPC) && c.room() {
			return c.walk(u, from, to, rel, was, dirs)
		}
		return target(err)
	}
	names, err := list(from)
	if errors.Is(err, syscall.ENOENT) && rel != "" {
		return target(os.RemoveAll(to))
	} else if err != nil {
		if rel == "" {
			return fmt.Errorf("%s can't be read: %w", u.Of, plain(err))
		}
		c.v.note(fmt.Sprintf("%s can't be read: %v", filepath.Join(u.Of, rel), plain(err)))
	}
	*dirs = append(*dirs, folder{from, to, was})
	// What is there from a run before, and not in the source any more.
	old, err := list(to)
	if err != nil {
		return target(err)
	}
	stay := map[string]bool{}
	var inner []string // folders come after the files, so that the list of a folder is together
	inside := map[string]*syscall.Stat_t{}
	for _, n := range names {
		p := filepath.Join(rel, n)
		src := filepath.Join(from, n)
		if w := u.Within[p]; w != "" {
			src = w
		}
		s, err := mover.Stat(src)
		if errors.Is(err, syscall.ENOENT) {
			continue // somebody removed it just now
		} else if err != nil {
			c.v.note(fmt.Sprintf("%s can't be read: %v", filepath.Join(u.Of, p), plain(err)))
			continue
		}
		dir := mover.Kind(s) == syscall.S_IFDIR
		if leaves(c.Leave, p, dir) || c.Skip != nil && c.Skip(p, dir) || dir && c.avoid[[2]uint64{uint64(s.Dev), s.Ino}] || strings.HasPrefix(n, ".arknas-") || rel == "" && n == ".zfs" {
			continue
		}
		if dir {
			if u.Flat {
				stay[n] = slices.ContainsFunc(c.Units, func(x Unit) bool {
					return x.Name == filepath.Join(u.Name, p) || strings.HasPrefix(x.Name, filepath.Join(u.Name, p)+"/")
				})
				continue
			}
			stay[n] = true
			inner = append(inner, n)
			inside[n] = s
			continue
		}
		stay[n] = true
		if err := c.file(u, src, filepath.Join(to, n), p, s); err != nil {
			return err
		}
	}
	for _, n := range old {
		if !stay[n] {
			if err := os.RemoveAll(filepath.Join(to, n)); err != nil {
				return target(err)
			}
		}
	}
	for _, n := range inner {
		p, src := filepath.Join(rel, n), filepath.Join(from, n)
		if w := u.Within[p]; w != "" {
			src = w
		}
		if err := c.walk(u, src, filepath.Join(to, n), p, inside[n], dirs); err != nil {
			return err
		}
	}
	return nil
}

func list(dir string) ([]string, error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	names, err := f.Readdirnames(-1)
	slices.Sort(names)
	return names, err
}

func (c *Copying) tell(what string, force bool) {
	if c.Step != nil && (force || time.Since(c.told) > 500*time.Millisecond) {
		c.told = time.Now()
		c.s.What = what
		c.Step(c.s)
	}
}

// file brings one file into the version: from the version before if it's the same, or from
// the source.
func (c *Copying) file(u Unit, from, to, rel string, a *syscall.Stat_t) (err error) {
	if err := c.ctx.Err(); err != nil {
		return context.Cause(c.ctx)
	}
	named := filepath.Join(u.Name, rel)
	c.tell(filepath.Join(u.Of, rel), false)
	regular := mover.Kind(a) == syscall.S_IFREG
	if mover.Kind(a) == syscall.S_IFSOCK {
		return nil // only a program that runs can make it
	}
	c.count(1, 0)
	c.s.Files++
	size := int64(0)
	if regular {
		size = a.Size
		c.count(0, size)
	}
	defer func() { c.s.Bytes += size }()
	me := [2]uint64{uint64(a.Dev), a.Ino}
	b, e := mover.Stat(to)
	if e != nil {
		b = nil
	}
	if a.Nlink > 1 {
		if first := c.names[me]; first != "" {
			c.v.Links = true
			if s, err := mover.Stat(first); err == nil && b != nil && s.Ino == b.Ino {
			} else if err := c.again(first, to); err != nil {
				return err
			}
			return c.line(named, to, regular)
		}
		c.names[me] = to
	}
	broken := b != nil && c.damaged[named] && c.Prev != ""
	if broken {
		s, err := mover.Stat(filepath.Join(c.Dir, c.Prev, named))
		broken = err == nil && s.Ino == b.Ino
	}
	var old *syscall.Stat_t
	if c.Prev != "" {
		if old, _ = mover.Stat(filepath.Join(c.Dir, c.Prev, named)); old == nil {
			c.now.fresh++
		}
	}
	if b != nil && !broken && c.same(a, b, from, to, time.Time{}) {
		if old != nil && old.Ino != b.Ino {
			c.now.Changed++
		}
		return c.line(named, to, regular) // a run before brought it
	}
	if c.Prev != "" && !c.damaged[named] {
		old := filepath.Join(c.Dir, c.Prev, named)
		if s, err := mover.Stat(old); err == nil && c.same(a, s, from, old, c.prev) {
			// Two files of the source stay two files.
			other, used := c.taken[s.Ino]
			if !c.linked || !used || other == me {
				if c.linked {
					c.taken[s.Ino] = me
				}
				err := c.again(old, to)
				if err == nil {
					return c.line(named, to, regular)
				} else if !errors.Is(err, syscall.EMLINK) { // a file can't have more names: it's copied once more
					return err
				}
			}
		}
	}
	for try := 0; ; try++ {
		if err := os.RemoveAll(to); err != nil {
			return target(err)
		}
		var bad error
		if regular {
			var same bool
			same, bad, err = c.copy(from, to, a)
			if err == nil && bad == nil && !same {
				if now, e := mover.Stat(from); e == nil && mover.Kind(now) == syscall.S_IFREG && try < 2 {
					c.count(0, now.Size-a.Size)
					a = now
					continue
				}
				c.v.note(fmt.Sprintf("%s was being changed while it was copied, so its copy may not fit together", filepath.Join(u.Of, rel)))
			}
		} else if err = mover.Single(from, to, a); errors.Is(err, syscall.ENOENT) {
			bad, err = err, nil
		}
		if errors.Is(err, ErrFull) && c.room() {
			continue
		}
		if err != nil {
			return target(err)
		}
		if bad != nil {
			os.RemoveAll(to)
			c.count(-1, 0)
			if regular {
				c.count(0, -a.Size)
			}
			if errors.Is(bad, syscall.ENOENT) {
				return nil
			}
			c.v.note(fmt.Sprintf("%s can't be read: %v", filepath.Join(u.Of, rel), plain(bad)))
			// Its last copy is better than none.
			old := filepath.Join(c.Dir, c.Prev, named)
			if c.Prev != "" && !c.damaged[named] {
				if _, err := mover.Stat(old); err == nil {
					c.count(1, 0)
					if regular {
						c.count(0, a.Size)
					}
					if err := c.again(old, to); err != nil {
						return err
					}
					return c.line(named, to, regular)
				}
			}
			return nil
		}
		break
	}
	c.v.Copied++
	if old != nil {
		c.now.Changed++
	}
	if regular {
		c.v.Moved += a.Size
		c.s.Moved += a.Size
		c.weight += a.Size
		c.waiting = append(c.waiting, late{to, a})
	}
	if err := c.line(named, to, regular); err != nil {
		return err
	}
	if c.weight > 1<<30 || len(c.waiting) >= 5000 || time.Since(c.flushed) > 20*time.Second {
		return c.settle()
	}
	return nil
}

func (c *Copying) count(files, bytes int64) {
	c.v.Files += files
	c.v.Bytes += bytes
	c.now.Files += files
	c.now.Bytes += bytes
}

// room is asked when the destination is full.
func (c *Copying) room() bool {
	if c.settle() != nil {
		return false
	}
	return c.Full != nil && c.Full()
}

// settle makes copies safe, and then gives them their times.
func (c *Copying) settle() error {
	c.flushed = time.Now()
	if len(c.waiting) == 0 {
		return nil
	}
	trace("flush")
	if err := mover.Flush(c.Dir); err != nil {
		return target(err)
	}
	trace("times")
	for _, l := range c.waiting {
		if err := mover.Times(l.path, l.was); err != nil && !errors.Is(err, syscall.ENOENT) {
			return target(err)
		}
	}
	c.waiting, c.weight = c.waiting[:0], 0
	return nil
}

func (c *Copying) again(from, to string) error {
	for {
		if err := os.RemoveAll(to); err != nil {
			return target(err)
		}
		err := mover.Again(from, to)
		if errors.Is(err, syscall.ENOSPC) && c.room() {
			continue
		}
		if errors.Is(err, syscall.EMLINK) {
			return err
		}
		return target(err)
	}
}

// same says whether a copy is still what the source has. If the source wasn't touched since
// a certain time, its attributes don't have to be read.
func (c *Copying) same(a, b *syscall.Stat_t, from, to string, since time.Time) bool {
	if a.Mode != b.Mode || a.Uid != b.Uid || a.Gid != b.Gid {
		return false
	}
	// Some filesystems keep only whole seconds.
	if a.Mtim.Sec != b.Mtim.Sec || a.Mtim.Nsec != b.Mtim.Nsec && b.Mtim.Nsec != 0 {
		return false
	}
	switch mover.Kind(a) {
	case syscall.S_IFREG:
		if a.Size != b.Size {
			return false
		}
	case syscall.S_IFLNK:
		x, e1 := os.Readlink(from)
		y, e2 := os.Readlink(to)
		return e1 == nil && e2 == nil && x == y
	case syscall.S_IFCHR, syscall.S_IFBLK:
		if a.Rdev != b.Rdev {
			return false
		}
	}
	if !since.IsZero() && time.Unix(a.Ctim.Sec, a.Ctim.Nsec).Before(since) {
		return true
	}
	return sameExtra(from, to)
}

// sameExtra compares attributes and access lists.
func sameExtra(a, b string) bool {
	x, e1 := extra(a)
	y, e2 := extra(b)
	if e1 != nil || e2 != nil || len(x) != len(y) {
		return false
	}
	for k, v := range x {
		if w, ok := y[k]; !ok || !bytes.Equal(v, w) {
			return false
		}
	}
	return true
}

func extra(p string) (map[string][]byte, error) {
	out := map[string][]byte{}
	names := make([]byte, 64<<10)
	n, err := syscall.Listxattr(p, names)
	if errors.Is(err, syscall.ENOTSUP) {
		return out, nil
	} else if err != nil {
		return nil, err
	}
	v := make([]byte, 64<<10)
	for _, k := range strings.Split(strings.TrimRight(string(names[:n]), "\x00"), "\x00") {
		if k == "" || k == Sum || strings.HasPrefix(k, "btrfs.") || k == "security.selinux" || strings.HasPrefix(k, "system.") && !strings.HasPrefix(k, "system.posix_acl_") {
			continue
		}
		m, err := syscall.Getxattr(p, k, v)
		if errors.Is(err, syscall.ENODATA) {
			continue
		} else if err != nil {
			return nil, err
		}
		out[k] = bytes.Clone(v[:m])
	}
	return out, nil
}

// sumOf is what the copy carries, or "".
func sumOf(p string) string {
	b := make([]byte, 64)
	if n, err := syscall.Getxattr(p, Sum, b); err == nil && n == sha256.Size {
		return hex.EncodeToString(b[:n])
	}
	return ""
}

// line writes a file into the list of checksums, in the form of the program sha256sum.
func (c *Copying) line(name, at string, regular bool) error {
	if !regular {
		return nil
	}
	s := sumOf(at)
	if s == "" {
		return nil
	}
	head := ""
	if strings.ContainsAny(name, "\\\n\r") {
		head, name = "\\", strings.NewReplacer("\\", "\\\\", "\n", "\\n", "\r", "\\r").Replace(name)
	}
	_, err := c.list.WriteString(head + s + "  " + name + "\n")
	return target(err)
}

// copy copies one file. bad is a fault in the source, and same says that it wasn't changed
// meanwhile. Its times come later.
func (c *Copying) copy(from, to string, a *syscall.Stat_t) (same bool, bad, err error) {
	f, err := mover.Read(from)
	if err != nil {
		return false, err, nil
	}
	defer f.Close()
	t, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return false, nil, target(err)
	}
	defer t.Close()
	h := sha256.New()
	stop := func(n int64) error {
		c.s.Moved += n
		c.tell(c.s.What, false)
		c.s.Moved -= n
		return c.ctx.Err()
	}
	if bad, err := stream(t, f, h, c.buf, stop); bad != nil || err != nil {
		if c.ctx.Err() != nil {
			err = context.Cause(c.ctx)
			os.Remove(to)
			return false, nil, err
		}
		return false, bad, target(err)
	}
	s, err := mover.Stat(from)
	if err != nil {
		return false, err, nil
	}
	same = s.Mtim == a.Mtim && s.Size == a.Size && s.Ino == a.Ino
	if err := mover.Attributes(from, to, a); err != nil {
		return false, nil, target(fmt.Errorf("%s: %w", from, err))
	}
	if same {
		if err := syscall.Setxattr(to, Sum, h.Sum(nil), 0); err != nil && !errors.Is(err, syscall.ENOTSUP) {
			return false, nil, target(err)
		}
	}
	return same, nil, nil
}

// stream copies contents and adds up the checksum. Holes stay holes.
func stream(t, f *os.File, h hash.Hash, buf []byte, stop func(done int64) error) (bad, err error) {
	s, err := f.Stat()
	if err != nil {
		return err, nil
	}
	size := s.Size()
	var zero []byte
	for at := int64(0); at < size; {
		data, err := f.Seek(at, 3) // SEEK_DATA
		if errors.Is(err, syscall.ENXIO) {
			data = size
		} else if err != nil {
			data = at
		}
		for n := min(data, size) - at; n > 0; { // a hole
			if zero == nil {
				zero = make([]byte, len(buf))
			}
			k := min(n, int64(len(zero)))
			h.Write(zero[:k])
			n -= k
			if err := stop(at); err != nil {
				return nil, err
			}
		}
		if data >= size {
			break
		}
		end, err := f.Seek(data, 4) // SEEK_HOLE
		if err != nil {
			end = size
		}
		for at = data; at < end; {
			if err := stop(at); err != nil {
				return nil, err
			}
			n, err := f.ReadAt(buf[:min(int64(len(buf)), end-at)], at)
			if n == 0 && err == io.EOF {
				size, end = at, at // it became shorter. The caller notices it
				break
			} else if n == 0 {
				return err, nil
			}
			h.Write(buf[:n])
			if t != nil {
				if err := sparse(t, buf[:n], at); err != nil {
					return nil, err
				}
			}
			at += int64(n)
		}
	}
	if t != nil {
		return nil, t.Truncate(size)
	}
	return nil, nil
}

// sparse writes what isn't only zeros. Shares don't say where the holes of a file are, so
// without this, a nearly empty disk of a virtual machine would take up its whole size.
func sparse(t io.WriterAt, b []byte, at int64) error {
	const block = 64 << 10
	from := -1
	for i := 0; i < len(b); {
		n := min(block-int((at+int64(i))%block), len(b)-i)
		if zeros(b[i : i+n]) {
			if from >= 0 {
				if _, err := t.WriteAt(b[from:i], at+int64(from)); err != nil {
					return err
				}
			}
			from = -1
		} else if from < 0 {
			from = i
		}
		i += n
	}
	if from >= 0 {
		if _, err := t.WriteAt(b[from:], at+int64(from)); err != nil {
			return err
		}
	}
	return nil
}

// zeros says whether there are only zeros.
func zeros(b []byte) bool { return b[0] == 0 && bytes.Equal(b[:len(b)-1], b[1:]) }

func plain(err error) error {
	var p *os.PathError
	if errors.As(err, &p) {
		return p.Err
	}
	return err
}

// Prove reads the files of a version again and compares them with their checksums: all, or one
// of so many parts. “missing” gives files without a checksum one, from what is read.
func Prove(ctx context.Context, dir string, part, parts uint32, most time.Duration, step func(Step)) (p Proof, err error) {
	buf, s, told := make([]byte, 1<<20), Step{}, time.Now()
	began := time.Now()
	seen := map[uint64]bool{}
	var walk func(rel string) error
	walk = func(rel string) error {
		names, err := list(filepath.Join(dir, rel))
		if err != nil {
			return err
		}
		for _, n := range names {
			at := filepath.Join(rel, n)
			full := filepath.Join(dir, at)
			if rel == "" && (n == infoFile || n == listFile) {
				continue
			}
			if err := ctx.Err(); err != nil {
				return context.Cause(ctx)
			}
			a, err := mover.Stat(full)
			if err != nil {
				return err
			}
			if mover.Kind(a) == syscall.S_IFDIR {
				if err := walk(at); err != nil {
					return err
				}
				continue
			}
			if mover.Kind(a) != syscall.S_IFREG {
				continue
			}
			s.Files++
			s.Bytes += a.Size
			if parts > 1 {
				h := fnv.New32a()
				h.Write([]byte(at))
				if h.Sum32()%parts != part%parts || most > 0 && time.Since(began) > most {
					continue
				}
			}
			want := sumOf(full)
			if want == "" {
				p.Without++
				continue
			}
			if seen[a.Ino] {
				continue
			}
			if parts <= 1 && a.Nlink > 1 && len(seen) < 1<<20 {
				seen[a.Ino] = true
			}
			got, err := SumFile(ctx, full, buf)
			if ctx.Err() != nil {
				return context.Cause(ctx)
			}
			if err != nil || got != want {
				p.Damaged = append(p.Damaged, at)
			}
			p.Files++
			p.Bytes += a.Size
			s.Moved += a.Size
			if step != nil && time.Since(told) > 500*time.Millisecond {
				told, s.What = time.Now(), at
				step(s)
			}
		}
		return nil
	}
	return p, walk("")
}

// SumFile reads a file from its drive, not from memory.
func SumFile(ctx context.Context, path string, buf []byte) (string, error) {
	f, err := mover.Read(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	syscall.Syscall6(syscall.SYS_FADVISE64, f.Fd(), 0, 0, 4, 0, 0)
	h := sha256.New()
	bad, err := stream(nil, f, h, buf, func(int64) error { return ctx.Err() })
	if err = errors.Join(bad, err); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Bring copies from a version to a place. Each file gets its name only when it's complete, so
// after a stop there is never half of one.
func (b *Back) Bring(ctx context.Context) (r Result, err error) {
	c := &Copying{ctx: ctx, buf: make([]byte, 1<<20), v: &Version{}, Step: b.Step, flushed: time.Now(), Dir: filepath.Dir(b.To)}
	// Numbers of files are only unique in one filesystem, and a version can have several.
	names := map[[2]uint64]string{}
	var dirs []folder
	// Its place may not be there any more.
	if err := os.MkdirAll(filepath.Dir(b.To), 0o777); err != nil {
		return r, err
	}
	var bring func(from, to string) error
	one := func(from, to string, a *syscall.Stat_t) error {
		me := [2]uint64{uint64(a.Dev), a.Ino}
		c.s.Files++
		c.tell(to, false)
		if o, err := mover.Stat(to); err == nil {
			if mover.Kind(o) == mover.Kind(a) && c.same(a, o, from, to, time.Time{}) {
				// The times are the same too, but contents may be damaged: then it isn't kept.
				r.Same++
				if b.Links {
					names[me] = to
				}
				return nil
			}
			if !b.Replace || mover.Kind(o) == syscall.S_IFDIR {
				r.Left++
				return nil
			}
		} else if !errors.Is(err, syscall.ENOENT) {
			return err
		}
		hidden := filepath.Join(filepath.Dir(to), fmt.Sprintf(".arknas-back-%x", a.Ino))
		os.RemoveAll(hidden)
		defer os.RemoveAll(hidden)
		if first := names[me]; first != "" && b.Links && a.Nlink > 1 {
			if err := mover.Again(first, hidden); err != nil {
				return err
			}
		} else if mover.Kind(a) == syscall.S_IFREG {
			_, bad, err := c.copy(from, hidden, a)
			if err = errors.Join(bad, err); err != nil {
				return err
			}
			if want, got := sumOf(from), sumOf(hidden); want != "" && want != got {
				r.Notes = append(r.Notes, fmt.Sprintf("%s is damaged in the backup, so it wasn't brought back", to))
				return nil
			}
			syscall.Removexattr(hidden, Sum)
			f, err := os.Open(hidden)
			if err != nil {
				return err
			}
			if err := errors.Join(f.Sync(), f.Close(), mover.Times(hidden, a)); err != nil {
				return err
			}
			r.Bytes += a.Size
			c.s.Moved += a.Size
		} else if err := mover.Single(from, hidden, a); err != nil {
			return err
		}
		if err := os.Rename(hidden, to); err != nil {
			return err
		}
		if b.Links {
			names[me] = to
		}
		r.Files++
		return nil
	}
	bring = func(from, to string) error {
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		a, err := mover.Stat(from)
		if err != nil {
			return err
		}
		if mover.Kind(a) != syscall.S_IFDIR {
			c.s.Bytes += a.Size
			if err := one(from, to, a); ctx.Err() != nil {
				return context.Cause(ctx)
			} else if errors.Is(err, ErrFull) {
				return ErrFull
			} else if err != nil {
				if len(r.Notes) < mostNotes {
					r.Notes = append(r.Notes, fmt.Sprintf("%s: %v", to, plain(err)))
				}
			}
			return nil
		}
		if err := os.Mkdir(to, 0o700); err == nil {
			dirs = append(dirs, folder{from, to, a})
		} else if !os.IsExist(err) {
			return target(err)
		} else if s, err := mover.Stat(to); err != nil {
			return err
		} else if mover.Kind(s) != syscall.S_IFDIR {
			r.Left++ // something else has this name now, and is never removed
			return nil
		}
		es, err := list(from)
		if err != nil {
			return err
		}
		for _, n := range es {
			if err := bring(filepath.Join(from, n), filepath.Join(to, n)); err != nil {
				return err
			}
		}
		return nil
	}
	err = bring(b.From, b.To)
	for _, d := range slices.Backward(dirs) {
		err = errors.Join(err, mover.Attributes(d.from, d.to, d.was), mover.Times(d.to, d.was))
	}
	return r, errors.Join(err, mover.Flush(filepath.Dir(b.To)))
}

// Fits says why a folder can't hold versions: they need names for the same file, owners and
// attributes.
func Fits(dir string) error {
	d, err := os.MkdirTemp(dir, ".arknas-try-")
	if err != nil {
		return fmt.Errorf("nothing can be written there: %w", plain(err))
	}
	defer os.RemoveAll(d)
	a, b := filepath.Join(d, "a"), filepath.Join(d, "B:?\xff")
	if err := os.WriteFile(a, []byte("x"), 0o600); err != nil {
		return fmt.Errorf("nothing can be written there: %w", plain(err))
	}
	if err := os.Link(a, b); err != nil {
		return errors.New("this place can't keep versions, because its filesystem knows only one name for each file, or not all names. Use a drive with xfs, ext4, btrfs or ZFS")
	}
	if os.Chown(a, 12345, 12345) != nil || syscall.Chmod(a, 0o4750) != nil {
		return errors.New("this place can't keep the owners and rights of files. Use a drive with xfs, ext4, btrfs or ZFS")
	}
	if s, err := mover.Stat(a); err != nil || s.Uid != 12345 || s.Mode&0o7777 != 0o4750 {
		return errors.New("this place can't keep the owners and rights of files. Use a drive with xfs, ext4, btrfs or ZFS")
	}
	if syscall.Setxattr(a, Sum, []byte("x"), 0) != nil {
		return errors.New("this place can't keep attributes of files, in which the checksums are. Use a drive with xfs, ext4, btrfs or ZFS")
	}
	return nil
}
