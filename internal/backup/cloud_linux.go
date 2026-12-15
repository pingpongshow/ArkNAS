package backup

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"arrayinspect/internal/mover"
)

func readFile(p string) (*os.File, error) { return mover.Read(p) }

// What is known about a piece.
const (
	pieceOld  = 1 << iota // the version before has it
	pieceHere             // it's in the cloud, and not damaged
	pieceUsed             // this version needs it
)

// shelving makes a version for a cloud.
type shelving struct {
	w            *work
	c            *cloud
	units        []Unit
	was          *Version
	had          sums // the pieces of the last version, if its list can't be read
	sent, broken sums

	file   string // the list
	change change
	again  sums // damaged ones that were sent anew

	ctx    context.Context
	v      *Version
	now    *Unit
	before map[string]int64
	out    *packed
	enc    *json.Encoder
	prev   *reading
	known  map[sum]uint8
	avoid  map[[2]uint64]bool
	names  map[[2]uint64]*leaf // of files with several names: the first one
	batch  []*pending
	queue  []sum
	from   map[sum]piece
	bytes  int64
	s      Step
	told   time.Time
	resume bool // an earlier run may have sent a part of what comes
	noted  int
}

// pending is something that waits until its pieces are in the cloud. Then it goes into the list.
type pending struct {
	l, first, old *leaf
	path, of      string
	u             *Unit
	fresh         bool // it has to be sent, as it's new or was changed
	torn          bool
	lost          error
}

func (s *shelving) used(x sum) bool { return s.known[x]&pieceUsed != 0 }

func (s *shelving) make(ctx context.Context, last string) (*Version, error) {
	s.ctx, s.known, s.from, s.names, s.avoid, s.again = ctx, map[sum]uint8{}, map[sum]piece{}, map[[2]uint64]*leaf{}, map[[2]uint64]bool{}, sums{}
	s.before, s.resume = map[string]int64{}, len(s.c.unfinished) > 0
	if last != "" {
		err := each(ctx, last, func(l *leaf) error {
			for _, p := range l.Parts {
				s.known[p] |= pieceOld | pieceHere
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		if s.prev, err = openList(last); err != nil {
			return nil, err
		}
		defer s.prev.Close()
	}
	for p := range s.had {
		s.known[p] |= pieceOld | pieceHere
	}
	for p := range s.broken {
		s.known[p] &^= pieceHere
	}
	for p := range s.sent {
		s.known[p] |= pieceHere
	}
	if s.was != nil {
		for _, u := range s.was.Units {
			s.before[u.Name] = u.Files
		}
	}
	for _, d := range s.w.m.avoid("/nonexistent") {
		if a, err := mover.Stat(d); err == nil {
			s.avoid[[2]uint64{uint64(a.Dev), a.Ino}] = true
		}
	}
	s.v = &Version{Began: s.w.m.Now().UTC()}
	for _, u := range s.units {
		s.v.Units = append(s.v.Units, Unit{Name: u.Name, Of: u.Of, From: u.Of})
	}
	var err error
	s.file = filepath.Join(s.c.dir, "list")
	if s.out, err = pack(s.file); err != nil {
		return nil, err
	}
	s.enc = json.NewEncoder(s.out)
	for i, u := range s.units {
		s.now = &s.v.Units[i]
		a, err := mover.Stat(u.From)
		if err != nil {
			return nil, fmt.Errorf("%s can't be read: %w", u.Of, plain(err))
		}
		if mover.Kind(a) != syscall.S_IFDIR {
			return nil, fmt.Errorf("%s isn't a folder", u.Of)
		}
		if err := s.walk(u, u.From, "", a); err != nil {
			return nil, err
		}
	}
	if err := s.flush(true); err != nil {
		return nil, err
	}
	if err := s.out.Close(); err != nil {
		return nil, err
	}
	s.change = change{sums{}, sums{}}
	for p, k := range s.known {
		switch k & (pieceOld | pieceUsed) {
		case pieceOld:
			s.change.went[p] = struct{}{}
		case pieceUsed:
			s.change.came[p] = struct{}{}
		}
	}
	for i := range s.v.Units {
		u := &s.v.Units[i]
		if n := s.before[u.Name]; n > 0 {
			u.Gone = max(0, n-(u.Files-u.fresh))
			if s.had != nil { // without the list nobody knows which ones are new, only how many there are
				u.Gone = max(0, n-u.Files)
			}
		}
	}
	return s.v, nil
}

func (s *shelving) tell(what string) {
	if time.Since(s.told) > 500*time.Millisecond {
		s.told, s.s.What = time.Now(), what
		s.w.step(s.s)
	}
}

func (s *shelving) count(u *Unit, files, bytes int64) {
	s.v.Files += files
	s.v.Bytes += bytes
	u.Files += files
	u.Bytes += bytes
}

// leafOf describes something, without its contents.
func leafOf(name, p string, a *syscall.Stat_t) (*leaf, error) {
	l := &leaf{Time: a.Mtim.Nano(), Mode: fmt.Sprintf("%04o", a.Mode&0o7777), UID: a.Uid, GID: a.Gid}
	l.setName(name)
	switch mover.Kind(a) {
	case syscall.S_IFREG:
		l.Size = a.Size
	case syscall.S_IFDIR:
		l.Kind = "folder"
	case syscall.S_IFLNK:
		l.Kind = "link"
		to, err := os.Readlink(p)
		if err != nil {
			return nil, err
		}
		l.To = []byte(to)
	case syscall.S_IFIFO:
		l.Kind = "pipe"
	case syscall.S_IFCHR:
		l.Kind, l.Dev = "char", uint64(a.Rdev)
	case syscall.S_IFBLK:
		l.Kind, l.Dev = "block", uint64(a.Rdev)
	default:
		return nil, errors.New("this kind of file isn't known")
	}
	if l.Kind != "link" {
		x, err := extra(p)
		if err != nil {
			return nil, err
		}
		if len(x) > 0 {
			l.Extra = x
		}
	}
	return l, nil
}

// like compares everything but the contents.
func (l *leaf) like(o *leaf) bool {
	return l.Kind == o.Kind && l.Size == o.Size && l.Time == o.Time && l.Mode == o.Mode && l.UID == o.UID && l.GID == o.GID && l.Dev == o.Dev && string(l.To) == string(o.To) &&
		maps.EqualFunc(l.Extra, o.Extra, func(a, b []byte) bool { return string(a) == string(b) })
}

func (s *shelving) walk(u Unit, from, rel string, a *syscall.Stat_t) error {
	named := filepath.Join(u.Name, rel)
	l, err := leafOf(named, from, a)
	if errors.Is(err, syscall.ENOENT) && rel != "" {
		return nil
	} else if err != nil {
		return fmt.Errorf("%s can't be read: %w", filepath.Join(u.Of, rel), plain(err))
	}
	names, err := list(from)
	if errors.Is(err, syscall.ENOENT) && rel != "" {
		return nil
	} else if err != nil {
		if rel == "" {
			return fmt.Errorf("%s can't be read: %w", u.Of, plain(err))
		}
		s.v.note(fmt.Sprintf("%s can't be read: %v", filepath.Join(u.Of, rel), plain(err)))
	}
	s.batch = append(s.batch, &pending{l: l, u: s.now})
	for _, n := range names {
		if s.ctx.Err() != nil {
			return context.Cause(s.ctx)
		}
		p, src := filepath.Join(rel, n), filepath.Join(from, n)
		if w := u.Within[p]; w != "" {
			src = w
		}
		b, err := mover.Stat(src)
		if errors.Is(err, syscall.ENOENT) {
			continue
		} else if err != nil {
			s.v.note(fmt.Sprintf("%s can't be read: %v", filepath.Join(u.Of, p), plain(err)))
			continue
		}
		dir := mover.Kind(b) == syscall.S_IFDIR
		if leaves(s.w.set.Leave, p, dir) || dir && s.avoid[[2]uint64{uint64(b.Dev), b.Ino}] || strings.HasPrefix(n, ".arknas-") || rel == "" && n == ".zfs" {
			continue
		}
		if dir {
			err = s.walk(u, src, p, b)
		} else {
			err = s.one(u, src, p, b)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// one takes something that isn't a folder.
func (s *shelving) one(u Unit, src, rel string, a *syscall.Stat_t) error {
	if mover.Kind(a) == syscall.S_IFSOCK {
		return nil // only a program that runs can make it
	}
	named, of := filepath.Join(u.Name, rel), filepath.Join(u.Of, rel)
	s.tell(of)
	s.s.Files++
	p := &pending{path: src, of: of, u: s.now}
	var err error
	if s.prev != nil {
		if p.old, err = s.prev.at(named); err != nil {
			return err
		}
		if p.old != nil && p.old.folder() {
			p.old = nil
		}
	}
	if p.l, err = leafOf(named, src, a); errors.Is(err, syscall.ENOENT) {
		return nil
	} else if err != nil {
		p.l = &leaf{}
		p.l.setName(named)
		p.lost = err
	}
	s.count(p.u, 1, p.l.Size)
	s.s.Bytes += p.l.Size
	if p.old == nil {
		p.u.fresh++
	}
	s.batch = append(s.batch, p)
	if p.lost != nil {
		return s.more()
	}
	if a.Nlink > 1 {
		me := [2]uint64{uint64(a.Dev), a.Ino}
		if p.first = s.names[me]; p.first != nil {
			s.v.Links = true
			p.l.Same = []byte(p.first.name())
			if p.old == nil || !p.l.like(p.old) {
				p.fresh = true
			}
			return s.more()
		}
		s.names[me] = p.l
		p.l.Many = true
	}
	if p.l.Kind != "" {
		p.fresh = p.old == nil || !p.l.like(p.old)
		return s.more()
	}
	if o := p.old; o != nil && o.Kind == "" && o.Size == p.l.Size && o.Time == p.l.Time {
		p.l.Parts = o.Parts
		p.fresh = !p.l.like(o)
	} else if p.l.Parts, p.torn, err = s.sums(src, p.l); err != nil {
		if s.ctx.Err() != nil {
			return context.Cause(s.ctx)
		}
		p.lost = err
		return s.more()
	} else {
		p.fresh = true
	}
	for i, x := range p.l.Parts {
		s.want(x, piece{src, int64(i) * pieceSize, p.l.part(i)})
	}
	return s.more()
}

func (s *shelving) want(x sum, p piece) {
	if _, ok := s.from[x]; ok || s.known[x]&pieceHere != 0 {
		return
	}
	s.from[x] = p
	s.queue = append(s.queue, x)
	s.bytes += p.n
}

// sums reads a file and gives the checksums of its pieces. If it's changed meanwhile it's read
// again, and torn says that this didn't help.
func (s *shelving) sums(p string, l *leaf) (out []sum, torn bool, err error) {
	for try := 0; ; try++ {
		if out, err = sumsOf(s.ctx, p, l.Size, func() { s.tell(s.s.What) }); err != nil && !errors.Is(err, errOther) {
			return nil, false, err
		}
		a, e := mover.Stat(p)
		if e != nil {
			return nil, false, e
		}
		if err == nil && a.Mtim.Nano() == l.Time && a.Size == l.Size {
			return out, false, nil
		}
		if try == 2 && err == nil {
			return out, true, nil
		}
		if mover.Kind(a) != syscall.S_IFREG || try == 5 {
			return nil, false, errOther
		}
		s.count(s.now, 0, a.Size-l.Size)
		l.Size, l.Time = a.Size, a.Mtim.Nano()
	}
}

func sumsOf(ctx context.Context, p string, size int64, tell func()) (out []sum, err error) {
	f, err := mover.Read(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	h, buf := sha256.New(), make([]byte, 1<<20)
	empty := sum{}
	for at := int64(0); at < size; at += pieceSize {
		n := min(pieceSize, size-at)
		if n == pieceSize && empty != (sum{}) {
			if d, err := f.Seek(at, 3); errors.Is(err, syscall.ENXIO) || err == nil && d >= at+n { // a hole
				out = append(out, empty)
				continue
			}
		}
		h.Reset()
		zero := true
		for k := int64(0); k < n; {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			b := buf[:min(int64(len(buf)), n-k)]
			if m, err := f.ReadAt(b, at+k); m < len(b) {
				if err == io.EOF {
					err = errOther
				}
				return nil, err
			}
			zero = zero && zeros(b)
			h.Write(b)
			k += int64(len(b))
			tell()
		}
		x := sum(h.Sum(nil))
		if zero && n == pieceSize {
			empty = x
		}
		out = append(out, x)
	}
	return out, nil
}

// more sends what has come together, if it's enough.
func (s *shelving) more() error {
	if s.bytes >= batchBytes || len(s.queue) >= batchFiles || len(s.batch) >= 50000 {
		return s.flush(false)
	}
	return nil
}

func (s *shelving) flush(last bool) error {
	torn := sums{}
	for len(s.queue) > 0 {
		n, bytes := 0, int64(0)
		for n < len(s.queue) && n < batchFiles && (n == 0 || bytes < batchBytes) {
			bytes += s.from[s.queue[n]].n
			n++
		}
		group := s.queue[:n]
		bad, err := s.send(group)
		if err != nil {
			return err
		}
		for x := range bad {
			torn[x] = struct{}{}
		}
		s.queue = s.queue[n:]
		// Small ones at the end aren't worth it: they are sent again if this run is killed now.
		if err := s.note(group, bad, last && len(s.queue) == 0 && s.noted == 0 && bytes < 64<<20); err != nil {
			return err
		}
	}
	if len(torn) > 0 {
		if err := s.hold(torn); err != nil {
			return err
		}
	}
	for _, p := range s.batch {
		if err := s.line(p); err != nil {
			return err
		}
	}
	s.batch, s.queue, s.from, s.bytes = nil, nil, map[sum]piece{}, 0
	return nil
}

// note remembers in the cloud what was sent, so that a later run knows it.
func (s *shelving) note(group []sum, bad map[sum]error, skip bool) error {
	c := change{sums{}, sums{}}
	for _, x := range group {
		if bad[x] != nil {
			continue
		}
		if _, ok := s.broken[x]; ok {
			s.again[x] = struct{}{}
		}
		s.known[x] |= pieceHere
		s.v.Moved += s.from[x].n
		c.came[x] = struct{}{}
	}
	s.s.Moved = s.v.Moved
	cloudTrace("sent")
	if skip || len(c.came) == 0 {
		return nil
	}
	s.noted++
	name := fmt.Sprintf("%s-%d.gz", s.v.Began.Format("20060102150405"), s.noted)
	dir := filepath.Join(s.c.dir, "note")
	os.RemoveAll(dir)
	if err := errors.Join(writeChange(filepath.Join(dir, name), c), s.c.do(s.ctx, nil, nil, "copy", dir, "data:about/unfinished", "--no-traverse")); err != nil {
		return err
	}
	s.c.unfinished = append(s.c.unfinished, name)
	maps.Copy(s.sent, c.came)
	cloudTrace("noted")
	return nil
}

var transfers = map[string]int{"s3": 16, "b2": 16, "webdav": 8, "sftp": 4, "drive": 4, "onedrive": 4, "dropbox": 4}

// send brings pieces into the cloud. Those that don't have their checksum any more come back.
func (s *shelving) send(group []sum) (map[sum]error, error) {
	now := map[sum]piece{}
	for _, x := range group {
		now[x] = s.from[x]
	}
	bad := map[sum]error{}
	n := transfers[s.w.place.Cloud]
	for try := 0; len(now) > 0; {
		s.c.src.set(now)
		var names []string
		for x := range now {
			names = append(names, x.at())
		}
		slices.Sort(names)
		f, err := s.c.names(names)
		if err != nil {
			return nil, err
		}
		a := []string{"copy", "src:", "data:files", "--files-from-raw=" + f, "--no-traverse", "--size-only", "--no-update-modtime", "--transfers=" + strconv.Itoa(n), "--checkers=" + strconv.Itoa(2*n), "--buffer-size=4M"}
		// Mostly it's known that they aren't there. Google Drive would keep two with one name.
		if try == 0 && !s.resume && s.w.place.Cloud != "drive" {
			a = append(a, "--no-check-dest")
		}
		s.resume = false
		over := make(chan struct{})
		go func() {
			for t := time.NewTicker(500 * time.Millisecond); ; {
				select {
				case <-over:
					t.Stop()
					return
				case <-t.C:
					x := s.s
					x.Moved += s.c.src.served.Load()
					s.w.step(x)
				}
			}
		}()
		err = s.c.do(s.ctx, nil, nil, a...)
		close(over)
		if s.ctx.Err() != nil {
			return nil, context.Cause(s.ctx)
		}
		torn := s.c.src.broken()
		if err == nil && len(torn) == 0 {
			break
		}
		for x, e := range torn {
			bad[x] = e
			delete(now, x)
		}
		if len(torn) > 0 {
			try = max(try, 1) // the others may be there already
			continue
		}
		if try++; try > 2 || errors.Is(err, ErrFull) {
			return nil, err
		}
		select {
		case <-s.ctx.Done():
			return nil, context.Cause(s.ctx)
		case <-time.After(time.Duration(try) * 2 * time.Second):
		}
	}
	return bad, nil
}

// hold is for files that are changed all the time. The pieces that didn't fit are read into
// memory, where nobody changes them, and sent from there.
func (s *shelving) hold(torn sums) error {
	dir := filepath.Join(s.c.dir, "held")
	defer os.RemoveAll(dir)
	var group []sum
	bytes := int64(0)
	send := func() error {
		if len(group) == 0 {
			return nil
		}
		bad, err := s.send(group)
		if err != nil {
			return err
		}
		for x, e := range bad {
			return fmt.Errorf("a piece can't be read again (%s): %w", x, e)
		}
		err = s.note(group, nil, false)
		group, bytes = nil, 0
		return errors.Join(err, os.RemoveAll(dir))
	}
	for _, p := range s.batch {
		if p.l.Kind != "" || p.first != nil || p.lost != nil {
			continue
		}
		own := false
		for i, x := range p.l.Parts {
			if _, ok := torn[x]; !ok {
				continue
			}
			if !own {
				p.l.Parts, own = slices.Clone(p.l.Parts), true
			}
			n := p.l.part(i)
			b := make([]byte, n)
			f, err := mover.Read(p.path)
			if err == nil {
				var m int
				if m, err = f.ReadAt(b, int64(i)*pieceSize); m == len(b) {
					err = nil
				} else if err == io.EOF {
					err = errOther
				}
				f.Close()
			}
			if err != nil {
				p.lost = err
				break
			}
			h := sum(sha256.Sum256(b))
			p.l.Parts[i], p.torn = h, true
			if _, ok := s.from[h]; (ok && !has2(torn, h)) || s.known[h]&pieceHere != 0 {
				continue
			}
			delete(torn, h)
			if err := os.MkdirAll(dir, 0o700); err != nil {
				return err
			}
			at := filepath.Join(dir, h.String())
			if err := os.WriteFile(at, b, 0o600); err != nil {
				return err
			}
			s.from[h] = piece{at, 0, n}
			group = append(group, h)
			if bytes += n; bytes >= 4*pieceSize {
				if err := send(); err != nil {
					return err
				}
			}
		}
	}
	return send()
}

func has2(s sums, x sum) bool { _, ok := s[x]; return ok }

// line writes something into the list.
func (s *shelving) line(p *pending) error {
	l := p.l
	if p.first != nil {
		if p.first.Mode == "" { // the first name couldn't be read
			p.lost = errors.New("another name of it can't be read")
		}
		l.Parts, l.Size = p.first.Parts, p.first.Size
	}
	if p.lost != nil {
		s.count(p.u, -1, -l.Size)
		if errors.Is(p.lost, syscall.ENOENT) {
			return nil
		}
		s.v.note(fmt.Sprintf("%s can't be read: %v", p.of, plain(p.lost)))
		// Its last copy is better than none.
		if p.old == nil || slices.ContainsFunc(p.old.Parts, func(x sum) bool { return s.known[x]&pieceHere == 0 }) {
			p.l.Mode = ""
			return nil
		}
		*p.l = *p.old
		p.l.Same = nil
		l, p.fresh = p.l, false
		s.count(p.u, 1, l.Size)
	}
	if p.torn {
		s.v.note(fmt.Sprintf("%s was being changed while it was copied, so its copy may not fit together", p.of))
	}
	if p.fresh {
		s.v.Copied++
		if p.old != nil {
			p.u.Changed++
		}
	}
	for _, x := range l.Parts {
		if s.known[x]&pieceHere == 0 {
			return fmt.Errorf("a piece of %s isn't in the cloud", p.of)
		}
		s.known[x] |= pieceUsed
	}
	return s.enc.Encode(l)
}

// --- Bringing back ---

// returning is a run that brings something back.
type returning struct {
	w     *work
	c     *cloud
	x     Wish
	ctx   context.Context
	s     Step
	told  time.Time
	made  map[string]string // files with several names: where the first one is now
	batch []placing
	bytes int64
	n     int
	// Things that are different there, and one of them.
	stayed int
	one    string
}

type placing struct {
	l        *leaf
	to, base string // base is a folder on the same filesystem, where pieces can be
}

func (w *work) cloudBack(ctx context.Context, x Wish) error {
	w.phase("connects to the cloud")
	c, err := w.lookCloud(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	if !slices.Contains(c.versions, x.Version) {
		return errors.New("this version isn't there any more")
	}
	infos, err := c.infos(ctx)
	if err != nil {
		return err
	}
	file, err := c.loaded(ctx, x.Version)
	if err != nil {
		return err
	}
	units, list := infos[x.Version].Units, x.Paths
	if len(list) == 0 || slices.Contains(list, "") {
		list = nil
		for _, u := range units {
			list = append(list, u.Name)
		}
	}
	list = slices.Clone(list)
	slices.SortFunc(list, order)
	type place struct {
		from, to, base string
		found          bool
	}
	var places []*place
	for _, p := range list {
		if n := len(places); n > 0 && strings.HasPrefix(p, places[n-1].from+"/") {
			continue // comes along anyway
		}
		to, err := goes(x, units, p)
		if err != nil {
			return err
		}
		if why := w.m.Host.Ready(to); why != "" {
			return errors.New(why)
		}
		if err := straight(filepath.Dir(to)); err != nil {
			return err
		}
		base := x.To
		if base == "" {
			for _, u := range units {
				if p == u.Name || strings.HasPrefix(p, u.Name+"/") {
					base = u.Of
				}
			}
		}
		places = append(places, &place{from: p, to: to, base: base})
	}
	w.phase("brings it back")
	r := &returning{w: w, c: c, x: x, ctx: ctx, made: map[string]string{}}
	var dirs []placing
	skip := ""
	bases := map[string]bool{}
	defer func() {
		for b := range bases {
			os.RemoveAll(filepath.Join(b, r.hidden()))
		}
	}()
	i := 0
	err = each(ctx, file, func(l *leaf) error {
		n := l.name()
		for i < len(places) && order(places[i].from, n) < 0 && !strings.HasPrefix(n, places[i].from+"/") {
			i++
		}
		if i == len(places) || n != places[i].from && !strings.HasPrefix(n, places[i].from+"/") {
			return nil
		}
		p := places[i]
		if skip != "" && strings.HasPrefix(n, skip+"/") {
			return nil
		}
		to := p.to + strings.TrimPrefix(n, p.from)
		if !p.found {
			p.found = true
			if err := os.MkdirAll(filepath.Dir(to), 0o777); err != nil {
				return err
			}
			if !bases[p.base] {
				bases[p.base] = true
				os.RemoveAll(filepath.Join(p.base, r.hidden()))
			}
		}
		if l.folder() {
			if err := os.Mkdir(to, 0o700); err == nil {
				dirs = append(dirs, placing{l: l, to: to})
			} else if !os.IsExist(err) {
				return target(err)
			} else if a, err := mover.Stat(to); err != nil {
				return err
			} else if mover.Kind(a) != syscall.S_IFDIR {
				w.run.Files++
				r.left(to)
				skip = n // something else has this name now, and is never removed
			}
			return nil
		}
		r.batch = append(r.batch, placing{l, to, p.base})
		if r.bytes += l.Size; r.bytes >= batchBytes || len(r.batch) >= batchFiles {
			return r.flush()
		}
		return nil
	})
	if err == nil {
		err = r.flush()
	}
	for _, d := range slices.Backward(dirs) {
		if e := dress(d.to, d.l); e != nil && err == nil {
			w.note(fmt.Sprintf("%s: %v", d.to, plain(e)))
		}
	}
	if r.stayed == 1 {
		w.note(r.one + " is different now and was left as it is")
	} else if r.stayed > 1 {
		w.note(fmt.Sprintf("%d files are different now and were left as they are, such as %s", r.stayed, r.one))
	}
	if errors.Is(err, ErrFull) {
		return errors.New("there is no room left for what is brought back")
	} else if err != nil {
		return err
	}
	for _, p := range places {
		if !p.found {
			return fmt.Errorf("%s isn't in the version", p.from)
		}
	}
	return nil
}

func (r *returning) hidden() string { return ".arknas-back-" + r.w.job.ID }

func (r *returning) left(to string) {
	if r.stayed++; r.stayed == 1 {
		r.one = to
	}
}

// dress gives something its owner, rights, attributes and time.
func dress(p string, l *leaf) error {
	if err := syscall.Lchown(p, int(l.UID), int(l.GID)); err != nil {
		return fmt.Errorf("its owner can't be kept: %w", err)
	}
	if l.Kind != "link" {
		mode, err := strconv.ParseUint(l.Mode, 8, 32)
		if err != nil {
			return err
		}
		if err := syscall.Chmod(p, uint32(mode)); err != nil {
			return fmt.Errorf("its permissions can't be kept: %w", err)
		}
		for _, k := range []string{"system.posix_acl_access", "system.posix_acl_default"} {
			if l.Extra[k] == nil {
				syscall.Removexattr(p, k) // a new file may inherit one from its folder
			}
		}
		for k, v := range l.Extra {
			if err := syscall.Setxattr(p, k, v, 0); err != nil {
				return fmt.Errorf("its attribute %s can't be kept: %w", k, err)
			}
		}
	}
	t := syscall.NsecToTimespec(l.Time)
	return mover.Times(p, &syscall.Stat_t{Atim: t, Mtim: t})
}

// flush loads the pieces of what has come together, and puts it into its places.
func (r *returning) flush() error {
	by := map[string][]sum{}
	var todo []placing
	for _, p := range r.batch {
		if r.ctx.Err() != nil {
			return context.Cause(r.ctx)
		}
		r.w.run.Files++
		r.s.Files++
		r.s.Bytes += p.l.Size
		if a, err := mover.Stat(p.to); err == nil {
			if mover.Kind(a) != syscall.S_IFDIR {
				if now, err := leafOf(p.l.name(), p.to, a); err == nil && now.like(p.l) {
					r.remember(p)
					continue
				}
			}
			if !r.x.Replace || mover.Kind(a) == syscall.S_IFDIR {
				r.left(p.to)
				continue
			}
		} else if !errors.Is(err, syscall.ENOENT) {
			return err
		}
		todo = append(todo, p)
		if r.made[string(p.l.Same)] == "" && len(p.l.Parts) <= 8 {
			by[p.base] = append(by[p.base], p.l.Parts...)
		}
	}
	r.batch, r.bytes = nil, 0
	for base, want := range by {
		dir := filepath.Join(base, r.hidden())
		if len(want) == 0 {
			continue
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return target(err)
		}
		if err := r.c.get(r.ctx, want, dir); err != nil {
			return err
		}
	}
	for _, p := range todo {
		if time.Since(r.told) > 500*time.Millisecond {
			r.told, r.s.What = time.Now(), p.to
			r.w.step(r.s)
		}
		if err := r.put(p); r.ctx.Err() != nil {
			return context.Cause(r.ctx)
		} else if errors.Is(err, ErrFull) || errors.Is(err, errNet) {
			return err
		} else if err != nil {
			r.w.note(fmt.Sprintf("%s: %v", p.to, plain(err)))
		}
	}
	for base := range by {
		if err := os.RemoveAll(filepath.Join(base, r.hidden())); err != nil {
			return err
		}
	}
	return nil
}

func (r *returning) remember(p placing) {
	if n := string(p.l.Same); n != "" {
		if r.made[n] == "" {
			r.made[n] = p.to
		}
	} else if p.l.Many {
		r.made[p.l.name()] = p.to
	}
}

// put brings one thing to its place. It gets its name only when it's complete.
func (r *returning) put(p placing) error {
	r.n++
	at := filepath.Join(filepath.Dir(p.to), fmt.Sprintf("%s-%d", r.hidden(), r.n))
	os.RemoveAll(at)
	defer os.RemoveAll(at)
	mode, _ := strconv.ParseUint(p.l.Mode, 8, 32)
	var err error
	if first := r.made[string(p.l.Same)]; first != "" && p.l.Same != nil {
		err = mover.Again(first, at)
	} else {
		switch p.l.Kind {
		case "":
			err = r.file(p, at)
		case "link":
			err = os.Symlink(string(p.l.To), at)
		case "pipe":
			err = syscall.Mkfifo(at, uint32(mode))
		case "char":
			err = syscall.Mknod(at, syscall.S_IFCHR|uint32(mode), int(p.l.Dev))
		case "block":
			err = syscall.Mknod(at, syscall.S_IFBLK|uint32(mode), int(p.l.Dev))
		}
		if err == nil {
			err = dress(at, p.l)
		}
	}
	if err != nil {
		return target(err)
	}
	if err := os.Rename(at, p.to); err != nil {
		return err
	}
	r.remember(p)
	r.w.run.Copied++
	r.w.run.Moved += p.l.Size
	r.w.run.Bytes += p.l.Size
	r.s.Moved += p.l.Size
	return nil
}

var errDamaged = errors.New("it's damaged in the backup, so it wasn't brought back")

func (r *returning) file(p placing, at string) error {
	t, err := os.OpenFile(at, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer t.Close()
	dir := filepath.Join(p.base, r.hidden())
	large := len(p.l.Parts) > 8
	if large {
		dir += "-large"
		defer os.RemoveAll(dir)
	}
	buf := make([]byte, 1<<20)
	for i, x := range p.l.Parts {
		if large && i%8 == 0 {
			if err := errors.Join(os.RemoveAll(dir), os.MkdirAll(dir, 0o700)); err != nil {
				return err
			}
			if err := r.c.get(r.ctx, p.l.Parts[i:min(i+8, len(p.l.Parts))], dir); err != nil {
				return err
			}
			r.w.step(Step{What: p.to, Files: r.s.Files, Bytes: r.s.Bytes, Moved: r.s.Moved + int64(i)*pieceSize})
		}
		f, err := os.Open(filepath.Join(dir, x.at()))
		if err != nil {
			return errDamaged
		}
		h, n := sha256.New(), int64(0)
		for {
			k, e := f.ReadAt(buf, n)
			if k > 0 {
				h.Write(buf[:k])
				if err := sparse(t, buf[:k], int64(i)*pieceSize+n); err != nil {
					f.Close()
					return err
				}
				n += int64(k)
			}
			if e == io.EOF {
				break
			} else if e != nil {
				f.Close()
				return e
			}
		}
		f.Close()
		if n != p.l.part(i) || sum(h.Sum(nil)) != x {
			return errDamaged
		}
	}
	return errors.Join(t.Truncate(p.l.Size), t.Sync())
}
