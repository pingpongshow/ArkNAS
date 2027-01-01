package appstore

import (
	"os"
	"path/filepath"
	"testing"
)

// The list's own gpu.toml can be read whole, and each choice makes a container that is valid.
func TestGPUsOfTheList(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(listFolder(), "gpu.toml"))
	if err != nil {
		t.Skip("gpu.toml isn't here")
	}
	f, wrong := readGPUs(b)
	if len(wrong) > 0 {
		t.Fatal(wrong)
	}
	for id, os_ := range f.options {
		b, err := os.ReadFile(filepath.Join(listFolder(), "apps", id+".toml"))
		if err != nil {
			t.Error(err)
			continue
		}
		e, err := readApp(id, "99.0.0", b)
		if err == nil {
			err = e.take(f)
		}
		if err != nil {
			t.Errorf("%s: %v", id, err)
			continue
		}
		for _, o := range os_ {
			if e.Many {
				continue
			}
			a := e.App.App
			a.Name, a.GPU = id, &o.GPU
			for i := range a.Folders {
				a.Folders[i].Outside = "/mnt/user/x"
			}
			if o.Image != "" {
				a.Image = o.Image
			}
			if err := a.Valid(); err != nil {
				t.Errorf("%s for %s: %v", id, o.Card, err)
			}
		}
	}
	for _, n := range f.needs {
		if f.options[n] == nil {
			t.Errorf("%s needs a card, but has no choice", n)
		}
	}
	b, err = os.ReadFile(filepath.Join(listFolder(), "gpu-images.toml"))
	if err != nil {
		return // an older list
	}
	l, wrong := readImages(b, f)
	if len(wrong) > 0 || len(l) == 0 {
		t.Error(wrong)
	}
	seen := map[string]bool{}
	for _, i := range l {
		for _, n := range i.Names {
			if seen[repository(n)] {
				t.Errorf("%s is in it twice", n)
			}
			seen[repository(n)] = true
		}
	}
}
