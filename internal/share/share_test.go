package share

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func refuses(t *testing.T, want string, err error) {
	t.Helper()
	var r *Refused
	if !errors.As(err, &r) || !strings.Contains(err.Error(), want) {
		t.Errorf("got %v, want a refusal with %q", err, want)
	}
}

// Every storage mode, allocation method and split level of Unraid, and what isn't known.
func TestFromUnraid(t *testing.T) {
	dir := t.TempDir()
	must(t, os.MkdirAll(dir+"/config/shares", 0o755))
	put := func(name string, lines ...string) {
		must(t, os.WriteFile(dir+"/config/"+name, []byte("# Generated settings:\r\n"+strings.Join(lines, "\r\n")+"\r\n"), 0o644))
	}
	put("share.cfg", `shareUserInclude=""`, `shareUserExclude="disk4,disk5"`)
	usual := []string{`shareAllocator="highwater"`, `shareSplitLevel=""`, `shareFloor="0"`, `shareInclude=""`, `shareExclude=""`, `shareCachePool2=""`}
	cfg := func(name string, lines ...string) { put("shares/"+name+".cfg", append(usual, lines...)...) }
	cfg("array only", `shareUseCache="no"`, `shareCachePool="cache"`, `shareComment="Films = fun"`)
	cfg("first", `shareUseCache="yes"`, `shareCachePool="fast"`, `shareAllocator="mostfree"`, `shareSplitLevel="2"`, `shareFloor="50000000"`)
	cfg("back", `shareUseCache="prefer"`, `shareCachePool="fast"`, `shareAllocator="fillup"`, `shareSplitLevel="0"`, `shareInclude="disk1,disk2"`)
	cfg("only", `shareUseCache="only"`, `shareCachePool=""`, `shareExclude="disk3"`)
	cfg("two pools", `shareUseCache="yes"`, `shareCachePool="fast"`, `shareCachePool2="slow"`, `shareInclude="disk1,disk2"`, `shareExclude="disk2"`)
	cfg("odd", `shareUseCache="maybe"`, `shareAllocator="dice"`, `shareSplitLevel="x"`, `shareFloor="much"`)
	cfg("user", `shareUseCache="no"`)
	put("shares/._first.cfg", "rubbish")
	o, err := FromUnraid(dir)
	must(t, err)
	p := func(first, second, mover, alloc, split, free string, in, ex []string) Place {
		return Place{first, second, mover, alloc, split, free, append([]string{}, in...), append([]string{}, ex...)}
	}
	want := map[string]Place{
		"array only": p("array", "none", "off", "high-water", "any", "0", nil, nil),
		"first":      p("pool:fast", "array", "to-secondary", "most-free", "2", "51200000000", nil, nil),
		"back":       p("pool:fast", "array", "to-primary", "fill-up", "manual", "0", []string{"disk1", "disk2"}, nil),
		"only":       p("pool:cache", "none", "off", "high-water", "any", "0", nil, []string{"disk3"}),
		"two pools":  p("pool:fast", "pool:slow", "to-secondary", "high-water", "any", "0", []string{"disk1"}, nil),
		"odd":        p("array", "none", "off", "high-water", "any", "0", nil, nil),
	}
	if len(o.Shares) != len(want) {
		t.Errorf("%d shares", len(o.Shares))
	}
	for _, s := range o.Shares {
		if !reflect.DeepEqual(s.Place, want[s.Name]) {
			t.Errorf("%s:\n%+v, want\n%+v", s.Name, s.Place, want[s.Name])
		}
		b, err := encode(s)
		must(t, err)
		if back, err := decode(b); err != nil || !reflect.DeepEqual(back, s) {
			t.Errorf("%v: %+v, want %+v", err, back, s)
		}
	}
	if o.Shares[0].Comment != "Films = fun" || !slices.Equal(o.Exclude, []string{"disk4", "disk5"}) || len(o.Include) > 0 {
		t.Errorf("%+v", o)
	}
	notes := strings.Join(o.Notes, "\n")
	for _, w := range []string{"odd: its storage setting", "odd: its allocation", "odd: its split", "odd: its minimum", "user: left out"} {
		if !strings.Contains(notes, w) {
			t.Errorf("no note %q in\n%s", w, notes)
		}
	}
	if len(o.Notes) != 5 {
		t.Errorf("%q", o.Notes)
	}
	if _, err := FromUnraid(t.TempDir()); err == nil {
		t.Error("an empty folder")
	}
}

func TestRules(t *testing.T) {
	for _, n := range []string{"", ".x", "a/b", "disk1", "User", "x ", "a:b", "x.", "global", "a\nb", "100%"} {
		if (Share{Name: n, Place: Usual("").Place}).Valid() == nil {
			t.Errorf("%q is taken as a name", n)
		}
	}
	for _, n := range []string{"Media", "TV shows", "Fotos für Oma", "diskette", "a.b"} {
		must(t, Usual(n).Valid())
	}
	for why, f := range map[string]func(*Place){
		"needs a first place":    func(p *Place) { p.Primary = "none" },
		"isn't a place":          func(p *Place) { p.Primary = "pool:" },
		"are the same":           func(p *Place) { p.Primary, p.Secondary = "pool:a", "pool:a" },
		"can't have a second":    func(p *Place) { p.Secondary = "pool:a" },
		"nothing to do":          func(p *Place) { p.Mover = "to-secondary" },
		"for the mover":          func(p *Place) { p.Mover = "x" },
		"way to choose":          func(p *Place) { p.Allocation = "x" },
		"split level":            func(p *Place) { p.SplitLevel = "0" },
		"isn't a size":           func(p *Place) { p.MinimumFree = "-1" },
		"choose either":          func(p *Place) { p.Include, p.Exclude = []string{"disk1"}, []string{"disk2"} },
		"isn't a disk of the ar": func(p *Place) { p.Include = []string{"disk29"} },
	} {
		s := Usual("x")
		if f(&s.Place); s.Valid() == nil || !strings.Contains(s.Valid().Error(), why) {
			t.Errorf("%q: %v", why, s.Valid())
		}
	}
	for s, n := range map[string]int64{"0": 0, "50GB": 50e9, "1.5 tb": 15e11, "2KiB": 2048, "4345613516": 4345613516} {
		if x, err := Size(s); err != nil || x != n {
			t.Errorf("%s: %d, %v", s, x, err)
		}
	}
}

// toy shows nothing, but remembers what it was told.
type toy struct {
	dirs  []string
	rules string
	free  map[string]int64
}

func (h *toy) Show(dirs []string, rules string) error {
	h.dirs, h.rules = slices.Clone(dirs), rules
	return nil
}
func (h *toy) Free(dir string) (int64, int64, error) { return 1 << 40, h.free[filepath.Base(dir)], nil }
func (h *toy) Make(dir string) error                 { return os.Mkdir(dir, 0o777) }
func (h *toy) Remove(dir string) error               { return os.Remove(dir) }
func (h *toy) Rename(dir, to string) error           { return os.Rename(dir, to) }
func (h *toy) Where() string                         { return "/mnt/user" }

func world(t *testing.T) (*Manager, *toy, *Storage) {
	top := t.TempDir()
	st := &Storage{Array: true, Pools: []Pool{{"cache", top + "/cache", 1 << 30}}}
	h := &toy{free: map[string]int64{"cache": 1 << 38}}
	must(t, os.Mkdir(top+"/cache", 0o755))
	for i := 1; i < 4; i++ {
		d := fmt.Sprintf("disk%d", i)
		must(t, os.Mkdir(top+"/"+d, 0o755))
		st.Disks = append(st.Disks, Disk{i, top + "/" + d})
		h.free[d] = int64(i) << 38
	}
	m := &Manager{Dir: top + "/shares", Persist: func() error { return nil }, Storage: func() Storage { return *st }, Host: h}
	m.Load()
	return m, h, st
}

func find(t *testing.T, m *Manager, name string) Seen {
	t.Helper()
	ss, faults, err := m.List()
	must(t, err)
	if len(faults) > 0 {
		t.Errorf("%q", faults)
	}
	for _, s := range ss {
		if s.Name == name {
			return s
		}
	}
	return Seen{}
}

func TestManager(t *testing.T) {
	m, h, st := world(t)
	media := Usual("Media")
	media.Place.Allocation = "most-free"
	must(t, m.Set(media))
	if s := find(t, m, "Media"); !s.Set || !s.Ready || !slices.Equal(s.On, []string{"disk3"}) {
		t.Errorf("%+v", s)
	}
	if !strings.Contains(h.rules, "share\tMedia\tmostfree\t-1\t0\tarray\t-\tdisk1\tdisk2\tdisk3\n") || len(h.dirs) != 4 || filepath.Base(h.dirs[0]) != "cache" {
		t.Errorf("%q %q", h.rules, h.dirs)
	}
	apps := Usual("apps")
	apps.Place.Primary = "pool:cache"
	must(t, m.Set(apps))
	if s := find(t, m, "apps"); !slices.Equal(s.On, []string{"cache"}) {
		t.Errorf("%+v", s)
	}
	refuses(t, "can't tell them apart", m.Set(Usual("media")))
	refuses(t, "name of a pool", m.Set(Usual("Cache")))
	lost := Usual("lost")
	lost.Place.Primary = "pool:gone"
	refuses(t, "no open pool", m.Set(lost))

	// A folder that someone made is a share too.
	must(t, os.Mkdir(st.Disks[0].Dir+"/found", 0o755))
	must(t, os.Mkdir(st.Disks[0].Dir+"/.hidden", 0o755))
	if s := find(t, m, "found"); s.Set || !s.Ready || s.Place.Primary != "array" {
		t.Errorf("%+v", s)
	}
	if find(t, m, ".hidden").Exists {
		t.Error("hidden folders are shown")
	}

	// Files that were on several disks are still there after renaming.
	must(t, os.Mkdir(st.Disks[0].Dir+"/Media", 0o755))
	must(t, os.WriteFile(st.Disks[0].Dir+"/Media/film", nil, 0o644))
	refuses(t, "isn't empty", m.Remove("Media"))
	refuses(t, "in use", m.Rename("Media", "found"))
	if runtime.GOOS == "linux" { // a Mac's folders don't tell these apart
		must(t, m.Rename("Media", "media"))
		must(t, m.Rename("media", "Media"))
	}
	must(t, m.Rename("Media", "Films"))
	m.Load()
	if s := find(t, m, "Films"); !s.Set || s.Place.Allocation != "most-free" || !slices.Equal(s.On, []string{"disk1", "disk3"}) {
		t.Errorf("%+v", s)
	}
	if s := find(t, m, "Media"); s.Set || s.Exists {
		t.Errorf("%+v", s)
	}
	must(t, os.Remove(st.Disks[0].Dir+"/Films/film"))
	must(t, m.Remove("Films"))
	must(t, m.Remove("found"))
	refuses(t, "there is no share", m.Remove("found"))

	// Without its pool a share isn't ready, and can't be removed.
	ps := st.Pools
	st.Pools = nil
	if known, why := m.Standing("apps"); !known || !strings.Contains(why, "pool cache") {
		t.Error(known, why)
	}
	refuses(t, "isn't open", m.Remove("apps"))
	must(t, m.Sync())
	if len(h.dirs) != 3 || !strings.Contains(h.rules, "pool\tcache\t0\n") {
		t.Errorf("%q %q", h.dirs, h.rules)
	}
	st.Pools = ps

	// While a disk is being unmounted it isn't shown, and afterwards it is again.
	done := m.Leave(st.Disks[1].Dir)
	must(t, m.Sync())
	if len(h.dirs) != 3 {
		t.Errorf("%q", h.dirs)
	}
	done()
	if must(t, m.Sync()); len(h.dirs) != 4 {
		t.Errorf("%q", h.dirs)
	}

	// The stick fails: nothing changes.
	m.Persist = func() error { return errors.New("no stick") }
	apps.Comment = "new"
	if err := m.Set(apps); err == nil || find(t, m, "apps").Comment != "" {
		t.Error("it was changed:", err)
	}
	if err := m.Remove("apps"); err == nil {
		t.Error("it was removed")
	}
	m.Load()
	if s := find(t, m, "apps"); !s.Set || s.Comment != "" {
		t.Errorf("%+v", s)
	}
	m.Persist = func() error { return nil }
	must(t, os.WriteFile(m.Dir+"/bad.toml", []byte("schema = 1\nname = \"bad\"\nwrong = 1\n"), 0o644))
	m.Load()
	if _, faults, _ := m.List(); len(faults) != 1 || !strings.Contains(faults[0], "wrong") {
		t.Errorf("%q", faults)
	}
}

// Sizes are only counted on request, per disk, and several names of one file count once.
func TestMeasure(t *testing.T) {
	m, h, st := world(t)
	h.free = map[string]int64{}
	var want int64
	for i, d := range st.Disks {
		os.MkdirAll(filepath.Join(d.Dir, "Films", "a"), 0o755)
		f := filepath.Join(d.Dir, "Films", "a", "one")
		must(t, os.WriteFile(f, make([]byte, 64<<10*(i+1)), 0o644))
		must(t, os.Link(f, f+"-again"))
		h.free[filepath.Base(d.Dir)] = 1000
		want++
	}
	if x := find(t, m, "Films"); x.Size != nil || x.Free < 1000*want {
		t.Fatalf("%+v", x)
	}
	if m.Measure([]string{"nothing"}) == nil {
		t.Error("there is no such share")
	}
	must(t, m.Measure(nil))
	var x Seen
	for range 200 {
		if x = find(t, m, "Films"); x.Size != nil && x.Size.Now == "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if x.Size == nil || x.Size.Files != want || int64(len(x.Size.On)) != want || x.Size.Ended.IsZero() {
		t.Fatalf("%+v", x.Size)
	}
	if n := x.Size.On[0].Bytes; n < 64<<10 || n > 128<<10 {
		t.Error("one file was counted twice: ", n)
	}
	// Somebody takes a disk away: it's left alone.
	done := m.Leave(st.Disks[0].Dir)
	must(t, m.Measure([]string{"Films"}))
	for range 200 {
		if x = find(t, m, "Films"); x.Size.Now == "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	done()
	if x.Size.Why == "" || x.Size.Files != want-1 {
		t.Errorf("%+v", x.Size)
	}
}

// The server's own folder is listed, but never shared on the network.
func TestSystemShare(t *testing.T) {
	m, _, st := world(t)
	must(t, os.Mkdir(st.Pools[0].Dir+"/system", 0o755))
	if s := find(t, m, System); !s.System || !s.Exists || s.SMB.Export != "no" || s.NFS.Export != "no" {
		t.Errorf("%+v", s)
	}
	s := Usual(System)
	s.Place.Primary = "pool:cache"
	s.SMB.Export = "yes"
	refuses(t, "isn't shared on the network", m.Set(s))
	s.SMB.Export = "no"
	must(t, m.Set(s))
	refuses(t, "keeps its name", m.Rename(System, "other"))
	m.mu.Lock()
	x := m.shares[System]
	x.SMB.Export = "yes" // as from older settings
	m.shares[System] = x
	m.mu.Unlock()
	if slices.ContainsFunc(m.Served(), func(s Share) bool { return s.Name == System }) {
		t.Error("served")
	}
}
