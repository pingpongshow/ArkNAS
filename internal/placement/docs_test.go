package placement

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// Examples from Unraid's own pages, then from posts on its forum. Comments on
// each test give the source:
//
//	DOCS     https://docs.unraid.net/unraid-os/using-unraid-to/manage-storage/shares/
//	OLD DOCS https://web.archive.org/web/20240110202700/https://docs.unraid.net/unraid-os/manual/shares/user-shares/
//
// Forum posts are secondary evidence. "Staff" means the author is shown there as
// an administrator. Moderators are volunteers.

const (
	gb = int64(1e9)
	tb = 1000 * gb
)

// empty makes empty disks numbered from 1.
func empty(sizes ...int64) Array {
	var a Array
	for i, n := range sizes {
		a.Disks = append(a.Disks, Disk{Slot: i + 1, Size: n, Free: n})
	}
	return a
}

// with puts folders, and their parents, on a disk.
func with(a Array, slot int, folders ...string) Array {
	a = copyArray(a)
	for i := range a.Disks {
		if a.Disks[i].Slot == slot {
			for _, p := range folders {
				for ; p != ""; p = parentOf(p) {
					a.Disks[i].Folders[p] = true
				}
			}
		}
	}
	return a
}

func free(a Array, bytes ...int64) Array {
	a = copyArray(a)
	for i, n := range bytes {
		a.Disks[i].Free = n
	}
	return a
}

func wantSlot(t *testing.T, a Array, s Share, path string, slot int) {
	t.Helper()
	c, err := Choose(a, s, path)
	if err != nil || c.Slot != slot {
		t.Errorf("%s: got disk%d (%s), %v; want disk%d", path, c.Slot, c.Reason, err, slot)
	} else if !strings.HasPrefix(c.Reason, fmt.Sprintf("disk%d: ", slot)) {
		t.Errorf("%s: odd reason %q", path, c.Reason)
	}
}

func wantCause(t *testing.T, a Array, s Share, path string, cause Cause) {
	t.Helper()
	c, err := Choose(a, s, path)
	var e *NoSpaceError
	if !errors.As(err, &e) || !errors.Is(err, ErrNoSpace) || e.Cause != cause {
		t.Errorf("%s: got disk%d, %v; want %q", path, c.Slot, err, cause)
	}
}

// step is a run of writes: this disk, until this much is free.
type step struct {
	slot int
	free int64
}

// fill writes equal files until each step is done, and checks the order.
func fill(t *testing.T, a Array, s Share, file int64, steps ...step) *FS {
	t.Helper()
	f := NewFS(a, map[string]Share{"Media": s})
	if _, err := f.Mkdir("Media"); err != nil {
		t.Fatal(err)
	}
	n := 0
	for i, st := range steps {
		for f.disk(st.slot).Free > st.free {
			c, err := f.Create(fmt.Sprintf("Media/%d", n), file)
			if err != nil || c.Slot != st.slot {
				t.Fatalf("step %d, file %d: got %+v, %v; want disk%d", i+1, n, c, err, st.slot)
			}
			n++
		}
	}
	return f
}

var anywhere = Share{Split: SplitAny}

// DOCS, High-Water, "Example with 8TB, 3TB, and 2TB drives". The disk order
// within a pass, and the pattern carrying on below 1 TB, are from OLD DOCS.
func TestDocsHighWater8_3_2(t *testing.T) {
	fill(t, empty(8*tb, 3*tb, 2*tb), anywhere, 50*gb,
		step{1, 4 * tb},
		step{1, 2 * tb}, step{2, 2 * tb},
		step{1, 1 * tb}, step{2, 1 * tb}, step{3, 1 * tb},
		step{1, 500 * gb}, step{2, 500 * gb}, step{3, 500 * gb},
		step{1, 250 * gb}, step{2, 250 * gb}, step{3, 250 * gb})
}

// DOCS, Most-Free: each new file goes to the disk with the most free space.
func TestDocsMostFree(t *testing.T) {
	s := Share{Method: MostFree, Split: SplitAny}
	a := with(empty(8*tb, 3*tb, 2*tb), 1, "Media")
	wantSlot(t, free(a, 1*tb, 1500*gb, 2*tb), s, "Media/a", 3)
	wantSlot(t, free(a, 1*tb, 1500*gb, 1400*gb), s, "Media/a", 2)
	// It keeps switching once disks are level, which is the cost the docs describe.
	f := NewFS(free(a, 1000*gb, 1000*gb, 1000*gb), map[string]Share{"Media": s})
	var got []int
	for i := range 6 {
		c, err := f.Create(fmt.Sprintf("Media/%d", i), gb)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, c.Slot)
	}
	if !slices.Equal(got, []int{1, 2, 3, 1, 2, 3}) {
		t.Errorf("got %v", got)
	}
}

// DOCS, Fill-Up: disks in number order, each until it reaches the minimum free
// space. The 8 GB file and 16 GB minimum are the example under Minimum free space.
func TestDocsFillUp(t *testing.T) {
	s := Share{Method: FillUp, Split: SplitAny, MinFree: 16 * gb}
	f := fill(t, empty(80*gb, 160*gb, 80*gb), s, 8*gb, step{1, 8 * gb}, step{2, 8 * gb}, step{3, 8 * gb})
	if _, err := f.Create("Media/last", 1); !errors.Is(err, ErrNoSpace) {
		t.Errorf("all below the minimum: %v", err)
	}
}

// DOCS, Fill-Up caution and "How it works" under Minimum free space: without a
// minimum, a disk is picked with no idea of the file's size and the write fails.
func TestDocsFillUpWithoutMinimumGivesDiskFull(t *testing.T) {
	a := with(free(empty(100*gb, 100*gb), 5*gb, 100*gb), 1, "Media")
	f := NewFS(a, map[string]Share{"Media": {Method: FillUp, Split: SplitAny}})
	c, err := f.Create("Media/file.eg", 8*gb)
	var e *NoSpaceError
	if c.Slot != 1 || !errors.As(err, &e) || e.Cause != FileTooBig {
		t.Errorf("got %+v, %v", c, err)
	}
	f = NewFS(a, map[string]Share{"Media": {Method: FillUp, Split: SplitAny, MinFree: 16 * gb}})
	if c, err = f.Create("Media/file.eg", 8*gb); err != nil || c.Slot != 2 {
		t.Errorf("with a minimum: got %+v, %v", c, err)
	}
}

// DOCS, Minimum free space, for every method: a disk below it gets nothing new.
func TestDocsMinimumFreeSpace(t *testing.T) {
	a := with(free(empty(8*tb, 100*gb), 49*gb, 60*gb), 1, "Media")
	for _, m := range []Method{HighWater, MostFree, FillUp} {
		wantSlot(t, a, Share{Method: m, Split: SplitAny, MinFree: 50 * gb}, "Media/a", 2)
	}
}

// DOCS, Limitations: growing an existing file doesn't move it to another disk.
func TestDocsGrowingFileStays(t *testing.T) {
	f := NewFS(empty(10*gb, 100*gb), map[string]Share{"Backups": {Method: FillUp, Split: SplitAny}})
	if err := f.MkdirAll("Backups"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Create("Backups/pc.img", 4*gb); err != nil {
		t.Fatal(err)
	}
	if err := f.Resize("Backups/pc.img", 9*gb); err != nil || f.disk(1).Free != gb {
		t.Errorf("grow: %v, %d free", err, f.disk(1).Free)
	}
	if err := f.Resize("Backups/pc.img", 11*gb); !errors.Is(err, ErrNoSpace) {
		t.Errorf("grow past the disk: %v", err)
	}
	if w := f.Where("Backups/pc.img"); !slices.Equal(w, []int{1}) {
		t.Errorf("moved to %v", w)
	}
}

// DOCS, "Automatically Split Any Directory": the method picks the disk, then the
// missing parents are made there.
func TestDocsSplitAny(t *testing.T) {
	f := NewFS(with(free(empty(tb, tb), 100*gb, 900*gb), 1, "Media/a/b/c"), map[string]Share{"Media": {Split: SplitAny}})
	if c, err := f.Create("Media/a/b/c/file", gb); err != nil || c.Slot != 2 {
		t.Fatalf("got %+v, %v", c, err)
	}
	if w := f.Where("Media/a/b/c"); !slices.Equal(w, []int{1, 2}) {
		t.Errorf("parents are on %v", w)
	}
}

// DOCS, "Automatically Split Only Top Level", with its Movies/Title use: titles
// spread out, but everything for one title stays together.
func TestDocsSplitTopLevel(t *testing.T) {
	a := with(free(empty(tb, tb), 100*gb, 900*gb), 1, "Movies/Title/Extras")
	s := Share{Split: 1}
	wantSlot(t, a, s, "Movies/Other", 2)
	wantSlot(t, a, s, "Movies/Title/film.mkv", 1)
	wantSlot(t, a, s, "Movies/Title/Subtitles", 1)
	wantSlot(t, a, s, "Movies/Title/Extras/a.mkv", 1)
}

// DOCS, "Automatically Split Top 'N' Levels". OLD DOCS gives the edge: a parent
// at level N can be created on another disk, and one beyond N can't.
func TestDocsSplitTopN(t *testing.T) {
	a := with(free(empty(tb, tb), 100*gb, 900*gb), 1, "Work/L2/L3/L4/L5")
	for n := 1; n <= 6; n++ {
		parent := "Work"
		for level := 1; level <= 5; level++ {
			want := 1
			if level <= n {
				want = 2
			}
			wantSlot(t, a, Share{Split: n}, parent+"/new", want)
			parent += fmt.Sprintf("/L%d", level+1)
		}
	}
}

// DOCS, "Manual": only disks that already have the parent, at every depth.
func TestDocsSplitManual(t *testing.T) {
	a := with(free(empty(tb, tb, tb), 900*gb, 100*gb, 200*gb), 2, "Archive/2001")
	s := Share{Split: SplitManual}
	wantSlot(t, a, s, "Archive/file", 2)
	wantSlot(t, a, s, "Archive/2002", 2)
	wantSlot(t, a, s, "Archive/2001/file", 2)
	// Making the folder by hand on another disk brings that disk into play.
	wantSlot(t, with(a, 3, "Archive/2001"), Share{Method: MostFree, Split: SplitManual}, "Archive/2001/file", 3)
}

// DOCS, the "important" box after Split level, and Limitations under Minimum free
// space: split level wins, up to and including an out-of-space error while other
// disks have room.
func TestDocsSplitLevelWins(t *testing.T) {
	a := with(empty(tb, tb), 1, "Movies/Title")
	for _, m := range []Method{HighWater, MostFree, FillUp} {
		s := Share{Method: m, Split: 1, MinFree: 50 * gb}
		wantSlot(t, free(a, 10*gb, tb), s, "Movies/Title/film.mkv", 1)
		wantCause(t, free(a, 0, tb), s, "Movies/Title/film.mkv", AllFull)
		wantSlot(t, free(a, 0, tb), s, "Movies/Other", 2)
	}
}

// DOCS, Included or excluded disks. The lists are OLD DOCS' examples.
func TestDocsIncludedAndExcluded(t *testing.T) {
	a := with(free(empty(tb, tb, tb, tb), 1*gb, 2*gb, 3*gb, 4*gb), 4, "Media")
	s := Share{Method: MostFree, Split: SplitAny}
	wantSlot(t, a, s, "Media/a", 4) // neither list set: every disk
	s.Disks = DiskSet{Include: []int{1, 2, 3}}
	wantSlot(t, a, s, "Media/a", 3)
	s = Share{Method: FillUp, Split: SplitAny, Disks: DiskSet{Exclude: []int{1, 2}}}
	wantSlot(t, a, s, "Media/a", 3)
	// With no lists of its own, the share uses what Global Share Settings allows.
	a.Global = DiskSet{Exclude: []int{4}}
	wantSlot(t, a, Share{Method: MostFree, Split: SplitAny}, "Media/a", 3)
}

// Staff: https://forums.unraid.net/topic/60301-mover-ignoring-split-level/
func TestForumThree10TB(t *testing.T) {
	var steps []step
	for mark := 5000 * gb; mark >= 1250*gb; mark /= 2 {
		steps = append(steps, step{1, mark}, step{2, mark}, step{3, mark})
	}
	fill(t, empty(10*tb, 10*tb, 10*tb), anywhere, 50*gb, steps...)
}

// Staff, same topic: with top level only, a show on disk2 must not
// also appear on disk1.
func TestForumShowStaysOnItsDisk(t *testing.T) {
	a := with(with(empty(tb, tb), 1, "tv"), 2, "tv/Show")
	wantSlot(t, a, Share{Split: 1}, "tv/Show/Season 1", 2)
	wantSlot(t, a, Share{Split: 1}, "tv/Other", 1)
}

// Staff: https://forums.unraid.net/topic/83492-why-is-high-water-not-working-as-i-expect-it-to/
// The disk sizes are in screenshots; 2, 2 and 4 TB fits the order in the post.
func TestForumLargestDiskLast(t *testing.T) {
	fill(t, empty(2*tb, 2*tb, 4*tb), anywhere, 50*gb,
		step{3, 2 * tb},
		step{1, 1 * tb}, step{2, 1 * tb}, step{3, 1 * tb},
		step{1, 500 * gb})
}

// Staff: https://forums.unraid.net/topic/42578-unraid-filling-most-occupied-drive/
func TestForumTwo3TBAnd4TBWith3TB(t *testing.T) {
	fill(t, empty(3*tb, 3*tb), anywhere, 50*gb,
		step{1, 1500 * gb}, step{2, 1500 * gb}, step{1, 750 * gb}, step{2, 750 * gb})
	fill(t, empty(4*tb, 3*tb), anywhere, 50*gb,
		step{1, 2 * tb}, step{2, 2 * tb}, step{1, 1 * tb}, step{2, 1 * tb})
}

// Moderator: https://forums.unraid.net/topic/183696-disk-not-halved-for-high-water-allocation-and-automatically-split-any-directory-as-required/
// 500 GB disks aren't used at the 500 GB mark, only at the next one.
func TestForumSmallDisksWait(t *testing.T) {
	fill(t, empty(tb, tb, 500*gb, 500*gb, 500*gb), anywhere, 10*gb,
		step{1, 500 * gb}, step{2, 500 * gb},
		step{1, 250 * gb}, step{2, 250 * gb}, step{3, 250 * gb}, step{4, 250 * gb}, step{5, 250 * gb})
}

// Moderator: https://forums.unraid.net/topic/59589-solved-v635-advice-please-on-shares-settings/
func TestForumMoviesAndSeasons(t *testing.T) {
	a := with(free(empty(tb, tb), 100*gb, 900*gb), 1, "Movies/Film", "TV/Show/Season 1")
	wantSlot(t, a, Share{Split: 1}, "Movies/Film/film.mkv", 1)
	wantSlot(t, a, Share{Split: 2}, "TV/Show/Season 1/e1.mkv", 1)
	wantSlot(t, a, Share{Split: 2}, "TV/Show/Season 2", 2)
	wantSlot(t, a, Share{Split: 1}, "TV/Show/Season 2", 1)
}

// Moderator: https://forums.unraid.net/topic/113416-user-share-only-filling-one-disk-split-level-issue/
// A copy tool that makes all the folders first pins every file to one disk.
func TestForumFoldersFirst(t *testing.T) {
	run := func(foldersFirst bool) (used [2]bool) {
		f := NewFS(empty(100*gb, 100*gb), map[string]Share{"Movies": {Split: 1}})
		mkdir := func(i int) {
			if err := f.MkdirAll(fmt.Sprintf("Movies/%d", i)); err != nil {
				t.Fatal(err)
			}
		}
		for i := 0; foldersFirst && i < 8; i++ {
			mkdir(i)
		}
		for i := range 8 {
			mkdir(i)
			c, err := f.Create(fmt.Sprintf("Movies/%d/film", i), 10*gb)
			if err != nil {
				t.Fatal(err)
			}
			used[c.Slot-1] = true
		}
		return used
	}
	if got := run(true); got != [2]bool{true, false} {
		t.Errorf("folders first: %v", got)
	}
	if got := run(false); got != [2]bool{true, true} {
		t.Errorf("one at a time: %v", got)
	}
}
