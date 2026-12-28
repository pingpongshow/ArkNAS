package docker

import (
	"slices"
	"strings"
	"testing"

	nvidia "arrayinspect/internal/extra"
)

func TestLateDriver(t *testing.T) {
	m, d := start(t)
	tick(t, m)
	there := false
	m.Loaded = func() bool { return there }
	why := "failed to create task for container: OCI runtime create failed: " + nvidia.NotLoaded + ". Install its package on the page Plugins: unknown"
	put := func(name, policy, reason string, code int, more ...Mount) *toyBox {
		b := &toyBox{ID: "x" + name, Name: name, Image: name, State: "exited", Code: code, Error: reason, Policy: policy, Mounts: more}
		d.mu.Lock()
		defer d.mu.Unlock()
		d.boxes[b.ID] = b
		return b
	}
	put("engine", "unless-stopped", why, 128)
	put("splats", "always", why, 128)
	put("byhand", "no", why, 128)
	put("other", "always", "no such file or directory", 128)
	put("stopped", "unless-stopped", "", 143)
	put("group", "always", why, 128).Labels = map[string]string{project: "films"}
	m.mu.Lock()
	m.stacks["films"] = Stack{Name: "films"} // it's ours, and not meant to run
	m.mu.Unlock()
	put("closed", "always", why, 128, Mount{Type: "bind", Source: "/mnt/data/x", Target: "/x"})
	put("broken", "always", why, 128)
	d.mu.Lock()
	d.away, d.fails = map[string]bool{"/mnt/data/x": true}, "broken"
	d.mu.Unlock()
	began := func() string {
		d.mu.Lock()
		defer d.mu.Unlock()
		out := slices.Sorted(slices.Values(d.starts))
		d.starts = nil
		return strings.Join(out, " ")
	}
	began()
	tick(t, m)
	if s := began(); s != "" {
		t.Error("without the driver:", s)
	}
	there = true
	tick(t, m)
	if s := began(); s != "engine splats" {
		t.Error("with it:", s)
	}
	d.mu.Lock()
	d.away, d.fails = nil, ""
	d.mu.Unlock()
	tick(t, m)
	if s := began(); s != "closed" {
		t.Error("once its storage is open, and the broken one isn't tried again:", s)
	}
	// Somebody ends one: it stays off.
	d.mu.Lock()
	d.boxes["xengine"].State, d.boxes["xengine"].Code, d.boxes["xengine"].Error = "exited", 143, ""
	d.mu.Unlock()
	tick(t, m)
	if s := began(); s != "" {
		t.Error("after it was ended:", s)
	}
}

// A container that somebody made anew with Docker's own program is there once, not a second
// time as one that isn't made yet.
func TestSameName(t *testing.T) {
	m, d := start(t)
	tick(t, m)
	x, err := m.SetApp("", app("game"), "")
	if y := m.done(t, x, err); y.Error != "" {
		t.Fatal(y)
	}
	d.mu.Lock()
	for id, b := range d.boxes {
		if b.Name == "game" {
			delete(d.boxes, id)
		}
	}
	d.mu.Unlock()
	look := func() (out []Seen) {
		v, err := m.Look(t.Context(), "nas")
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range v.Apps {
			if a.Name == "game" {
				out = append(out, a)
			}
		}
		return out
	}
	if l := look(); len(l) != 1 || l[0].State != "missing" || !l[0].App || l[0].Foreign {
		t.Errorf("without one: %+v", l)
	}
	d.mu.Lock()
	d.boxes["xnew-made-game"] = &toyBox{ID: "xnew-made-game", Name: "game", Image: "game", State: "running"}
	d.mu.Unlock()
	if l := look(); len(l) != 1 || l[0].State != "running" || l[0].App || !l[0].Foreign {
		t.Errorf("with another one: %+v", l)
	}
}
