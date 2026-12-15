package placement

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math/rand"
	"reflect"
	"slices"
	"strings"
	"testing"
)

var methods = []Method{HighWater, MostFree, FillUp}

func TestEqualFreeSpaceUsesLowestSlot(t *testing.T) {
	a := with(free(empty(tb, tb, tb), 300*gb, 300*gb, 300*gb), 3, "Media")
	for range 2 {
		for _, m := range methods {
			wantSlot(t, a, Share{Method: m, Split: SplitAny}, "Media/a", 1)
		}
		slices.Reverse(a.Disks) // the order given must not matter
	}
}

func TestHighWaterMarks(t *testing.T) {
	for _, c := range []struct {
		name        string
		sizes, free []int64
		want        int
	}{
		{"above the mark", []int64{1000, 1000}, []int64{501, 1000}, 1},
		{"exactly at the mark", []int64{1000, 1000}, []int64{500, 1000}, 2},
		{"both at the mark, so it halves", []int64{1000, 1000}, []int64{500, 500}, 1},
		{"steps down many times", []int64{1 << 40, 1 << 40}, []int64{3, 5}, 2}, // 5 > 4, 3 isn't
		{"one byte left", []int64{1 << 40, 1 << 40}, []int64{0, 1}, 2},
		{"odd size rounds down", []int64{1001, 1001}, []int64{500, 501}, 2},
		{"odd sizes", []int64{7777, 3331, 1013}, []int64{1944, 1945, 1013}, 2}, // marks 3888, 1944
		{"small disk before a big one", []int64{100, 1000}, []int64{100, 600}, 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			wantSlot(t, free(empty(c.sizes...), c.free...), anywhere, "Media", c.want)
		})
	}
}

func TestHighWaterCountsDisksOutsideTheShare(t *testing.T) {
	// 8 TB disk3 sets marks of 4, 2 and 1 TB. From disk1 and disk2 alone they'd be
	// 1.5 TB first, which would pick disk2.
	a := free(empty(3*tb, 3*tb, 8*tb), 1200*gb, 1600*gb, 8*tb)
	wantSlot(t, a, Share{Split: SplitAny, Disks: DiskSet{Exclude: []int{3}}}, "Media", 1)
}

func TestHighWaterRisesAfterDeleting(t *testing.T) {
	f := NewFS(empty(1000, 1000), map[string]Share{"Media": anywhere})
	f.Mkdir("Media")
	f.Create("Media/a", 500)
	f.Create("Media/b", 500)
	f.Create("Media/c", 100) // second pass, so back to disk1
	if w := f.Where("Media/c"); !slices.Equal(w, []int{1}) {
		t.Fatalf("c is on %v", w)
	}
	if err := f.Remove("Media/b"); err != nil {
		t.Fatal(err)
	}
	if c, err := f.Create("Media/d", 1); err != nil || c.Slot != 2 {
		t.Errorf("got %+v, %v", c, err)
	}
}

func TestNothingFits(t *testing.T) {
	a := with(empty(tb, tb), 1, "Media/a")
	for _, m := range methods {
		s := Share{Method: m, Split: SplitAny}
		wantCause(t, free(a, 0, 0), s, "Media/x", AllFull)
		s.MinFree = 10
		wantCause(t, free(a, 9, 9), s, "Media/x", BelowMinimum)
		wantSlot(t, free(a, 9, 10), s, "Media/x", 2) // exactly the minimum is enough
		// The one allowed disk is below the minimum, but splitting isn't what stops us.
		s.Disks = DiskSet{Include: []int{1}}
		wantCause(t, free(a, 9, tb), s, "Media/x", BelowMinimum)
		s.Disks = DiskSet{Include: []int{7}}
		wantCause(t, a, s, "Media/x", NoDiskAllowed)
	}
	wantCause(t, Array{}, anywhere, "Media", NoDiskAllowed)
}

func TestMinimumAmongDisksWithTheFolder(t *testing.T) {
	a := with(with(empty(tb, tb, tb), 1, "Media/a"), 2, "Media/a")
	s := Share{Split: 1, MinFree: 100}
	wantSlot(t, free(a, 50, 100, tb), s, "Media/a/x", 2) // prefer the one with room
	for m, want := range map[Method]int{HighWater: 2, MostFree: 2, FillUp: 1} {
		s.Method = m
		wantSlot(t, free(a, 50, 70, tb), s, "Media/a/x", want) // none has room
	}
	wantSlot(t, free(a, 0, 70, tb), s, "Media/a/x", 2) // a full disk never counts
}

func TestIncludeAndExclude(t *testing.T) {
	a := with(empty(tb, tb, tb, tb), 1, "Media/a")
	s := Share{Split: SplitAny, Disks: DiskSet{Include: []int{1, 2, 3}, Exclude: []int{1}}}
	wantSlot(t, a, s, "Media/a/x", 2) // on both lists: excluded
	a.Global = DiskSet{Include: []int{1, 3, 4}}
	wantSlot(t, a, s, "Media/a/x", 3) // both the share and the global lists apply
	a.Global = DiskSet{Exclude: []int{2, 3}}
	wantCause(t, a, s, "Media/a/x", NoDiskAllowed)
}

func TestExcludedDiskHoldsTheFolder(t *testing.T) {
	a := with(empty(tb, tb), 1, "Media/a")
	s := Share{Split: 1, Disks: DiskSet{Exclude: []int{1}}}
	wantCause(t, a, s, "Media/a/x", ParentBarred)
	wantSlot(t, a, s, "Media/b", 2)
	s.Split = 2
	wantSlot(t, a, s, "Media/a/x", 2)
	s.Split = SplitManual
	wantCause(t, a, s, "Media/b", ParentBarred)
}

func TestShareFolderCanGoAnywhere(t *testing.T) {
	for _, split := range []int{SplitAny, SplitManual, 1, 2} {
		wantSlot(t, free(empty(tb, tb), 0, tb), Share{Split: split}, "New", 2)
	}
}

func TestNoParent(t *testing.T) {
	a := with(empty(tb), 1, "Media")
	for _, p := range []string{"Media/a/x", "media/x", "Med/x"} { // names are case-sensitive
		if _, err := Choose(a, anywhere, p); !errors.Is(err, ErrNoParent) {
			t.Errorf("%s: %v", p, err)
		}
	}
}

func TestInvalid(t *testing.T) {
	ok := with(empty(tb), 1, "Media")
	for _, p := range []string{"", "/Media", "Media/", "Media//a", "Media/../x", "./Media"} {
		if _, err := Choose(ok, anywhere, p); !errors.Is(err, ErrInvalid) {
			t.Errorf("path %q: %v", p, err)
		}
	}
	for _, s := range []Share{{Split: -2}, {MinFree: -1}, {Method: 3}, {Method: -1}} {
		if _, err := Choose(ok, s, "Media/a"); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: %v", s, err)
		}
	}
	for _, d := range [][]Disk{{{Slot: 0}}, {{Slot: 1}, {Slot: 1}}, {{Slot: 1, Free: 1}}, {{Slot: 1, Size: 1, Free: -1}}} {
		if _, err := Choose(Array{Disks: d}, anywhere, "Media"); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: %v", d, err)
		}
	}
}

func TestFS(t *testing.T) {
	a := empty(100, 100)
	f := NewFS(a, map[string]Share{"Media": {Method: MostFree, Split: SplitAny}})
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(f.MkdirAll("Media/a/b"))
	must(f.MkdirAll("Media/a/b")) // again is fine
	_, err := f.Create("Media/a/b/x", 10)
	must(err)
	_, err = f.Create("Media/a/b/y", 10) // disk2 now has more free
	must(err)
	if w := f.Where("Media/a/b"); !slices.Equal(w, []int{1, 2}) {
		t.Errorf("folder is on %v", w)
	}
	for _, p := range []string{"Media/a/b/x", "Media/a"} {
		if _, err = f.Create(p, 1); !errors.Is(err, fs.ErrExist) {
			t.Errorf("%s twice: %v", p, err)
		}
	}
	if err = f.MkdirAll("Media/a/b/x/z"); !errors.Is(err, fs.ErrExist) {
		t.Errorf("folder inside a file: %v", err)
	}
	if err = f.Remove("Media/a"); !errors.Is(err, ErrInvalid) {
		t.Errorf("removing a full folder: %v", err)
	}
	must(f.Remove("Media/a/b/x"))
	must(f.Remove("Media/a/b/y"))
	must(f.Remove("Media/a/b"))
	if err = f.Remove("Media/a/b"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("removing twice: %v", err)
	}
	must(f.Use(1, 100))
	if err = f.Use(1, 1); !errors.Is(err, ErrInvalid) {
		t.Errorf("using a full disk: %v", err)
	}
	must(f.Use(1, -100))
	if d := f.Array().Disks; d[0].Free != 100 || d[1].Free != 100 {
		t.Errorf("space wasn't given back: %+v", d)
	}
	if a.Disks[0].Folders != nil {
		t.Error("the caller's disks changed")
	}
	if _, err = f.Create("Other/x", 1); !errors.Is(err, ErrInvalid) {
		t.Errorf("unknown share: %v", err)
	}
}

// obeys checks a result against the rules, written a different way from Choose:
// each disk is judged alone, then the winner is compared with every rival.
func obeys(a Array, s Share, path string, c Choice, err error) error {
	level := 0 // of the parent
	for _, r := range path {
		if r == '/' {
			level++
		}
	}
	tied := s.Split >= 0 && level > s.Split
	var can, roomy []Disk
	parentSeen := level == 0
	for _, d := range a.Disks {
		has := level > 0 && d.Folders[parentOf(path)]
		parentSeen = parentSeen || has
		in := func(l DiskSet) bool {
			return (l.Include == nil || slices.Contains(l.Include, d.Slot)) && !slices.Contains(l.Exclude, d.Slot)
		}
		if !in(s.Disks) || !in(a.Global) || d.Free == 0 || tied && !has {
			continue
		}
		can = append(can, d)
		if d.Free >= s.MinFree {
			roomy = append(roomy, d)
		}
	}
	if len(roomy) == 0 && tied {
		roomy = can
	}
	if !parentSeen {
		if !errors.Is(err, ErrNoParent) {
			return fmt.Errorf("no parent, but got %v", err)
		}
		return nil
	}
	if len(roomy) == 0 {
		if !errors.Is(err, ErrNoSpace) {
			return fmt.Errorf("nothing fits, but got disk%d, %v", c.Slot, err)
		}
		return nil
	}
	i := slices.IndexFunc(roomy, func(d Disk) bool { return d.Slot == c.Slot })
	if err != nil || i < 0 {
		return fmt.Errorf("got disk%d, %v; allowed %v", c.Slot, err, roomy)
	}
	var biggest int64
	for _, d := range a.Disks {
		biggest = max(biggest, d.Size)
	}
	// pass is how many times the mark must halve before this disk is above it.
	pass := func(d Disk) (n int) {
		for m := biggest / 2; d.Free <= m; m /= 2 {
			n++
		}
		return n
	}
	for _, d := range roomy {
		w, beaten := roomy[i], false
		first := d.Slot < w.Slot
		switch s.Method {
		case HighWater:
			beaten = pass(d) < pass(w) || pass(d) == pass(w) && first
		case MostFree:
			beaten = d.Free > w.Free || d.Free == w.Free && first
		case FillUp:
			beaten = first
		}
		if beaten {
			return fmt.Errorf("chose disk%d over disk%d", w.Slot, d.Slot)
		}
	}
	return nil
}

// replay turns numbers from next into operations, checking every placement, and
// returns a log of what happened.
func replay(next func(n int) int, ops int) (log []string, err error) {
	set := func(n int) (l DiskSet) {
		for i := 1; i <= n; i++ {
			switch next(8) {
			case 0, 1, 2:
				l.Include = append(l.Include, i)
			case 3:
				l.Exclude = append(l.Exclude, i)
			}
		}
		if next(2) == 0 {
			l.Include = nil
		}
		return l
	}
	a := Array{}
	n := 1 + next(6)
	for i := range n {
		size := int64(1 + next(5000))
		a.Disks = append(a.Disks, Disk{Slot: i + 1, Size: size, Free: int64(next(int(size) + 1))})
	}
	if next(4) == 0 {
		a.Global = set(n)
	}
	shares := map[string]Share{}
	for _, name := range []string{"A", "B"} {
		shares[name] = Share{Method: Method(next(3)), Split: next(5) - 1, MinFree: int64(next(3) * next(400)), Disks: set(n)}
	}
	f := NewFS(a, shares)
	for range ops {
		path := []string{"A", "B"}[next(2)]
		for range next(5) {
			path += "/" + string(rune('a'+next(3)))
		}
		for next(8) > 0 && parentOf(path) != "" && len(f.Where(parentOf(path))) == 0 {
			path = parentOf(path) // usually ask for something that can exist
		}
		bytes := int64(next(300))
		before := f.Array()
		isNew := len(f.Where(path)) == 0
		var c Choice
		var opErr error
		op := next(10)
		switch {
		case op < 3:
			c, opErr = f.Mkdir(path)
		case op < 7:
			c, opErr = f.Create(path, bytes)
		case op < 8:
			opErr = f.Remove(path)
		case op < 9:
			opErr = f.Resize(path, bytes)
		default:
			d := f.disk(1 + next(n))
			switch next(3) {
			case 0: // fill it
				opErr = f.Use(d.Slot, d.Free)
			case 1:
				opErr = f.Use(d.Slot, int64(next(600)-300))
			case 2: // a folder made by hand on one disk, which can be a disk the share may not use
				if _, isFile := f.files[path]; !isFile && (parentOf(path) == "" || len(f.Where(parentOf(path))) > 0) {
					f.array = with(f.array, d.Slot, path)
				}
			}
		}
		log = append(log, fmt.Sprint(op, path, bytes, c, opErr))

		if op < 7 && isNew && !errors.Is(opErr, ErrInvalid) {
			var e *NoSpaceError
			judged := opErr
			if errors.As(opErr, &e) && e.Cause == FileTooBig {
				judged = nil // the choice itself was made
			}
			name := path[:1]
			if err := obeys(before, shares[name], path, c, judged); err != nil {
				return log, fmt.Errorf("%s in %+v with %+v: %w", path, before, shares[name], err)
			}
			slices.Reverse(before.Disks)
			if again, _ := Choose(before, shares[name], path); judged == nil && again != c {
				return log, fmt.Errorf("%s: %+v, then %+v with the disks reversed", path, c, again)
			}
			if opErr == nil && !slices.Equal(f.Where(path), []int{c.Slot}) {
				return log, fmt.Errorf("%s: chose disk%d, but it's on %v", path, c.Slot, f.Where(path))
			}
		}
		if opErr != nil {
			slices.SortFunc(before.Disks, func(x, y Disk) int { return x.Slot - y.Slot })
			if !reflect.DeepEqual(before, f.Array()) {
				return log, fmt.Errorf("%s: failed with %v but changed something", path, opErr)
			}
		}
		for _, d := range f.array.Disks {
			if d.Free < 0 || d.Free > d.Size {
				return log, fmt.Errorf("disk%d has %d free of %d", d.Slot, d.Free, d.Size)
			}
			for p := range d.Folders {
				if up := parentOf(p); up != "" && !d.Folders[up] {
					return log, fmt.Errorf("disk%d has %s without its parent", d.Slot, p)
				}
			}
		}
	}
	return log, nil
}

func TestRandomOperations(t *testing.T) {
	outcomes := map[string]int{}
	for seed := range int64(500) {
		log, err := replay(rand.New(rand.NewSource(seed)).Intn, 200)
		if err != nil {
			t.Fatalf("seed %d, operation %d: %v", seed, len(log), err)
		}
		again, _ := replay(rand.New(rand.NewSource(seed)).Intn, 200)
		if !slices.Equal(log, again) {
			t.Fatalf("seed %d gave two different results", seed)
		}
		for _, l := range log {
			for _, want := range []Cause{NoDiskAllowed, ParentBarred, AllFull, BelowMinimum, FileTooBig,
				"lowest-numbered disk above", "most free space (", "lowest-numbered disk with room",
				"keeps it with its parent folder", "even though that is below", Cause(ErrNoParent.Error())} {
				if strings.Contains(l, string(want)) {
					outcomes[string(want)]++
				}
			}
		}
	}
	// The test means little unless every outcome came up often.
	if len(outcomes) != 11 || slices.Min(slices.Collect(maps.Values(outcomes))) < 50 {
		t.Errorf("outcomes too rare: %v", outcomes)
	}
	t.Log(outcomes)
}

func FuzzOperations(f *testing.F) {
	f.Add([]byte("disks and shares and files"))
	f.Add([]byte{5, 200, 10, 0, 3, 1, 2, 2, 250, 9, 0, 0, 4, 4, 1, 1, 7, 3, 3, 3, 3})
	f.Fuzz(func(t *testing.T, data []byte) {
		i := 0
		next := func(n int) int { // two bytes a number, then zeros
			v := 0
			for range 2 {
				if i < len(data) {
					v = v<<8 | int(data[i])
				}
				i++
			}
			return v % n
		}
		if log, err := replay(next, min(len(data)/8, 100)); err != nil {
			t.Fatalf("operation %d: %v", len(log), err)
		}
	})
}

func FuzzChoose(f *testing.F) {
	f.Add("Media/a", 1, 0, int64(5), int64(100), int64(50), int64(60))
	f.Fuzz(func(t *testing.T, path string, split, method int, minFree, size, free1, free2 int64) {
		a := Array{Disks: []Disk{{Slot: 1, Size: size, Free: free1}, {Slot: 2, Size: size, Free: free2}}}
		a = with(a, 2, parentOf(path))
		s := Share{Method: Method(method), Split: split, MinFree: minFree}
		c, err := Choose(a, s, path)
		if errors.Is(err, ErrInvalid) {
			return
		}
		if err := obeys(a, s, path, c, err); err != nil {
			t.Fatal(err)
		}
	})
}
