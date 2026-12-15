package idle

import (
	"os"
	"path/filepath"
	"testing"
)

type pc struct {
	slept int
	on    bool
}

func (p *pc) Can() bool                   { return true }
func (p *pc) Cards() []Card               { return []Card{{Name: "eth0", Can: true, On: p.on}, {Name: "eth1"}} }
func (p *pc) Wake(_ string, o bool) error { p.on = o; return nil }
func (p *pc) Sleep() error                { p.slept++; return nil }

func TestSleep(t *testing.T) {
	p := &pc{}
	m := &Manager{File: filepath.Join(t.TempDir(), "idle.toml"), Persist: func() error { return nil }, Host: p, Busy: func() []string { return []string{"a copy"} }}
	if err := m.Load(); err != nil || p.on {
		t.Fatal(err, p.on)
	}
	if err := m.Set(Settings{Wake: true}); err != nil || !p.on || p.slept != 0 {
		t.Fatal(err, p)
	}
	p.on = false // after a restart
	if err := m.Load(); err != nil || !p.on {
		t.Error(err, p.on)
	}
	// A file that still has the plan for sleeping by itself, which there was once.
	os.WriteFile(m.File, []byte("wake_by_network = true\nsleep = true\nafter_minutes = 5\n"), 0o600)
	if err := m.Load(); err != nil || p.slept != 0 || len(m.Look().Busy) != 1 {
		t.Error(err, p.slept)
	}
	if err := m.Sleep(); err != nil || p.slept != 1 {
		t.Error(err, p.slept)
	}
}
