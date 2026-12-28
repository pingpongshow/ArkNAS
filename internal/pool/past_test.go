package pool

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPast(t *testing.T) {
	w, m := newToy(t)
	saves := 0
	file := filepath.Join(t.TempDir(), "past.json")
	m.Past = &Past{File: file, Persist: func() error { saves++; return nil }}
	must(t, do(m, CmdImport, Args{Name: "cache", From: "x"}))
	must(t, do(m, CmdClose, Args{Name: "cache"}))
	es := m.Past.All()
	if len(es) != 2 || es[1].Pool != "cache" || es[1].Command != string(CmdClose) || len(es[1].Steps) == 0 || es[1].Ended.IsZero() || es[1].Error != "" || saves != 2 {
		t.Fatalf("%+v, saved %d times", es, saves)
	}
	// Without a name, each pool that was taken over gets it.
	_, n := newToy(t)
	n.Past = &Past{File: filepath.Join(t.TempDir(), "x")}
	must(t, do(n, CmdImport, Args{From: "x"}))
	if es := n.Past.All(); len(es) != 1 || es[0].Pool != "cache" {
		t.Errorf("%+v", es)
	}
	// A plan that can't be carried out any more did nothing.
	p, err := m.Plan(CmdOpen, Args{Name: "cache"})
	must(t, err)
	w.opened["u"] = "/mnt/cache"
	if err := m.Confirm(p.Token); !errors.Is(err, ErrMoved) || len(m.Past.All()) != 2 {
		t.Error(err, len(m.Past.All()))
	}
	must(t, m.happened([]string{"pool cache: the scrub has ended, and every file is right"}))
	again := (&Past{File: file}).All() // as after a restart
	if len(again) != 3 || again[2].Text != "the scrub has ended, and every file is right" || again[2].Pool != "cache" {
		t.Errorf("%+v", again)
	}
	// Only so many are kept, of each pool.
	for i := range kept + 5 {
		must(t, m.Past.note(false, Event{Pool: "other", Time: time.Unix(int64(i), 0), Text: fmt.Sprint(i)}))
	}
	if es := m.Past.All(); len(es) != 3+kept || es[3].Text != "5" {
		t.Error(len(es), es[3].Text)
	}
	// What can't be written or read stops nothing.
	must(t, os.WriteFile(file, []byte("{"), 0o600))
	m.Past = &Past{File: file, Persist: func() error { return errors.New("the stick is full") }}
	do(m, CmdClose, Args{Name: "cache"})
	if es := m.Past.All(); len(es) != 1 {
		t.Error(len(es))
	}
}
