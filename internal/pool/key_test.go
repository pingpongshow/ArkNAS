package pool

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"arrayinspect/internal/luks"
)

func TestPoolKey(t *testing.T) {
	old, fresh := luks.Secret(toyKey), luks.Secret("another long one")
	setup := func() (*toy, *Manager) {
		w, m := changing(t, true)
		w.keys = map[string][]string{}
		for _, p := range m.pools {
			for _, d := range p.Devices {
				w.keys[d.Drive] = []string{toyKey}
			}
		}
		m.Learn = func(k luks.Secret) error { w.log = append(w.log, "learn "+string(k)); return nil }
		return w, m
	}
	cuts := 0
	for at := 0; ; at++ {
		w, m := setup()
		ended := true
		func() {
			defer func() {
				if x := recover(); x != nil {
					ended = false
				}
			}()
			w.fuse = at
			must(t, do(m, CmdKey, Args{Name: "cache", Key: old, NewKey: fresh}))
		}()
		w.fuse = 0
		if !ended {
			cuts++
			for d, ks := range w.keys {
				if len(ks) == 0 {
					t.Fatal(d, "can't be opened")
				}
			}
			m = New(w)
			must(t, m.Boot(false))
			must(t, do(m, CmdKey, Args{Name: "cache", Key: old, NewKey: fresh}))
		}
		if len(w.keys) != 2 {
			t.Fatal(w.keys)
		}
		for d, ks := range w.keys {
			if !slices.Equal(ks, []string{string(fresh)}) {
				t.Fatalf("cut at %d: %s has %q", at, d, ks)
			}
		}
		if !slices.Contains(w.log, "learn "+string(fresh)) {
			t.Error("the other ways don't know the new key")
		}
		if at > 0 && ended {
			break
		}
	}
	if cuts < 4 {
		t.Error(cuts)
	}
	_, m := setup()
	for says, a := range map[string]Args{
		"key is needed":       {},
		"same as the old":     {Key: old, NewKey: old},
		"too short":           {Key: old, NewKey: luks.Secret("short")},
		"neither key":         {Key: luks.Secret("wrong wrong"), NewKey: fresh},
		"with the new key al": {Key: fresh, NewKey: old},
	} {
		a.Name = "cache"
		refuses(t, do(m, CmdKey, a), says)
	}

	w, m := setup()
	b, err := m.Header("SER0001")
	must(t, err)
	if _, err := m.Header("SER0003"); err == nil {
		t.Error("that drive isn't a pool's")
	}
	f := filepath.Join(t.TempDir(), "h")
	must(t, os.WriteFile(f, b, 0o600))
	a := Args{Name: "cache", Old: "SER0001", From: f, Key: old}
	refuses(t, do(m, CmdHeader, a), "close it first")
	must(t, do(m, CmdClose, Args{Name: "cache"}))
	wrong := a
	wrong.Old = "SER0002"
	refuses(t, do(m, CmdHeader, wrong), "belongs to another drive")
	wrong.Old = "SER0003"
	refuses(t, do(m, CmdHeader, wrong), "which of its drives")
	must(t, do(m, CmdHeader, a))
	if !slices.ContainsFunc(w.log, func(s string) bool { return s == "header "+m.saved[0].Drives[0].ID }) {
		t.Error(w.log)
	}
}
