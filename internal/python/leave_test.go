package python

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"arrayinspect/internal/script"
)

// A set that couldn't be installed leaves nothing behind when it's removed.
func TestFailedSetGoes(t *testing.T) {
	h := &toy{at: t.TempDir(), ver: "3.13.5", fail: errors.New("no such library")}
	os.MkdirAll(filepath.Join(h.at, "somebodys"), 0o755)
	m := &Manager{File: filepath.Join(t.TempDir(), "python.toml"), Persist: func() error { return nil }, Host: h, Scripts: func() []script.Seen { return nil }}
	if err := errors.Join(m.Load(), m.Put(Set{"broken", []string{"nothing"}})); err != nil {
		t.Fatal(err)
	}
	m.Tick()
	for range 500 {
		if v := m.View(); v.Sets[0].State == "failed" {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if v := m.View(); v.Sets[0].State != "failed" || len(v.Sets[0].Has) > 0 {
		t.Fatalf("%+v", v.Sets[0])
	}
	if err := m.Remove("broken"); err != nil {
		t.Fatal(err)
	}
	m.Tick()
	if es, _ := os.ReadDir(h.at); len(es) != 1 || es[0].Name() != "somebodys" {
		t.Error(es)
	}
}
