package docker

import (
	"sync"
	"testing"
	"time"
)

// What Docker added up is shown at once when it's there, added up again in the background
// when it's old or something changed, and only once at a time.
func TestSpaceCached(t *testing.T) {
	m, d := start(t)
	tick(t, m)
	s, err := m.Space(t.Context(), false) // the first time it waits
	if err != nil || s.Images.Bytes != 100 || s.Busy || s.At.IsZero() {
		t.Fatal(s, err)
	}
	if s, _ = m.Space(t.Context(), false); s.Images.Bytes != 100 || d.dfs.Load() != 1 {
		t.Error("added up again", s, d.dfs.Load())
	}
	gate := make(chan struct{})
	d.gate.Store(&gate)
	m.spaceMu.Lock()
	m.spaceAt = time.Now().Add(-time.Hour)
	m.spaceMu.Unlock()
	var all sync.WaitGroup
	for range 5 {
		all.Add(1)
		go func() {
			defer all.Done()
			if s, err := m.Space(t.Context(), false); err != nil || s.Images.Bytes != 100 || !s.Busy {
				t.Error("not at once", s, err)
			}
		}()
	}
	all.Wait()
	for d.dfs.Load() < 2 {
		time.Sleep(time.Millisecond)
	}
	close(gate)
	for {
		if s, _ = m.Space(t.Context(), false); !s.Busy {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if s.Images.Bytes != 200 || d.dfs.Load() != 2 {
		t.Error("not once", s, d.dfs.Load())
	}
	m.Changed()
	if s, _ = m.Space(t.Context(), true); s.Images.Bytes != 300 {
		t.Error("fresh", s)
	}
	v, err := m.Volumes(t.Context())
	if err != nil || len(v) != 2 || v[0].Name != "data" || v[0].Bytes != 7 || v[1].Bytes != -1 {
		t.Error(v, err)
	}
	if n := d.dfs.Load(); n != 3 {
		t.Error("the list of places added it up again", n)
	}
}
