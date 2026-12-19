package docker

import (
	"testing"
	"time"

	"arrayinspect/internal/task"
)

// A newer version that was found stays known: when the next check gets no answer, and after a
// restart. A check without an answer is tried again soon.
func TestCheckKept(t *testing.T) {
	m, d := start(t)
	tick(t, m)
	x, err := m.SetApp("", app("web"), "")
	m.done(t, x, err)
	tick(t, m)
	step := func(string, int64, int64) {}
	newer := func(m *Manager) bool {
		t.Helper()
		v, err := m.Look(t.Context(), "nas")
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range v.Apps {
			if a.Name == "web" {
				return a.Update
			}
		}
		t.Fatal("web isn't there")
		return false
	}
	d.mu.Lock()
	d.there["a/b:latest"] = "three"
	d.mu.Unlock()
	if err := m.Check(t.Context(), step); err != nil || !newer(m) {
		t.Fatal("not found", err)
	}
	d.mu.Lock()
	d.offline = true
	d.mu.Unlock()
	if err := m.Check(t.Context(), step); err != nil {
		t.Fatal(err)
	}
	if !newer(m) {
		t.Error("forgotten after a check without an answer")
	}
	if v, _ := m.Look(t.Context(), "nas"); v.Failed.IsZero() || v.Checked.IsZero() || !v.Failed.After(v.Checked) {
		t.Error("the failure isn't said", v.Checked, v.Failed)
	}

	// Again soon, and then later each time.
	m.mu.Lock()
	m.set.Check = true
	m.mu.Unlock()
	if m.Due() {
		t.Error("again at once")
	}
	back := func(d time.Duration, fails int) {
		m.mu.Lock()
		u := m.updates["a/b:latest"]
		u.Tried, u.Fails = time.Now().Add(-d), fails
		m.updates["a/b:latest"] = u
		m.mu.Unlock()
	}
	if back(16*time.Minute, 1); !m.Due() {
		t.Error("not again after 16 minutes")
	}
	if back(16*time.Minute, 3); m.Due() {
		t.Error("again after 16 minutes, the third time")
	}
	if back(61*time.Minute, 3); !m.Due() {
		t.Error("not again after an hour, the third time")
	}

	// After a restart: what is in memory only is gone.
	o := &Manager{Dir: m.Dir, Run: t.TempDir(), Persist: func() error { return nil }, Host: d, Engine: m.Engine, Tasks: &task.Runner{}}
	o.Load()
	o.handle()
	tick(t, o)
	if !newer(o) {
		t.Error("forgotten after a restart")
	}
	o.mu.Lock()
	o.set.Check = true
	o.mu.Unlock()
	if o.Due() {
		t.Error("checked again right after a restart")
	}
}
