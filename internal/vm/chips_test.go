package vm

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBackup(t *testing.T) {
	m, d := start(t)
	w := New("windows")
	w.Name, w.Disks = "win", nil
	x, err := m.Set(w)
	if err != nil {
		t.Fatal(err)
	}
	if f, without := m.Backup(); len(f) != 0 || len(without) != 0 {
		t.Error("it never ran", f, without)
	}
	vars, tpm := "", filepath.Join(Home("cache"), "tpm", x.ID, "tpm2", "tpm2-00.permall")
	for _, at := range m.chip(x.ID) {
		if f := filepath.Join(at[0], at[1]); f != tpm {
			vars = f
		}
	}
	old := strings.Repeat("\xff", 100000) + "boot"
	d.chips = map[string][]byte{vars: []byte(old), tpm: []byte("secret")}
	files, without := m.Backup()
	if len(files) != 2 || len(without) != 0 || len(files[x.ID+".vars.gz"]) > 1000 {
		t.Fatal(len(files), without)
	}
	// On a new pool: both come back once. Where something is there already, that stays.
	put := func() {
		for n, b := range files {
			f := filepath.Join(m.Dir, Chips, n)
			if err := errors.Join(os.MkdirAll(filepath.Dir(f), 0o700), os.WriteFile(f, b, 0o600)); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, had := range []string{"", "newer"} {
		d.chips = map[string][]byte{}
		if had != "" {
			d.chips[tpm] = []byte(had)
		}
		put()
		if err := m.recall(x.ID); err != nil {
			t.Fatal(err)
		}
		want := had
		if had == "" {
			want = "secret"
		}
		if string(d.chips[vars]) != old || string(d.chips[tpm]) != want {
			t.Error(had, len(d.chips[vars]), string(d.chips[tpm]))
		}
		if _, err := os.Stat(filepath.Join(m.Dir, Chips)); err == nil {
			t.Error("they're still waiting")
		}
	}
	d.chips = map[string][]byte{}
	m.recall(x.ID)
	if len(d.chips) != 0 {
		t.Error("they came twice")
	}
	d.away[Home("cache")] = true
	if f, without := m.Backup(); len(f) != 0 || len(without) != 1 || without[0] != "win" {
		t.Error("the pool is closed", f, without)
	}
}
