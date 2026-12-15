package mover

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

// A group is flushed together, because flushing after every small file would take ages.
const (
	groupFiles = 256
	groupBytes = 1 << 30
	groupTime  = 5 * time.Second
	// After this long, whoever had found the original's name has also opened it.
	grace = 100 * time.Millisecond
)

// secret begins every name that only the mover uses.
const secret = ".arknas-"

// trace is for tests.
var trace = func(string, ...any) {}

type stage int

const (
	copying stage = iota
	copied
	published // the copy has its name, and so has the original
	hidden    // the original has lost its name
	over
)

// item is one file, with all its names if it has several.
type item struct {
	names    []string // as in Films/a/b.mkv
	old      []string // the original's hidden names, below the same folders
	from, to Place
	src, dst *os.File
	was      *syscall.Stat_t
	stage    stage
	why      string // it stays, because
	twin     bool   // the copy was there already
	torn     bool   // the copy is in use too, so it can't be taken back
}

type folder struct {
	path string
	was  *syscall.Stat_t
}

type carrier struct {
	carried

	mu    sync.Mutex
	items []*item
	began time.Time // of the group
	bytes int64
	made  []folder
	first map[string]*syscall.Stat_t // folders as they were before anything was moved
	buf   []byte
	log   *journal
}

func hide() string {
	b := make([]byte, 8)
	rand.Read(b)
	return secret + hex.EncodeToString(b)
}

// guard lets go of every file that someone else wants. The kernel tells us only that
// someone waits, and it waits for at most 45 seconds.
func (c *carrier) guard(end <-chan struct{}) {
	t := time.NewTicker(2 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-end:
			return
		case <-t.C:
		}
		c.mu.Lock()
		for _, x := range c.items {
			if x.stage < hidden && !x.torn && wanted(x.src) != nothing {
				c.giveUp(x, inUse)
			}
		}
		c.mu.Unlock()
	}
}

// giveUp leaves a file where it is. c.mu must be held.
func (c *carrier) giveUp(x *item, why string) {
	trace("give up %v at %d: %s", x.names, x.stage, why)
	switch x.stage {
	case copying:
		fcntl(x.src, setLease, syscall.F_UNLCK) // whoever copies it closes it
	case published:
		if !x.withdraw() {
			x.torn = true // it goes forward then
			return
		}
		fallthrough
	case copied:
		x.close()
	default:
		return
	}
	x.stage, x.why = over, why
}

// abandon is like giveUp, when going forward isn't possible either.
func (c *carrier) abandon(x *item, why string) {
	if c.giveUp(x, why); x.stage == published {
		x.stage, x.why = over, why+". A program uses the copy already, so both files are there"
		x.close()
	}
}

func (x *item) close() {
	drop(x.dst)
	drop(x.src)
}

// withdraw takes the copy away again, unless someone wants to write to it.
func (x *item) withdraw() bool {
	if x.twin {
		return true
	}
	mine, err := fstat(x.dst)
	if err != nil {
		return false
	}
	type pair struct{ name, gone string }
	var ps []pair
	take := func(p, g string) {
		if s, err := stat(p); err == nil && same(s, mine) {
			g = filepath.Join(filepath.Dir(p), g)
			if away(p, g, mine) == nil {
				ps = append(ps, pair{p, g})
			}
		}
	}
	for i, n := range x.names { // the journal has these hidden names, in case this is cut short
		take(x.to.at(n), x.old[i])
	}
	if len(ps) == 0 { // someone gave it another name, or deleted it
		if p, err := os.Readlink(via(x.dst)); err == nil {
			take(x.to.at(p), hide())
		}
	}
	free := unwanted(x.dst, grace/5)
	for _, p := range ps {
		if free || link(p.gone, p.name, 0) == nil {
			os.Remove(p.gone)
		}
	}
	return free
}

// away gives a file a hidden name. If another file has taken its place at the last moment,
// that one gets its name back at once.
func away(path, gone string, was *syscall.Stat_t) error {
	if err := os.Rename(path, gone); err != nil {
		return err
	}
	s, err := stat(gone)
	if err != nil {
		return err
	}
	if same(s, was) {
		return nil
	}
	if err := link(gone, path, 0); err != nil && !errors.Is(err, syscall.EEXIST) {
		return err // the hidden name stays
	} else if err != nil { // and that was replaced once more
		note, _ := aside(gone, path)
		return errors.New(note)
	}
	os.Remove(gone)
	return errors.New(changed)
}

// unwanted waits for a while, and reports whether nobody wanted to write to a file.
func unwanted(f *os.File, d time.Duration) bool {
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(time.Millisecond) {
		if wanted(f) == writing {
			return false
		}
	}
	return wanted(f) != writing
}

// restore gives the original its names back, or others that are free.
func (x *item) restore(suffix string) (err error) {
	for i, n := range x.names {
		old := filepath.Join(filepath.Dir(x.from.at(n)), x.old[i])
		if _, e := stat(old); e != nil {
			continue
		}
		e := link(old, x.from.at(n)+suffix, 0)
		for k := 2; errors.Is(e, syscall.EEXIST) && k < 100; k++ {
			e = link(old, fmt.Sprintf("%s (original %d)", x.from.at(n), k), 0)
		}
		if e == nil {
			e = os.Remove(old)
		}
		err = errors.Join(err, e)
	}
	return err
}

// take copies one file. Every name that it has must be given.
func (c *carrier) take(r Route, from Place, names []string) {
	why, err := c.copy(r, from, names)
	if errors.Is(err, errLeave) {
		return
	}
	if err != nil {
		why = plain(err)
	}
	if why != "" {
		c.stay(names[0], why)
	}
	if len(c.items) >= groupFiles || c.bytes >= groupBytes || len(c.items) > 0 && time.Since(c.began) > groupTime {
		c.finish()
	}
}

func plain(err error) string {
	var p *fs.PathError
	switch {
	case errors.Is(err, syscall.ENOSPC), errors.Is(err, syscall.EDQUOT):
		return "there is no room for it"
	case errors.Is(err, syscall.ELOOP):
		return "a link is in the place of one of its folders"
	case errors.As(err, &p):
		return p.Op + ": " + p.Err.Error()
	}
	return err.Error()
}

func (c *carrier) copy(r Route, from Place, names []string) (why string, err error) {
	path := from.at(names[0])
	src, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|noAtime, 0)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return inUse, nil
	} else if errors.Is(err, fs.ErrNotExist) {
		return "", nil // deleted meanwhile
	} else if err != nil {
		return "", err
	}
	x := &item{names: names, from: from, src: src}
	live := false
	defer func() {
		if !live {
			drop(x.src)
			drop(x.dst)
		}
	}()
	if hold(src) != nil {
		return inUse, nil
	}
	if x.was, err = fstat(src); err != nil {
		return "", err
	}
	if x.was.Mode&syscall.S_IFMT != syscall.S_IFREG || int(x.was.Nlink) != len(names) {
		return changed, nil
	}
	for _, n := range names {
		for _, p := range r.Others {
			s, err := stat(p.at(n))
			if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) || p.Dir == from.Dir {
				continue
			} else if err != nil {
				return "", err
			}
			if len(names) == 1 && r.into(p) && s.Mode&syscall.S_IFMT == syscall.S_IFREG && s.Size == x.was.Size && s.Mtim == x.was.Mtim {
				if x.dst, err = os.OpenFile(p.at(n), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|noAtime, 0); err != nil || hold(x.dst) != nil {
					return inUse, nil
				}
				if ok, err := equal(x.src, x.dst, c.stop); err != nil {
					return "", err
				} else if ok { // a power cut came after it was moved
					x.to, x.twin = p, true
				}
			}
			if !x.twin {
				return "there is another file with this name on " + p.Name, nil
			}
		}
	}
	if !x.twin {
		if x.to, err = r.To(names[0], needs(x.src, x.was.Size)); err != nil {
			return "", err
		}
		for _, n := range names {
			if err := c.folders(from, x.to, filepath.Dir(n)); err != nil {
				return "", err
			}
		}
		if x.dst, err = os.OpenFile(filepath.Dir(x.to.at(names[0])), os.O_RDWR|tmpFile, 0o600); err != nil {
			return "", err
		}
		if err := hold(x.dst); err != nil {
			return "", fmt.Errorf("the copy can't be held: %w", err)
		}
	}
	for range names {
		x.old = append(x.old, hide())
	}
	c.said(names[0])
	c.mu.Lock()
	if len(c.items) == 0 {
		c.began, c.bytes = time.Now(), 0
	}
	c.items = append(c.items, x)
	c.mu.Unlock()
	live = true
	if !x.twin {
		if err = contents(x.dst, x.src, x.was.Size, c.buf, func() bool {
			c.mu.Lock()
			defer c.mu.Unlock()
			return x.stage == over || c.stop()
		}); err == nil {
			if err = attributes(via(x.src), via(x.dst), x.was); err == nil {
				err = times(via(x.dst), x.was, 0)
			}
		}
		c.bytes += x.was.Size
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if x.stage == over || err != nil {
		x.close()
		x.stage = over
		c.items = slices.DeleteFunc(c.items, func(y *item) bool { return y == x })
		if x.why != "" {
			return x.why, nil
		}
		return "", err
	}
	x.stage = copied
	return "", nil
}

func (r Route) into(p Place) bool { return slices.Contains(r.Into, p) }

// each does something with every item that has come as far as a stage.
func (c *carrier) each(s stage, f func(*item)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, x := range c.items {
		if x.stage == s {
			f(x)
		}
	}
}

// flush writes the targets to their drives.
func (c *carrier) flush(s stage) error {
	in := map[Place][]string{}
	c.each(s, func(x *item) { in[x.to] = append(in[x.to], x.names...) })
	var err error
	for p, names := range in {
		err = errors.Join(err, flushAll(p, names))
	}
	return err
}

// finish moves the files of the group that have been copied.
func (c *carrier) finish() {
	if c.stop() { // a disk has to be unmounted, for example
		c.each(copied, func(x *item) { c.giveUp(x, "") })
	}
	fail := func(s stage, err error) {
		c.each(s, func(x *item) { c.abandon(x, plain(err)) })
	}
	if err := c.flush(copied); err != nil {
		fail(copied, err)
	}
	if c.care.Compare {
		c.compare()
	}
	var plan []entry
	c.each(copied, func(x *item) { plan = append(plan, x.entry()) })
	if len(plan) > 0 {
		if err := c.log.add(plan); err != nil {
			fail(copied, err)
		}
	}
	c.each(copied, func(x *item) {
		if s, err := fstat(x.src); err != nil || !alike(s, x.was) {
			c.giveUp(x, changed)
			return
		}
		x.stage = published
		if x.twin {
			return
		}
		for _, n := range x.names {
			if err := link(via(x.dst), x.to.at(n), 0x400); err != nil {
				why := plain(err)
				if errors.Is(err, syscall.EEXIST) {
					why = "there is another file with this name on " + x.to.Name
				}
				c.giveUp(x, why)
				return
			}
		}
	})
	if err := c.flush(published); err != nil {
		fail(published, err)
	}
	// From here on a missing original means that it was moved, and not that someone deleted it.
	var going []string
	c.each(published, func(x *item) { going = append(going, x.old[0]) })
	if len(going) > 0 {
		if err := c.log.add([]entry{{Go: going}}); err != nil {
			fail(published, err)
		}
	}
	any := false
	c.each(published, func(x *item) {
		for _, n := range x.names {
			if s, err := stat(x.from.at(n)); err != nil || !alike(s, x.was) {
				c.abandon(x, changed)
				return
			}
		}
		for i, n := range x.names {
			p := x.from.at(n)
			if err := away(p, filepath.Join(filepath.Dir(p), x.old[i]), x.was); err != nil {
				x.restore("")
				c.abandon(x, plain(err))
				return
			}
		}
		x.stage, any = hidden, true
		trace("hidden %v", x.names)
	})
	// Whoever waits gets the original back at once. If this program crashed meanwhile, they
	// would write to a file without a name.
	for end := time.Now().Add(grace); any && time.Now().Before(end); time.Sleep(time.Millisecond) {
		c.each(hidden, func(x *item) {
			if wanted(x.src) == writing {
				c.settle(x)
			}
		})
	}
	c.each(hidden, c.settle)
	c.mu.Lock()
	for _, x := range c.items {
		if x.why != "" {
			c.stay(x.names[0], x.why)
		}
	}
	c.items, c.bytes = nil, 0
	c.mu.Unlock()
}

// settle deletes a hidden original, or gives it its name back. c.mu must be held.
func (c *carrier) settle(x *item) {
	trace("settle %v wanted %d", x.names, wanted(x.src))
	x.stage = over
	defer x.close()
	if wanted(x.src) == writing {
		if err := x.restore(""); err != nil {
			x.why = plain(err)
			return
		}
		if x.withdraw() {
			x.why = inUse
			return
		}
		x.why = "two programs opened it at the same moment. The original is next to it, with \"(original)\" in its name"
		for i, n := range x.names {
			p := x.from.at(n)
			os.Rename(p, filepath.Join(filepath.Dir(p), x.old[i]))
		}
		x.restore(" (original)")
		return
	}
	for i, n := range x.names {
		if err := os.Remove(filepath.Join(filepath.Dir(x.from.at(n)), x.old[i])); err != nil {
			x.why = plain(err)
		}
	}
	if x.why == "" {
		c.done(x.names, x.was.Size)
	}
}

// compare reads every copy and its original again.
func (c *carrier) compare() {
	var xs []*item
	c.each(copied, func(x *item) { xs = append(xs, x) })
	for _, x := range xs {
		if x.twin {
			continue
		}
		ok, err := equal(x.src, x.dst, func() bool {
			c.mu.Lock()
			defer c.mu.Unlock()
			return x.stage == over || c.stop()
		})
		c.mu.Lock()
		if err != nil && !errors.Is(err, errLeave) && x.stage == copied {
			c.giveUp(x, plain(err))
		} else if err == nil && !ok {
			c.giveUp(x, "the copy isn't like the original. Check the memory and the drives of this server")
		} else if err != nil {
			c.giveUp(x, "")
		}
		c.mu.Unlock()
	}
}

func carry(c carried, r Route, from Place) error {
	release, err := pin(slices.Concat([]Place{from}, r.Into, r.Others)...)
	if err != nil {
		return err
	}
	defer release()
	return (&carrier{carried: c, buf: make([]byte, 1<<20)}).place(r, from)
}

// full is how many percent of a filesystem are used.
func full(dir string) int {
	var s syscall.Statfs_t
	if syscall.Statfs(dir, &s) != nil || s.Blocks == 0 {
		return 0
	}
	return int(100 - s.Bavail*100/s.Blocks)
}

// place moves what one pool or disk has of a share.
func (c *carrier) place(r Route, from Place) error {
	top, err := stat(from.at(r.Share))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if top.Mode&syscall.S_IFMT != syscall.S_IFDIR {
		return nil
	}
	c.log = &journal{dir: from}
	defer c.log.close()
	c.made, c.first = nil, map[string]*syscall.Stat_t{r.Share: top}
	end := make(chan struct{})
	defer close(end)
	go c.guard(end)

	many := map[uint64][]string{} // files with several names
	var order []uint64
	var dirs []folder
	var walk func(dir string) error
	walk = func(dir string) error {
		es, err := os.ReadDir(from.at(dir))
		if err != nil {
			return err
		}
		for _, e := range es {
			if c.stop() || !c.wait() {
				return errLeave
			}
			n := filepath.Join(dir, e.Name())
			if strings.HasPrefix(e.Name(), secret) {
				continue
			}
			s, err := stat(from.at(n))
			if err != nil {
				continue // deleted meanwhile
			}
			switch s.Mode & syscall.S_IFMT {
			case syscall.S_IFDIR:
				c.first[n] = s
				if err := walk(n); err != nil {
					if errors.Is(err, errLeave) {
						return err
					}
					c.stay(n, plain(err))
				}
				dirs = append(dirs, folder{n, s})
			case syscall.S_IFREG:
				if c.young(s) {
					continue
				}
				if s.Nlink > 1 {
					if many[s.Ino] == nil {
						order = append(order, s.Ino)
					}
					many[s.Ino] = append(many[s.Ino], n)
					continue
				}
				c.take(r, from, []string{n})
			case syscall.S_IFLNK:
				if c.young(s) {
					continue
				}
				if err := c.pointer(r, from, n, s); err != nil {
					c.stay(n, plain(err))
				}
			default:
				c.stay(n, "it's not a file, but something that only the program uses that made it")
			}
		}
		return nil
	}
	err = walk(r.Share)
	for _, i := range order {
		if err != nil || c.stop() || !c.wait() {
			break
		}
		s, e := stat(from.at(many[i][0]))
		if e != nil {
			continue
		}
		if int(s.Nlink) != len(many[i]) {
			c.stay(many[i][0], "it has other names outside of this share (hard links)")
			continue
		}
		c.take(r, from, many[i])
	}
	c.finish()
	if r.Whole {
		dirs = append(dirs, folder{r.Share, top})
	}
	if err == nil && !c.stop() {
		c.empty(r, from, dirs)
	}
	for i := len(c.made) - 1; i >= 0; i-- { // moving files into them has changed these
		times(c.made[i].path, c.made[i].was, 0)
	}
	return errors.Join(err, c.log.end())
}

// young goes by when a file came here or was last changed, and not by its own date.
func (c *carrier) young(s *syscall.Stat_t) bool {
	return c.care.OlderThan > 0 && time.Since(time.Unix(s.Ctim.Unix())) < time.Duration(c.care.OlderThan)*24*time.Hour
}

// empty removes folders that have nothing in them any more, and moves those that never had.
func (c *carrier) empty(r Route, from Place, dirs []folder) {
	slices.SortStableFunc(dirs, func(a, b folder) int { return strings.Count(b.path, "/") - strings.Count(a.path, "/") })
	for _, d := range dirs {
		es, err := os.ReadDir(from.at(d.path))
		if err != nil || len(es) > 0 || c.young(d.was) || time.Since(time.Unix(d.was.Mtim.Unix())) < time.Minute {
			continue // someone may be about to put something there
		}
		if !slices.ContainsFunc(r.Into, func(p Place) bool { _, err := stat(p.at(d.path)); return err == nil }) {
			to, err := r.To(d.path, 0)
			if err == nil {
				err = c.folders(from, to, d.path)
			}
			if err == nil {
				err = flushAll(to, []string{filepath.Join(d.path, "x")})
			}
			if err != nil {
				c.stay(d.path, plain(err))
				continue
			}
		}
		syscall.Rmdir(from.at(d.path)) // fails if it isn't empty after all
	}
}

// pointer moves a symbolic link.
func (c *carrier) pointer(r Route, from Place, n string, s *syscall.Stat_t) error {
	t, err := os.Readlink(from.at(n))
	if err != nil {
		return err
	}
	for _, p := range r.Others {
		if p.Dir == from.Dir {
			continue
		}
		if o, err := os.Readlink(p.at(n)); err == nil && o == t && r.into(p) {
			if err := flushAll(p, []string{n}); err != nil {
				return err
			}
			return os.Remove(from.at(n))
		}
		if _, err := stat(p.at(n)); err == nil {
			return errors.New("there is another file with this name on " + p.Name)
		}
	}
	to, err := r.To(n, 0)
	if err != nil {
		return err
	}
	if err := c.folders(from, to, filepath.Dir(n)); err != nil {
		return err
	}
	if err := c.log.add([]entry{{Link: n, To: to}}); err != nil {
		return err
	}
	if err := os.Symlink(t, to.at(n)); err != nil {
		return err
	}
	err = errors.Join(os.Lchown(to.at(n), int(s.Uid), int(s.Gid)), times(to.at(n), s, 0x100), flushAll(to, []string{n}))
	if now, e := stat(from.at(n)); err == nil && (e != nil || !alike(now, s)) {
		err = errors.New(changed)
	}
	if err != nil {
		os.Remove(to.at(n))
		return err
	}
	if err := os.Remove(from.at(n)); err != nil {
		return err
	}
	c.done([]string{n}, 0)
	return nil
}
