package sysdir

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPick(t *testing.T) {
	pools := []Spot{{"vm", "/mnt/vm", true}, {"docker", "/mnt/docker", true}, {"data", "/mnt/data", true}}
	disks := []Spot{{"disk2", "/mnt/disk2", false}, {"disk1", "/mnt/disk1", false}}
	for _, c := range []struct {
		spots  []Spot
		docker string
		have   string
		want   string
	}{
		{pools, "docker", "", "/mnt/docker/system"},                                                            // with Docker's files
		{pools, "", "", "/mnt/data/system"},                                                                    // the first pool by name
		{disks, "", "", "/mnt/disk2/system"},                                                                   // the first disk of the array
		{append(pools, disks...), "", "/mnt/disk1/system", "/mnt/disk1/system"},                                // it's there already
		{pools, "docker", "/mnt/data/system /mnt/docker/system", "/mnt/docker/system"},                         // both: Docker's pool first
		{pools, "docker", "/mnt/data/system /mnt/data/system/packages /mnt/docker/system", "/mnt/data/system"}, // ours is in it
		{[]Spot{{"data", "", true}, {"vm", "/mnt/vm", true}}, "", "", "data isn't open yet"},
		{[]Spot{{"data", "", true}, {"vm", "/mnt/vm", true}}, "", "/mnt/vm/system", "/mnt/vm/system"},
		{nil, "", "", "there is no pool or array yet"},
	} {
		got, err := Pick(c.spots, c.docker, func(p string) bool { return strings.Contains(" "+c.have+" ", " "+p+" ") })
		if err != nil {
			got = err.Error()
		}
		if !strings.Contains(got, c.want) {
			t.Errorf("%+v: %s", c, got)
		}
	}
}

func TestNote(t *testing.T) {
	d := t.TempDir()
	if err := Note(d); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(d, Readme))
	for _, w := range []string{"Nvidia", "Don't delete, move or rename", "Don't share it", "Packages"} {
		if !strings.Contains(string(b), w) {
			t.Errorf("no %q in %s", w, b)
		}
	}
	if strings.Contains(string(b), "Unraid") {
		t.Error(string(b))
	}
	os.WriteFile(filepath.Join(d, Readme), []byte("own"), 0o644)
	if Note(d) != nil {
		t.Error("written again")
	}
	if b, _ := os.ReadFile(filepath.Join(d, Readme)); string(b) != "own" {
		t.Error("replaced")
	}
	os.Remove(filepath.Join(d, Readme)) // refreshed if it's missing
	if err := Note(d); err != nil {
		t.Fatal(err)
	}
	other := t.TempDir()
	os.Remove(filepath.Join(d, Readme))
	os.Symlink(filepath.Join(other, "x"), filepath.Join(d, Readme))
	Note(d)
	if _, err := os.Stat(filepath.Join(other, "x")); err == nil {
		t.Error("followed a link")
	}
}

func TestCheck(t *testing.T) {
	pools := []string{"data", "docker"}
	for dir, ok := range map[string]bool{
		"/mnt/data/system": true, "/mnt/docker/system": true, "/mnt/docker/arknas/system": false, "/mnt/data/Films": false,
		"/mnt/vm/system": false, "/mnt/data": false, "/mnt/data/": false, "/mnt/data/../system": false,
		"/mnt/data/system/": false, "/mnt/user/system": false, "/etc/system": false, "/mnt/data//system": false,
	} {
		if err := Check(dir, pools); (err == nil) != ok {
			t.Errorf("%s: %v", dir, err)
		}
	}
}

func TestMove(t *testing.T) {
	from, to := filepath.Join(t.TempDir(), "system"), filepath.Join(t.TempDir(), "system")
	os.MkdirAll(filepath.Join(from, "history"), 0o755)
	os.WriteFile(filepath.Join(from, "history", "cpu.load.hist"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(from, "a.update"), []byte("y"), 0o600)
	os.WriteFile(filepath.Join(from, Readme), []byte("old"), 0o644)
	os.MkdirAll(filepath.Join(from, "python", "set"), 0o755)
	os.Symlink("history", filepath.Join(from, "link"))
	os.MkdirAll(to, 0o755)
	moved, err := Move(from, to, []string{"python"})
	if err != nil || strings.Join(moved, " ") != "a.update history link" {
		t.Fatal(moved, err)
	}
	if b, _ := os.ReadFile(filepath.Join(to, "history", "cpu.load.hist")); string(b) != "x" {
		t.Error("history wasn't moved")
	}
	if st, _ := os.Stat(filepath.Join(to, "a.update")); st == nil || st.Mode().Perm() != 0o600 {
		t.Error("the mode wasn't kept")
	}
	if l, _ := os.Readlink(filepath.Join(to, "link")); l != "history" {
		t.Error("the link wasn't kept")
	}
	for _, n := range []string{"python", Readme} {
		if _, err := os.Stat(filepath.Join(from, n)); err != nil {
			t.Error(n, "should stay")
		}
	}
	if _, err := os.Stat(filepath.Join(to, "python")); err == nil {
		t.Error("python should stay")
	}
	// Nothing is written over.
	os.WriteFile(filepath.Join(from, "a.update"), []byte("z"), 0o600)
	if _, err := Move(from, to, nil); err == nil {
		t.Error("it wrote over a.update")
	}
	// Across file systems each is copied: the same as copyAll does.
	if err := copyAll(filepath.Join(to, "history"), filepath.Join(t.TempDir(), "h")); err != nil {
		t.Error(err)
	}
}

func TestGather(t *testing.T) {
	from, to := t.TempDir(), filepath.Join(t.TempDir(), "history")
	os.WriteFile(filepath.Join(from, "a.hist"), []byte("old a"), 0o644)
	os.WriteFile(filepath.Join(from, "b.hist"), []byte("old b"), 0o644)
	os.MkdirAll(to, 0o755)
	os.WriteFile(filepath.Join(to, "a.hist"), []byte("new a"), 0o644)
	moved, err := Gather(from, to)
	if err != nil || strings.Join(moved, " ") != "b.hist" {
		t.Fatal(moved, err)
	}
	if b, _ := os.ReadFile(filepath.Join(to, "a.hist")); string(b) != "new a" {
		t.Error("it wrote over a.hist")
	}
	if _, err := os.Stat(filepath.Join(from, "a.hist")); err != nil {
		t.Error("a.hist should stay where it was")
	}
}

func TestFromArray(t *testing.T) {
	for d, want := range map[string]bool{"/mnt/disk1/system": true, "/mnt/disk12/system": true, "/mnt/data/system": false, "/mnt/disk1/system/logs": false, "/mnt/diskette/system": false} {
		if OnArray(d) != want {
			t.Error(d)
		}
	}
	if PoolFor([]string{"fast", "docker"}, "docker") != "docker" || PoolFor([]string{"fast", "cache"}, "docker") != "cache" || PoolFor(nil, "docker") != "" {
		t.Error("the wrong pool")
	}
}
