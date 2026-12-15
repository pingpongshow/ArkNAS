package backup

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Closing a drive beside the array ends only the runs that use it.
func TestLeaveAside(t *testing.T) {
	m := &Manager{runs: map[string]*going{}, kick: make(chan struct{}, 1)}
	m.set = Settings{Sets: []Set{{ID: "s", Items: []string{"/mnt/user/Papers"}}, {ID: "d", Items: []string{"/mnt/disks/Old/x"}}},
		Places: []Place{{ID: "p", Kind: "drive"}}, Jobs: []Job{{ID: "a", Set: "s", Place: "p"}, {ID: "b", Set: "s", Place: "p"}, {ID: "c", Set: "d", Place: "p"}}}
	stopped := map[string]bool{}
	add := func(id string, dirs map[string]int) {
		g := &going{job: id, place: "p", over: make(chan struct{}), dirs: dirs}
		g.stop = func(error) {
			if !stopped[id] {
				stopped[id] = true
				close(g.over)
			}
		}
		m.runs[id] = g
	}
	add("a", nil) // has ended its work on the drive, and closes it
	add("b", map[string]int{"/mnt/disks/One": 1})
	add("c", nil)
	for _, x := range []struct {
		dir  string
		want map[string]bool
		held int
	}{
		{"/mnt/disks/Two", map[string]bool{}, 0},
		{"/mnt/disks/One", map[string]bool{"b": true}, 0},
		{"/mnt/disks/Old", map[string]bool{"b": true, "c": true}, 0},
		{"/mnt/cache", map[string]bool{"a": true, "b": true, "c": true}, 1},
	} {
		back, err := m.Leave([]string{x.dir})
		if err != nil || len(stopped) != len(x.want) || m.held != x.held {
			t.Fatal(x.dir, stopped, m.held, err)
		}
		for id := range x.want {
			if !stopped[id] {
				t.Error(x.dir, id, "goes on")
			}
		}
		back()
		if m.held != 0 {
			t.Error("still held")
		}
	}
}

// A drive that is pulled out just when its folder is made leaves an empty mark there.
func TestBrokenMark(t *testing.T) {
	now := time.Now()
	j := &Job{ID: "ba1", Name: "Films"}
	ours, other := filepath.Join(t.TempDir(), "Films-ba1"), filepath.Join(t.TempDir(), "Films")
	for _, d := range []string{ours, other} {
		if err := own(d, j, now); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, markFile), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := own(ours, j, now); err != nil {
		t.Error("its own folder isn't used any more:", err)
	}
	if b, err := os.ReadFile(filepath.Join(ours, markFile)); err != nil || len(b) == 0 {
		t.Error("the mark wasn't made again")
	}
	if err := own(other, j, now); err == nil {
		t.Error("a folder that may belong to somebody else is used")
	}
	if err := own(ours, &Job{ID: "ba2"}, now); err == nil {
		t.Error("another job takes the folder")
	}
}
