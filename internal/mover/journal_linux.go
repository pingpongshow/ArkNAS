package mover

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"syscall"
)

// entry says what is about to happen with one file, so that it can be put in order after a
// crash or power cut.
type entry struct {
	Names []string `json:"names,omitempty"`
	Old   []string `json:"old,omitempty"` // hidden names, on both sides
	To    Place    `json:"to,omitzero"`
	Twin  bool     `json:"twin,omitempty"`
	Size  int64    `json:"size,omitempty"`
	Time  int64    `json:"mtime,omitempty"`
	// Or else: this symbolic link.
	Link string `json:"link,omitempty"`
	// Or else: the copies of these files are safe on their drives, and the originals go.
	Go []string `json:"go,omitempty"`
}

func (x *item) entry() entry {
	return entry{Names: x.names, Old: x.old, To: x.to, Twin: x.twin, Size: x.was.Size, Time: syscall.TimespecToNsec(x.was.Mtim)}
}

// journal is a file on the source while files are being moved from there.
type journal struct {
	dir Place
	f   *os.File
	in  map[string]bool // the folders from which something went
}

const journalName = secret + "mover"

func (j *journal) add(es []entry) error {
	if j.f == nil {
		f, err := own(j.dir.at(journalName), os.O_WRONLY|os.O_CREATE|os.O_APPEND)
		if err != nil {
			return err
		}
		j.f = f
		if d, err := os.Open(j.dir.Dir); err == nil {
			d.Sync()
			d.Close()
		}
	}
	var b []byte
	if j.in == nil {
		j.in = map[string]bool{}
	}
	for _, e := range es {
		for _, n := range append(e.Names[:len(e.Names):len(e.Names)], e.Link) {
			if n != "" {
				j.in[filepath.Join(filepath.Dir(n), "x")] = true
			}
		}
		l, err := json.Marshal(e)
		if err != nil {
			return err
		}
		b = append(append(b, l...), '\n')
	}
	if _, err := j.f.Write(b); err != nil {
		return err
	}
	return j.f.Sync()
}

func (j *journal) close() {
	if j.f != nil {
		j.f.Close()
		j.f = nil
	}
}

// end forgets everything, after it's certain that no original comes back.
func (j *journal) end() error {
	if j.f == nil {
		return nil
	}
	j.close()
	if err := flushAll(j.dir, slices.Collect(maps.Keys(j.in))); err != nil {
		return err
	}
	return os.Remove(j.dir.at(journalName))
}

// Mend puts in order what a crash or power cut left on one pool or disk. It says which
// files are there twice with different contents, and whether something has to wait for
// another disk or program.
func Mend(from Place, there func(Place) bool) (notes []Stayed, waits bool, err error) {
	release, err := pin(from)
	if err != nil {
		return nil, false, err
	}
	defer release()
	file := from.at(journalName)
	f, err := own(file, os.O_RDONLY)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	} else if err != nil {
		return nil, false, err
	}
	var all, links, left []entry
	going := map[string]bool{}
	s := bufio.NewScanner(f)
	s.Buffer(nil, 64<<20)
	for s.Scan() {
		var e entry
		if json.Unmarshal(s.Bytes(), &e) != nil || !e.sound() {
			break // it was cut off, so nothing of this has happened
		}
		for _, o := range e.Go {
			going[o] = true
		}
		if len(e.Names) > 0 {
			all = append(all, e)
		} else if e.Link != "" {
			links = append(links, e)
		}
	}
	for _, e := range append(links, all...) {
		if there(e.To) {
			release, err := pin(e.To)
			if err != nil {
				f.Close()
				return nil, false, err
			}
			defer release()
		}
	}
	for _, e := range links { // if it's in both places, it goes back to where it was
		a, err := os.Readlink(from.at(e.Link))
		if err != nil {
			continue
		}
		if !there(e.To) {
			left = append(left, e)
			continue
		}
		if b, err := os.Readlink(e.To.at(e.Link)); err == nil && a == b && os.Remove(e.To.at(e.Link)) != nil {
			left = append(left, e)
		}
	}
	on := map[Place][]string{} // what may have changed where
	for _, e := range append(links, all...) {
		on[e.To] = append(append(on[e.To], e.Names...), e.Link)
		on[from] = append(append(on[from], e.Names...), e.Link)
	}
	flushed := map[string]bool{}
	// Each of them has to wait for a moment, so they're done side by side.
	var mu sync.Mutex
	var wg sync.WaitGroup
	lane := make(chan struct{}, groupFiles)
	for _, e := range all {
		went := going[e.Old[0]]
		keep := func(e entry) {
			mu.Lock()
			defer mu.Unlock()
			if left = append(left, e); went {
				left = append(left, entry{Go: e.Old[:1]})
			}
		}
		if !there(e.To) {
			keep(e)
			continue
		}
		if !flushed[e.To.Dir] {
			if err := flushAll(e.To, on[e.To]); err != nil {
				wg.Wait()
				f.Close()
				return notes, true, err
			}
			flushed[e.To.Dir] = true
		}
		for i := range e.Names {
			wg.Add(1)
			lane <- struct{}{}
			go func() {
				defer func() { <-lane; wg.Done() }()
				note, again := e.mend(from, i, went)
				if note != "" {
					mu.Lock()
					notes = append(notes, Stayed{e.Names[i], note})
					mu.Unlock()
				}
				if again {
					keep(entry{Names: e.Names[i : i+1], Old: e.Old[i : i+1], To: e.To, Twin: e.Twin, Size: e.Size, Time: e.Time})
				}
			}()
		}
	}
	wg.Wait()
	f.Close()
	// A copy that was taken back mustn't come again after a power cut, once nobody knows of it.
	for p, names := range on {
		if p == from || there(p) {
			if err := flushAll(p, names); err != nil {
				return notes, true, err
			}
		}
	}
	if len(left) == 0 {
		return notes, false, os.Remove(file)
	}
	tmp := file + ".new"
	os.Remove(tmp)
	j := &journal{dir: from}
	if j.f, err = os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600); err != nil {
		return notes, true, err
	}
	err = j.add(left)
	j.close()
	if err == nil {
		err = os.Rename(tmp, file)
	}
	return notes, true, err
}

// remove deletes a file if nobody has it open and it still is as the journal says. Whoever opens it at this moment gets it,
// and it stays.
func (e entry) remove(path, gone string) (again bool) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|noAtime, 0)
	if err != nil {
		return !errors.Is(err, fs.ErrNotExist)
	}
	defer drop(f)
	if hold(f) != nil {
		return true
	}
	// Only now is it certain that nobody changes it any more.
	s, err := fstat(f)
	if err != nil || s.Size != e.Size || syscall.TimespecToNsec(s.Mtim) != e.Time {
		return true
	}
	if path != gone && away(path, gone, s) != nil {
		return true
	}
	if !unwanted(f, grace) {
		if path != gone && link(gone, path, 0) == nil {
			os.Remove(gone)
		}
		return true
	}
	return os.Remove(gone) != nil
}

// aside gives a hidden file a name next to another one.
func aside(hidden, name string) (note string, again bool) {
	for k := 1; k < 100; k++ {
		if link(hidden, fmt.Sprintf("%s (original %d)", name, k), 0) == nil {
			os.Remove(hidden)
			return "it was changed in two places. The other one is next to it, with \"(original)\" in its name", false
		}
	}
	return "", true
}

// back gives a hidden file its name back.
func back(hidden, name string) (note string, again bool) {
	if err := link(hidden, name, 0); err != nil {
		return plain(err), true
	}
	return "", os.Remove(hidden) != nil
}

// mend puts one name in order. At most one of the two files has been written since, unless
// something was done to both of them.
func (e entry) mend(from Place, i int, went bool) (note string, again bool) {
	src, dst := from.at(e.Names[i]), e.To.at(e.Names[i])
	old, oldCopy := filepath.Join(filepath.Dir(src), e.Old[i]), filepath.Join(filepath.Dir(dst), e.Old[i])
	as := func(p string) (there, unchanged bool) {
		s, err := stat(p)
		if err != nil {
			return !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR), false
		}
		return true, s.Size == e.Size && syscall.TimespecToNsec(s.Mtim) == e.Time
	}
	if o, osame := as(oldCopy); o { // it was just being taken back
		d, _ := as(dst)
		switch {
		case osame:
			again = e.remove(oldCopy, oldCopy)
		case d:
			note, again = aside(oldCopy, dst)
		default:
			note, again = back(oldCopy, dst)
		}
		if note != "" || again {
			return note, again
		}
	}
	// The original loses its name only when the copy is safe. So a copy that isn't there
	// any more was deleted or replaced.
	{
		a, b := as(src)
		c, d := as(dst)
		e, f := as(old)
		trace("mend %s went %v src %v %v dst %v %v old %v %v", src, went, a, b, c, d, e, f)
	}
	if o, osame := as(old); o {
		d, dsame := as(dst)
		s, _ := as(src)
		if x, err := stat(src); err == nil {
			if y, err := stat(old); err == nil && same(x, y) { // it was just getting its name back
				os.Remove(old)
				o = false
			}
		}
		switch {
		case !o:
		case osame:
			again = e.remove(old, old)
		case !s && (!d || dsame): // written by a program that had opened it before
			note, again = back(old, src)
		default:
			note, again = aside(old, src)
		}
		if note != "" || again {
			return note, again
		}
	}
	d, dsame := as(dst)
	s, ssame := as(src)
	// Whatever is done here can be cut short as well, and has to look right afterwards. While
	// the original wasn't allowed to go, a lonely copy means that the original was deleted.
	undo := dsame && !went && !e.Twin
	switch {
	case s && d && ssame && !undo: // the copy is the newer one, or they are the same
		return "", e.remove(src, old)
	case d && dsame && !e.Twin && (s || !went): // the original was changed, or deleted
		return "", e.remove(dst, oldCopy)
	case s && d:
		if a, err := os.Open(src); err == nil {
			defer a.Close()
			if b, err := os.Open(dst); err == nil {
				defer b.Close()
				now, err := fstat(a)
				if err != nil {
					return "", true
				}
				// Some changes are made to both, such as shortening them.
				if ok, err := equal(a, b, func() bool { return false }); ok && err == nil {
					a.Close()
					e.Size, e.Time = now.Size, syscall.TimespecToNsec(now.Mtim)
					return "", e.remove(src, old)
				}
			}
		}
		return "it was changed in two places. Both files are there", false
	}
	return "", false
}
