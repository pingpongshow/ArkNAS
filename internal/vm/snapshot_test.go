package vm

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// shelf has virtual disks as texts.
type shelf struct {
	d     *toy
	files map[string]string
	dear  bool // it can't share data
	fail  string
	slow  bool
}

func (s *shelf) Real(f string) (string, int64, error) {
	f = strings.Replace(f, "/mnt/user/", "/mnt/disk1/", 1)
	t, ok := s.files[f]
	if !ok {
		return "", 0, errors.New("there is no " + f)
	}
	return f, int64(len(t)), nil
}

func (s *shelf) Clone(ctx context.Context, from, to string, whole bool) (bool, error) {
	if s.slow {
		<-ctx.Done()
		return false, ctx.Err()
	}
	if s.dear && !whole {
		return false, ErrWhole
	}
	if from == s.fail {
		return false, errors.New("it can't be read")
	}
	for _, x := range s.d.doms {
		if x.State == "running" {
			s.d.t.Error("the machine goes on while its disks are copied")
		}
	}
	s.files[to] = s.files[from]
	return s.dear, nil
}
func (s *shelf) Alone(f string) int64 { return 7 }
func (s *shelf) Drop(dir string) error {
	for f := range s.files {
		if within(f, dir) {
			delete(s.files, f)
		}
	}
	return nil
}
func (s *shelf) Move(f, name string) error {
	if name != "" {
		s.files[filepath.Join(filepath.Dir(f), name)] = s.files[f]
	}
	delete(s.files, f)
	return nil
}

func TestSnapshots(t *testing.T) {
	m, d := start(t)
	tick(t, m)
	s := &shelf{d: d, files: map[string]string{"/mnt/disk1/domains/a/one.img": "first"}}
	m.Files, m.Keep, m.Patience = s, t.TempDir(), 5*time.Second
	x := New("linux")
	x.Name, x.Disks = "a", []Disk{{File: "/mnt/user/domains/a/one.img", Kind: "disk", Bus: "virtio", Format: "raw"}}
	x, err := m.Set(x)
	if err != nil {
		t.Fatal(err)
	}
	one := "/mnt/disk1/domains/a/one.img"
	for _, n := range []string{"", "../x", "a/b", ".x", strings.Repeat("a", 61)} {
		if m.TakeSnapshot(x.ID, n, "", false) == nil {
			t.Errorf("%q is allowed", n)
		}
	}
	if err := m.TakeSnapshot(x.ID, "before", "for the test", false); err != nil {
		t.Fatal(err)
	}
	if err := m.TakeSnapshot(x.ID, "before", "", false); err == nil {
		t.Error("it's made twice")
	}
	s.files[one] = "second"
	if err := m.Do(x.ID, "start"); err != nil {
		t.Fatal(err)
	}
	if err := m.TakeSnapshot(x.ID, "while it runs", "", false); err != nil || !strings.Contains(d.states(), "a running") {
		t.Fatal(err, d.states())
	}
	l, err := m.Snapshots(x.ID)
	if err != nil || len(l.List) != 2 || l.Busy != "" || l.List[0].Alone != 7 || l.List[0].Text != "" {
		t.Fatalf("%+v %v", l, err)
	}
	if m.BackTo(x.ID, "before") == nil {
		t.Error("going back while it runs")
	}
	m.Do(x.ID, "end")
	y := x
	y.Memory = 8192
	if y, err = m.Set(y); err != nil {
		t.Fatal(err)
	}
	// A disk that can't be read changes nothing.
	s.fail = "/mnt/disk1/.arknas-vms/snapshots/" + x.ID + "/before/disk1.img"
	if s.files[s.fail] != "first" {
		t.Fatal(s.files)
	}
	if m.BackTo(x.ID, "before") == nil || s.files[one] != "second" {
		t.Error("going back was half done")
	}
	s.fail = ""
	if err := m.BackTo(x.ID, "before"); err != nil || s.files[one] != "first" {
		t.Error(err, s.files)
	}
	if z, _ := m.Text(x.ID); !strings.Contains(z, "<memory") || strings.Contains(z, "8388608") {
		t.Error("its description isn't the former one")
	}
	if err := m.BackTo(x.ID, "while it runs"); err != nil || s.files[one] != "second" {
		t.Error(err)
	}
	for f := range s.files {
		if strings.Contains(f, "arknas-back") {
			t.Errorf("%s is left", f)
		}
	}
	if _, err := m.Remove(x.ID, false); err == nil {
		t.Error("removed with snapshots")
	}
	if err := m.DropSnapshot(x.ID, "before"); err != nil || len(s.files) != 2 {
		t.Error(err, s.files)
	}
	// A filesystem that can't share
	s.dear = true
	if err := m.TakeSnapshot(x.ID, "dear", "", false); !errors.Is(err, ErrWhole) {
		t.Error(err)
	}
	if l, _ := m.Snapshots(x.ID); len(l.List) != 1 {
		t.Errorf("a failed one is listed: %+v", l)
	}
	if err := m.TakeSnapshot(x.ID, "dear", "", true); err != nil {
		t.Error(err)
	}
	if l, _ := m.Snapshots(x.ID); len(l.List) != 2 || !l.List[0].Copied && !l.List[1].Copied {
		t.Errorf("%+v", l)
	}
	// Copying for a long time ends when storage is closed.
	s.slow, m.Patience = true, time.Millisecond
	if err := m.TakeSnapshot(x.ID, "long", "", true); err != nil {
		t.Error(err)
	}
	if l, _ := m.Snapshots(x.ID); l.Busy == "" {
		t.Error("it isn't said that it works")
	}
	if m.DropSnapshot(x.ID, "dear") == nil {
		t.Error("two things at once")
	}
	done, err := m.Leave([]string{"/mnt/disk1"})
	if err != nil {
		t.Fatal(err)
	}
	done()
	if l, _ := m.Snapshots(x.ID); l.Busy != "" || l.Wrong == "" || len(l.List) != 2 {
		t.Errorf("%+v", l)
	}
	s.slow, m.Patience = false, 5*time.Second
	if _, err := m.Remove(x.ID, true); err != nil || len(s.files) != 1 { // the test's disk itself is removed with os.Remove
		t.Error(err, s.files)
	}
	if es, _ := os.ReadDir(filepath.Join(m.Keep, "snapshots", x.ID)); len(es) != 0 {
		t.Error("something is left", es)
	}
}

func TestTopOf(t *testing.T) {
	for in, want := range map[string]string{"/mnt/disk1/domains/a/x.img": "/mnt/disk1", "/mnt/disks/usb/x.img": "/mnt/disks/usb", "/mnt/fast/x": "/mnt/fast"} {
		if got := topOf(in); got != want {
			t.Errorf("%s: %s", in, got)
		}
	}
}
