package share

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"arrayinspect/internal/mover"
)

// The whole way on real filesystems. test/shares.sh runs it, as root.
func TestShiftReal(t *testing.T) {
	if os.Getenv("MERGERFS") == "" {
		t.Skip("MERGERFS isn't set")
	}
	m, _, st := world(t)
	m.Host = &Linux{}
	for _, d := range st.Disks {
		must(t, syscall.Mount("tmpfs", d.Dir, "tmpfs", 0, "size=300m"))
		t.Cleanup(func() { syscall.Unmount(d.Dir, syscall.MNT_DETACH) })
	}
	d := func(i int, name string) string { return filepath.Join(st.Disks[i-1].Dir, name) }
	for _, n := range []string{"Films/A/a.mkv", "Films/B/b.mkv", "Books/x", "Films/B/open"} {
		must(t, os.MkdirAll(filepath.Dir(d(1, n)), 0o775))
		must(t, os.WriteFile(d(1, n), []byte("contents of "+n), 0o640))
		must(t, os.Chown(d(1, n), 99, 100))
	}
	must(t, os.Chown(d(1, "Films/A"), 99, 100))
	must(t, os.Link(d(1, "Films/A/a.mkv"), d(1, "Films/B/same.mkv")))
	must(t, os.Symlink("../A/a.mkv", d(1, "Films/B/link")))
	must(t, os.MkdirAll(d(2, "Films/A"), 0o775)) // the same folder on another disk
	must(t, os.WriteFile(d(2, "Films/A/b.srt"), []byte("2"), 0o644))
	old := time.Now().Add(-time.Hour)
	for _, n := range []string{"Films/A/a.mkv", "Films/A", "Films/B", "Films", "Books"} {
		must(t, os.Chtimes(d(1, n), old, old))
	}
	o, err := os.Open(d(1, "Films/B/open"))
	must(t, err)
	mv := &mover.Manager{Places: func() []mover.Place { return m.Storage().Places() }, Busy: func() string { return "" }}
	mv.Load(time.Now())
	mv.Tick(time.Now()) // as after a start
	x := &Shifter{Shares: m, Mover: mv}
	run := func(s Shift) *mover.Run {
		t.Helper()
		for mv.Moving() {
			time.Sleep(time.Millisecond)
		}
		must(t, x.Plan(s))
		for mv.Moving() {
			time.Sleep(time.Millisecond)
		}
		p, why := x.State()
		if p == nil {
			t.Fatal(why)
		}
		must(t, x.Start(p.ID))
		for mv.Moving() {
			time.Sleep(time.Millisecond)
		}
		_, last := mv.State()
		return last
	}
	r := run(Shift{From: []string{"disk1"}, Into: []string{"disk3"}})
	if r.State != "finished" || r.What != "disks" || r.Left != 1 || r.Reasons[0].Path != "Films/B/open" {
		t.Errorf("%+v", r)
	}
	for _, n := range []string{"Films/A/a.mkv", "Films/B/b.mkv", "Books/x"} {
		b, err := os.ReadFile(d(3, n))
		if err != nil || string(b) != "contents of "+n {
			t.Error(n, err)
		}
	}
	i, err := os.Stat(d(3, "Films/A/a.mkv"))
	must(t, err)
	if s := i.Sys().(*syscall.Stat_t); s.Uid != 99 || s.Nlink != 2 || i.Mode().Perm() != 0o640 || time.Since(i.ModTime()) < 50*time.Minute {
		t.Error(s, i.ModTime())
	}
	if l, err := os.Readlink(d(3, "Films/B/link")); err != nil || l != "../A/a.mkv" {
		t.Error(l, err)
	}
	for n, there := range map[string]bool{"Books": false, "Films/A": false, "Films/B/open": true, "Films/B/b.mkv": false} {
		if _, err := os.Lstat(d(1, n)); (err == nil) != there {
			t.Error(n, err)
		}
	}
	o.Close()
	for _, n := range []string{"Films/B", "Films"} { // a folder that was changed this minute stays
		must(t, os.Chtimes(d(1, n), old, old))
	}

	// A folder that is on several disks is put together on one.
	r = run(Shift{From: []string{"disk1", "disk3"}, Into: []string{"disk2"}, Paths: []string{"Films"}})
	var got []string
	filepath.WalkDir(d(2, "Films"), func(p string, e os.DirEntry, err error) error {
		if err == nil && !e.IsDir() {
			got = append(got, e.Name())
		}
		return nil
	})
	if r.State != "finished" || r.Left != 0 || fmt.Sprint(got) != "[a.mkv b.srt b.mkv link open same.mkv]" {
		t.Errorf("%+v %v", r, got)
	}
	for _, i := range []int{1, 3} {
		if _, err := os.Lstat(d(i, "Films")); err == nil {
			t.Error("an empty folder is left on disk", i)
		}
	}
}
