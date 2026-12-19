package main

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"
)

// A drive stays writable until the last one who writes it is done, also when a second writer
// comes in between; and it's locked again even if the work failed.
func TestWindow(t *testing.T) {
	var said []string
	w := &window{file: filepath.Join(t.TempDir(), "lock"),
		unlock: func(d string, parts ...string) error {
			said = append(said, "unlock "+d+" "+fmtParts(parts))
			return nil
		},
		lock:  func(d string) error { said = append(said, "lock "+d); return nil },
		there: func(string) bool { return true }}
	err := w.open("sda", []string{"sda1", "sda3"}, func() error {
		said = append(said, "copy")
		if err := w.open("sda", []string{"sda1"}, func() error { said = append(said, "settings"); return nil }); err != nil {
			return err
		}
		said = append(said, "start choice")
		return nil
	})
	want := []string{"unlock sda sda1,sda3", "copy", "unlock sda sda1", "settings", "start choice", "lock sda"}
	if err != nil || !slices.Equal(said, want) {
		t.Fatal(said, err)
	}
	said = nil
	bad := errors.New("full")
	if err := w.open("sdc", []string{"sdc1"}, func() error { return bad }); !errors.Is(err, bad) || said[len(said)-1] != "lock sdc" {
		t.Error(said, err)
	}
	if w.n != 0 || w.held != nil || len(w.drives) != 0 {
		t.Error("something stayed", w.n, w.drives)
	}
	// a refused unlock does no work, and locks again
	said = nil
	w.unlock = func(string, ...string) error { return errors.New("left alone") }
	ran := false
	if err := w.open("sdd", []string{"sdd1"}, func() error { ran = true; return nil }); err == nil || ran || !slices.Equal(said, []string{"lock sdd"}) {
		t.Error(said, ran, err)
	}
}

func fmtParts(p []string) string {
	s := ""
	for i, x := range p {
		if i > 0 {
			s += ","
		}
		s += x
	}
	return s
}
