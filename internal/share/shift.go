package share

import (
	"cmp"
	"crypto/rand"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"arrayinspect/internal/mover"
)

// Shift asks for files to be moved between disks of the array, for example to empty one, or
// to have a folder on a single one. Files stay in their shares.
type Shift struct {
	From  []string `json:"from"`            // such as disk1
	Into  []string `json:"into"`            // or nothing: all others that the share may use
	Paths []string `json:"paths,omitempty"` // shares, or folders in them, such as Films/Alien; or nothing: all
}

// Bundle is what goes from one disk to another together.
type Bundle struct {
	Path  string `json:"path"`
	From  string `json:"from"`
	To    string `json:"to"`
	Files int    `json:"files"`
	Bytes int64  `json:"bytes"`
	loose bool   // only the files that are directly in this folder
}

// ShiftDisk is how full a disk is, and will be.
type ShiftDisk struct {
	Name  string `json:"name"`
	Bytes int64  `json:"bytes"`
	Used  int64  `json:"used"`
	Then  int64  `json:"then"`
}

// ShiftPlan says what will happen. Nothing has been moved yet.
type ShiftPlan struct {
	ID    string         `json:"id"`
	Made  time.Time      `json:"made"`
	Ask   Shift          `json:"ask"`
	Parts []Bundle       `json:"parts"`
	More  int            `json:"more"` // parts that aren't listed
	Files int            `json:"files"`
	Bytes int64          `json:"bytes"`
	Disks []ShiftDisk    `json:"disks"`
	Stay  []mover.Stayed `json:"stay"`
	Notes []string       `json:"notes"`
}

// Shifter moves files between disks of the array, with the mover's means: a copy is complete
// and safe on its disk before the first file is removed, and files that are open stay.
type Shifter struct {
	Shares *Manager
	Mover  *mover.Manager

	mu    sync.Mutex
	plan  *ShiftPlan
	whole []Bundle // all parts
	err   string
}

const (
	listed    = 500
	planLasts = time.Hour
)

// branch is a folder on one disk.
type branch struct {
	path  string
	files int   // all in it
	bytes int64 // likewise
	own   int   // files directly in it
	room  int64 // which they take
	kids  []*branch
}

// measure looks at everything below a folder. It counts a file with several names once.
func measure(dir, path string, known map[uint64]bool, stay *[]mover.Stayed, stop func() bool) (*branch, error) {
	if stop() {
		return nil, errors.New("it was stopped")
	}
	es, err := os.ReadDir(filepath.Join(dir, path))
	if err != nil {
		return nil, err
	}
	b := &branch{path: path}
	for _, e := range es {
		if strings.HasPrefix(e.Name(), mover.Secret) {
			continue
		}
		n := filepath.Join(path, e.Name())
		i, err := os.Lstat(filepath.Join(dir, n))
		if err != nil {
			continue // deleted meanwhile
		}
		switch s, _ := i.Sys().(*syscall.Stat_t); {
		case i.IsDir():
			k, err := measure(dir, n, known, stay, stop)
			if stop() {
				return nil, errors.New("it was stopped")
			} else if err != nil {
				*stay = append(*stay, mover.Stayed{Path: n, Why: err.Error()})
				continue
			}
			b.kids = append(b.kids, k)
			b.files, b.bytes = b.files+k.files, b.bytes+k.bytes
		case i.Mode().IsRegular() || i.Mode()&os.ModeSymlink != 0:
			b.files, b.own = b.files+1, b.own+1
			if s != nil && s.Nlink > 1 {
				if known[uint64(s.Ino)] {
					continue
				}
				known[uint64(s.Ino)] = true
			}
			b.bytes, b.room = b.bytes+takes(i), b.room+takes(i)
		default:
			*stay = append(*stay, mover.Stayed{Path: n, Why: "it's not a file, but something that only the program uses that made it"})
		}
	}
	return b, nil
}

// takes is the room that a file needs on its disk.
func takes(i os.FileInfo) int64 {
	if s, ok := i.Sys().(*syscall.Stat_t); ok {
		return max(int64(s.Blocks)*512, 0) + 4096
	}
	return i.Size() + 4096
}

// target is a disk that files go to.
type target struct {
	name        string
	free, spare int64
}

// best is the disk with the most room, if this fits there.
func best(ts []*target, bytes int64) *target {
	var b *target
	for _, t := range ts {
		if t.free-bytes >= t.spare && (b == nil || t.free > b.free) {
			b = t
		}
	}
	return b
}

// spread finds a disk for a folder. If it fits on none, its parts may go to different ones.
func spread(b *branch, dir, from string, ts []*target, add func(Bundle), stay func(path, why string)) {
	if b.files == 0 && len(b.kids) == 0 {
		if t := best(ts, 0); t != nil {
			add(Bundle{Path: b.path, From: from, To: t.name})
		}
		return
	}
	if t := best(ts, b.bytes); t != nil {
		t.free -= b.bytes
		add(Bundle{b.path, from, t.name, b.files, b.bytes, false})
		return
	}
	slices.SortStableFunc(b.kids, func(x, y *branch) int { return cmp.Compare(y.bytes, x.bytes) })
	for _, k := range b.kids {
		spread(k, dir, from, ts, add, stay)
	}
	if b.own == 0 {
		return
	}
	if t := best(ts, b.room); t != nil {
		t.free -= b.room
		add(Bundle{b.path, from, t.name, b.own, b.room, true})
		return
	}
	es, _ := os.ReadDir(filepath.Join(dir, b.path))
	var files []os.FileInfo
	for _, e := range es {
		if i, err := e.Info(); err == nil && !i.IsDir() && !strings.HasPrefix(e.Name(), mover.Secret) {
			files = append(files, i)
		}
	}
	slices.SortStableFunc(files, func(x, y os.FileInfo) int { return cmp.Compare(takes(y), takes(x)) })
	for _, i := range files {
		n, size := filepath.Join(b.path, i.Name()), takes(i)
		if t := best(ts, size); t != nil {
			t.free -= size
			add(Bundle{n, from, t.name, 1, size, false})
		} else {
			stay(n, ErrFull.Error())
		}
	}
}

func few(total int64) int64 { return min(spare, total/50) }

// check says what is wrong with a wish, and puts it in order.
func (x *Shift) check(st Storage, shares map[string]Share) error {
	if !st.Array {
		return errors.New("the array isn't started")
	}
	disk := func(n string) bool {
		return slices.ContainsFunc(st.Disks, func(d Disk) bool { return fmt.Sprintf("disk%d", d.Slot) == n })
	}
	if len(x.From) == 0 {
		return errors.New("choose the disks that files come from")
	}
	for _, n := range slices.Concat(x.From, x.Into) {
		if !disk(n) {
			return fmt.Errorf("%q isn't a disk of the array that can be used now", n)
		}
	}
	for _, n := range x.From {
		if slices.Contains(x.Into, n) {
			return fmt.Errorf("files can't go from %s to %s", n, n)
		}
	}
	var paths []string
	for _, p := range x.Paths {
		c := filepath.Clean(strings.TrimPrefix(p, "/mnt/user/"))
		top, _, _ := strings.Cut(c, "/")
		if c == "." || c != strings.TrimSuffix(strings.TrimPrefix(p, "/mnt/user/"), "/") || strings.HasPrefix(c, "/") || top == ".." {
			return fmt.Errorf("%q isn't a folder in a share", p)
		}
		if _, ok := shares[top]; !ok {
			return fmt.Errorf("there is no share %q", top)
		}
		paths = append(paths, c)
	}
	if len(paths) == 0 {
		paths = slices.Sorted(maps.Keys(shares))
	}
	slices.Sort(paths)
	x.Paths = nil
	for _, p := range paths { // a folder in one that is named already is there twice
		if !slices.ContainsFunc(x.Paths, func(q string) bool { return p == q || strings.HasPrefix(p, q+"/") }) {
			x.Paths = append(x.Paths, p)
		}
	}
	return nil
}

// all are the shares, also those that are only folders so far.
func (h *Shifter) all() (map[string]Share, error) {
	ss, _, err := h.Shares.List()
	out := map[string]Share{}
	for _, s := range ss {
		out[s.Name] = s.Share
	}
	return out, err
}

// allowed says whether new files of a share may go to a disk.
func (m *Manager) allowed(s Share, disk int) bool {
	m.mu.Lock()
	care := m.care
	m.mu.Unlock()
	n := fmt.Sprintf("disk%d", disk)
	return (len(s.Place.Include) == 0 || slices.Contains(s.Place.Include, n)) && !slices.Contains(s.Place.Exclude, n) &&
		(len(care.Include) == 0 || slices.Contains(care.Include, disk)) && !slices.Contains(care.Exclude, disk)
}

// work makes a plan.
func (h *Shifter) work(x Shift, stop func() bool) (*ShiftPlan, []Bundle, error) {
	st := h.Shares.Storage()
	shares, err := h.all()
	if err != nil {
		return nil, nil, err
	}
	all := len(x.Paths) == 0
	if err := x.check(st, shares); err != nil {
		return nil, nil, err
	}
	p := &ShiftPlan{ID: rand.Text(), Ask: x, Parts: []Bundle{}, Disks: []ShiftDisk{}, Stay: []mover.Stayed{}, Notes: []string{}}
	dirs, ts := map[string]string{}, map[string]*target{}
	for _, d := range st.Disks {
		n := fmt.Sprintf("disk%d", d.Slot)
		total, free, err := h.Shares.Host.Free(d.Dir)
		if err != nil {
			return nil, nil, err
		}
		dirs[n], ts[n] = d.Dir, &target{n, free, few(total)}
		p.Disks = append(p.Disks, ShiftDisk{n, total, total - free, total - free})
	}
	var whole []Bundle
	disk := func(n string) *ShiftDisk {
		return &p.Disks[slices.IndexFunc(p.Disks, func(d ShiftDisk) bool { return d.Name == n })]
	}
	add := func(b Bundle) {
		whole = append(whole, b)
		p.Files, p.Bytes = p.Files+b.Files, p.Bytes+b.Bytes
		disk(b.From).Then -= b.Bytes
		disk(b.To).Then += b.Bytes
	}
	stay := func(path, why string) { p.Stay = append(p.Stay, mover.Stayed{Path: path, Why: why}) }
	for _, from := range x.From {
		known := map[uint64]bool{}
		for _, path := range x.Paths {
			if i, err := os.Lstat(filepath.Join(dirs[from], path)); err != nil || !i.IsDir() {
				continue
			}
			top, _, _ := strings.Cut(path, "/")
			var into []*target
			for i, d := range p.Disks {
				ok := h.Shares.allowed(shares[top], st.Disks[i].Slot)
				switch {
				case slices.Contains(x.From, d.Name) || len(x.Into) > 0 && !slices.Contains(x.Into, d.Name) || len(x.Into) == 0 && !ok:
					continue
				case !ok:
					if note := fmt.Sprintf("by its own settings, the share %s doesn't use %s", top, d.Name); !slices.Contains(p.Notes, note) {
						p.Notes = append(p.Notes, note)
					}
				}
				into = append(into, ts[d.Name])
			}
			if len(into) == 0 {
				stay(path, "the share may not use any other disk")
				continue
			}
			b, err := measure(dirs[from], path, known, &p.Stay, stop)
			if err != nil {
				return nil, nil, err
			}
			spread(b, dirs[from], from, into, add, stay)
		}
		if all {
			es, _ := os.ReadDir(dirs[from])
			for _, e := range es {
				if _, ok := shares[e.Name()]; !ok && e.Name() != "lost+found" && !strings.HasPrefix(e.Name(), ".") {
					stay(from+"/"+e.Name(), "it doesn't belong to a share")
				}
			}
		}
	}
	p.Made = time.Now()
	p.Parts = append(p.Parts, whole[:min(len(whole), listed)]...)
	p.More = len(whole) - len(p.Parts)
	if len(p.Stay) > listed {
		p.Stay = p.Stay[:listed]
	}
	return p, whole, nil
}

// Plan begins to look at what would have to be moved. That takes a while on a full disk.
func (h *Shifter) Plan(x Shift) error {
	check := x
	shares, err := h.all()
	if err != nil {
		return err
	}
	if err := check.check(h.Shares.Storage(), shares); err != nil {
		return &mover.Refused{Why: err.Error()}
	}
	return h.Mover.Look("plan", func(stop func() bool) {
		h.mu.Lock()
		h.plan, h.whole, h.err = nil, nil, ""
		h.mu.Unlock()
		p, whole, err := h.work(x, stop)
		h.mu.Lock()
		defer h.mu.Unlock()
		if err != nil {
			h.err = err.Error()
			return
		}
		h.plan, h.whole = p, whole
	})
}

// State is the latest plan, or why there is none.
func (h *Shifter) State() (*ShiftPlan, string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.plan != nil && time.Since(h.plan.Made) > planLasts {
		h.plan, h.whole = nil, nil
	}
	return h.plan, h.err
}

// Forget removes the plan.
func (h *Shifter) Forget() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.plan, h.whole, h.err = nil, nil, ""
}

// Start carries it out.
func (h *Shifter) Start(id string) error {
	p, _ := h.State()
	h.mu.Lock()
	defer h.mu.Unlock()
	if p == nil || p.ID != id || h.plan != p {
		return &mover.Refused{Why: "this plan is too old. Make it again"}
	}
	if len(h.whole) == 0 {
		return &mover.Refused{Why: "there is nothing to move"}
	}
	whole := h.whole
	if err := h.Mover.Shift("disks", p.Bytes, func() ([]mover.Route, []mover.Stayed) { return h.routes(p.Ask, whole) }); err != nil {
		return err
	}
	h.plan, h.whole = nil, nil
	return nil
}

// routes turns the plan into what the mover understands.
func (h *Shifter) routes(x Shift, whole []Bundle) (out []mover.Route, not []mover.Stayed) {
	st := h.Shares.Storage()
	disks := map[string]mover.Place{}
	for _, d := range (Storage{Disks: st.Disks}).Places() {
		disks[d.Name] = d
	}
	for _, from := range x.From {
		to, loose, into := map[string]mover.Place{}, map[string]mover.Place{}, []mover.Place{}
		for _, b := range whole {
			d, ok := disks[b.To]
			if b.From != from {
				continue
			} else if !ok {
				not = append(not, mover.Stayed{Path: b.Path, Why: b.To + " isn't there any more"})
				continue
			}
			if b.loose {
				loose[b.Path] = d
			} else {
				to[b.Path] = d
			}
			if !slices.Contains(into, d) {
				into = append(into, d)
			}
		}
		source, ok := disks[from]
		if !ok || len(into) == 0 {
			continue
		}
		pick := func(path string, size int64) (mover.Place, error) {
			d, ok := to[path]
			if !ok {
				d, ok = loose[filepath.Dir(path)]
			}
			for p := filepath.Dir(path); !ok && p != "."; p = filepath.Dir(p) {
				d, ok = to[p]
			}
			if !ok {
				return mover.Place{}, errors.New("it wasn't there yet when the plan was made, or has no room")
			}
			total, free, err := h.Shares.Host.Free(d.Dir)
			if err != nil {
				return d, err
			} else if free-size < few(total) {
				return d, ErrFull
			}
			return d, nil
		}
		for _, p := range x.Paths {
			if slices.ContainsFunc(whole, func(b Bundle) bool { return b.From == from && (b.Path == p || strings.HasPrefix(b.Path, p+"/")) }) {
				out = append(out, mover.Route{Share: p, From: []mover.Place{source}, Into: into, Others: st.Places(), To: pick, Whole: true})
			}
		}
	}
	return out, not
}
