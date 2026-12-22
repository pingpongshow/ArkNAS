package manage

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// shelf stands for the folder on the server.
type shelf struct {
	dir   string
	held  []string
	chose func() string
}

func (f *shelf) Folder() (string, error) {
	if n := len(f.held); n > 0 && f.held[n-1] != "" {
		return "", errors.New(f.held[n-1])
	}
	if c := f.chose(); c != "" {
		f.dir = c
	}
	return f.dir, nil
}
func (f *shelf) Found() string         { return f.dir }
func (f *shelf) Hold(why string)       { f.held = append(f.held, why) }
func (f *shelf) Make(dir string) error { return os.MkdirAll(dir, 0o755) }

func TestMoveSystem(t *testing.T) {
	top := t.TempDir()
	from, to := filepath.Join(top, "data", "system"), filepath.Join(top, "fast", "system")
	for _, f := range []string{"history/cpu.load.hist", "drives/x.csv", "logs/attic/2026-12-20.log", "packages/nvidia-6.12.pkg", "python/set/bin/python3", "README.txt"} {
		os.MkdirAll(filepath.Dir(filepath.Join(from, f)), 0o755)
		os.WriteFile(filepath.Join(from, f), []byte(f), 0o644)
	}
	k := &SystemFolder{File: filepath.Join(top, "system.toml")}
	place := &shelf{dir: from, chose: k.Chosen}
	k.Place = place
	s := &Server{System: k}
	k.moving = true
	s.moveSystem(from, to, SystemSettings{Folder: to})
	if k.moving || k.failed != "" {
		t.Fatal(k.moving, k.failed)
	}
	for _, f := range []string{"history/cpu.load.hist", "drives/x.csv", "logs/attic/2026-12-20.log", "packages/nvidia-6.12.pkg"} {
		if b, _ := os.ReadFile(filepath.Join(to, f)); string(b) != f {
			t.Error(f, "wasn't moved")
		}
	}
	if _, err := os.Stat(filepath.Join(to, "python")); err == nil {
		t.Error("Python's libraries are made anew, not moved")
	}
	if _, err := os.Stat(from); err == nil {
		t.Error("the old folder should be gone")
	}
	if strings.Join(place.held, "|") != movingWhy+"|" {
		t.Error(place.held)
	}
	if b, _ := os.ReadFile(k.File); !strings.Contains(string(b), to) {
		t.Errorf("%s", b)
	}
	if d, _ := s.SystemDir(); d != to {
		t.Error(d)
	}
	// Into a folder that has something of the same name, nothing is lost: what was moved goes back.
	back := filepath.Join(top, "data", "system")
	os.MkdirAll(filepath.Join(back, "logs"), 0o755)
	k.moving = true
	s.moveSystem(to, back, SystemSettings{Folder: back})
	if k.failed == "" || strings.Contains(k.failed, "moved back") || k.Chosen() != to {
		t.Fatal("it should have failed", k.failed, k.Chosen())
	}
	for _, f := range []string{"history/cpu.load.hist", "drives/x.csv", "packages/nvidia-6.12.pkg", "logs/attic/2026-12-20.log"} {
		if _, err := os.Stat(filepath.Join(to, f)); err != nil {
			t.Error(f, "isn't where it was")
		}
	}
	if _, err := os.Stat(filepath.Join(back, "logs")); err != nil {
		t.Error("what was there before should stay")
	}
}

func TestTidyUpdates(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"arknas-1.0.4-1801220000.update", "arknas-1.0.5-1801230000.update", "arknas-1.0.6-1801240000.update", "mine.update", "arknas-notes.txt"} {
		os.WriteFile(filepath.Join(dir, n), nil, 0o644)
	}
	s := &Server{System: &SystemFolder{Place: &shelf{dir: dir, chose: func() string { return "" }}}}
	s.TidyUpdates(1801230000)
	es, _ := os.ReadDir(dir)
	var left []string
	for _, e := range es {
		left = append(left, e.Name())
	}
	if got := strings.Join(left, " "); got != "arknas-1.0.6-1801240000.update arknas-notes.txt mine.update" {
		t.Error(got)
	}
}

func TestOthersStay(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"docker", "libvirt", "history", "logs", "containers", "vms", "arknas-1.0.5-1801230000.update"} {
		os.Mkdir(filepath.Join(dir, n), 0o755)
	}
	got := others(dir)
	for _, n := range []string{"docker", "libvirt", "containers", "vms", "python"} {
		if !slices.Contains(got, n) {
			t.Error(n, "would be moved", got)
		}
	}
	for _, n := range []string{"history", "logs", "arknas-1.0.5-1801230000.update"} {
		if slices.Contains(got, n) {
			t.Error(n, "would stay", got)
		}
	}
}

// One on a disk of the array goes to a pool by itself, without a setting written to the stick.
func TestSettleSystem(t *testing.T) {
	top := t.TempDir()
	from := filepath.Join(top, "disk1", "system")
	for _, f := range []string{"history/cpu.load.hist", "logs/x/2026-12-21.log", "docker/docker.img", "README.txt"} {
		os.MkdirAll(filepath.Dir(filepath.Join(from, f)), 0o755)
		os.WriteFile(filepath.Join(from, f), []byte(f), 0o644)
	}
	written := 0
	k := &SystemFolder{File: filepath.Join(top, "system.toml"), Persist: func() error { written++; return nil }, Docker: func() string { return "docker" }}
	k.Place = &shelf{dir: from, chose: k.Chosen}
	s := &Server{System: k}
	if s.settle(from, nil, top) {
		t.Fatal("there is no pool to go to")
	}
	if !s.settle(from, []string{"fast", "cache"}, top) {
		t.Fatal("it didn't begin")
	}
	for k.Moving() {
		time.Sleep(time.Millisecond)
	}
	to := filepath.Join(top, "cache", "system") // the first by name, as Docker's isn't open
	if b, _ := os.ReadFile(filepath.Join(to, "history/cpu.load.hist")); string(b) != "history/cpu.load.hist" || k.failed != "" {
		t.Error("the history wasn't moved", k.failed)
	}
	if b, _ := os.ReadFile(filepath.Join(from, "docker/docker.img")); string(b) != "docker/docker.img" {
		t.Error("what isn't ArkNAS's should stay on the disk")
	}
	if _, err := os.Stat(k.File); err == nil || written != 0 || k.Chosen() != "" {
		t.Error("nothing was chosen, so nothing is written", written)
	}
	// Not again where ArkNAS's files are already, and not when the administrator chose.
	k.Place = &shelf{dir: from, chose: k.Chosen}
	if s.settle(from, []string{"cache"}, top) || !strings.Contains(k.failed, "already") {
		t.Error("it would mix two folders", k.failed)
	}
	k.failed, k.set.Folder = "", to
	if s.settle(from, []string{"cache"}, top) {
		t.Error("the administrator's choice counts")
	}
}
