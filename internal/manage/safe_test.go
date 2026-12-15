package manage

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestSafe(t *testing.T) {
	saved, fail := 0, error(nil)
	d := t.TempDir()
	s := Safe{File: filepath.Join(d, "wish"), Run: filepath.Join(d, "run1"), Persist: func() error { saved++; return fail }}
	want := func(start string, on bool) {
		t.Helper()
		if got, err := s.Begin(start); err != nil || got != on {
			t.Fatalf("start %s: %v, %v", start, got, err)
		}
	}
	want("a", false)
	if err := s.Ask(true, "a"); err != nil || saved != 1 {
		t.Fatal(err, saved)
	}
	want("a", false) // the service starts again before the server does
	s.Run = filepath.Join(d, "run2")
	want("b", true)
	if saved != 2 {
		t.Fatal("the end of the wish isn't saved")
	}
	want("b", true) // the service again
	s.Run = filepath.Join(d, "run3")
	want("c", false) // also after a power cut
	if err := s.Ask(true, "c"); err != nil {
		t.Fatal(err)
	}
	if err := s.Ask(false, "c"); err != nil {
		t.Fatal(err)
	}
	s.Run = filepath.Join(d, "run4")
	want("d", false)
	fail = errors.New("full")
	if s.Ask(true, "d") == nil {
		t.Fatal("a wish that isn't saved was taken")
	}
	s.Run, fail = filepath.Join(d, "run5"), nil
	want("e", false)
}

func TestTraffic(t *testing.T) {
	x := traffic("   8       0 sda 10 0 2000 5 20 0 400 6 0 0 0\n   7 0 loop0 1 0 8 0 0 0 0 0 0 0 0\nshort\n")
	if len(x) != 1 || x[0] != (Traffic{"sda", 1024000, 204800}) {
		t.Fatal(x)
	}
}

// Somebody has chosen it in the menu at the start.
func TestSafeMenu(t *testing.T) {
	d := t.TempDir()
	os.WriteFile(filepath.Join(d, "cmdline"), []byte("quiet arknas.safe=1 arknas.opts=0\n"), 0o600)
	s := Safe{File: filepath.Join(d, "wish"), Run: filepath.Join(d, "run"), Cmdline: filepath.Join(d, "cmdline"), Persist: func() error { return nil }}
	if on, err := s.Begin("a"); !on || err != nil {
		t.Error(on, err)
	}
	os.WriteFile(filepath.Join(d, "cmdline"), []byte("quiet arknas.opts=0 x.arknas.safe=1\n"), 0o600)
	s.Run += "2"
	if on, err := s.Begin("b"); on || err != nil {
		t.Error(on, err)
	}
}
