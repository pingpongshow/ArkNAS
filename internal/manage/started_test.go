package manage

import (
	"arrayinspect/internal/journal"
	"path/filepath"
	"testing"
	"time"

	"arrayinspect/internal/notify"
)

func TestMark(t *testing.T) {
	n := 0
	m := Mark{File: filepath.Join(t.TempDir(), "running"), Persist: func() error { n++; return nil }}
	day := time.Date(2026, 12, 13, 8, 0, 0, 0, time.UTC)
	for i, x := range []struct {
		start      string
		end        bool
		first, cut bool
	}{
		{"a", false, true, false},
		{"a", false, false, false}, // only the service was restarted
		{"b", true, true, true},    // the power failed
		{"c", false, true, false},  // it was shut down
	} {
		first, cut, err := m.Begin(x.start)
		if err != nil || first != x.first || cut != x.cut {
			t.Error(i, first, cut, err)
		}
		if x.end {
			if err := m.End(); err != nil {
				t.Error(err)
			}
		}
	}
	if n != 4 {
		t.Error("kept", n, "times")
	}
	if Started(day, true, "").Level != notify.Warning || Started(day, false, "").Level != notify.Note {
		t.Error("levels")
	}
}

func TestRunBook(t *testing.T) {
	b, day := RunBook{filepath.Join(t.TempDir(), "runs.json")}, time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	b.Begin("a", day)
	b.Begin("a", day) // the service was started again
	b.End("a", day.Add(time.Hour), "restart")
	b.Begin("b", day.Add(2*time.Hour))
	b.Begin("c", day.Add(3*time.Hour)) // b has no end
	b.End("other", day, "off")
	if l := b.list(); len(l) != 3 || l[0] != (Run{ID: "c", Began: day.Add(3 * time.Hour), How: "now"}) || l[1].How != "lost" || !l[1].Ended.IsZero() || l[2].How != "restart" || l[2].Ended.IsZero() {
		t.Errorf("%+v", l)
	}
	for i := range 20 {
		b.Begin(string(rune('d'+i)), day)
	}
	if n := len(b.list()); n != runsKept {
		t.Error(n)
	}
	if f := Started(day, true, "x"); f.Page != "/tools/logs?run=x" {
		t.Error(f)
	}
}

func TestAmong(t *testing.T) {
	all := []journal.Kept{{At: 1e6, Level: 6, From: "kernel", Unit: "kernel", Text: "First"}, {At: 2e6, Level: 3, From: "smbd", Unit: "smbd.service", Text: "a Share"}, {At: 3e6, Level: 6, From: "wsdd", Unit: "wsdd2.service", Text: "share"}, {At: 4e6, Level: 6, From: "x", Unit: "x.service", Text: "last"}}
	for _, c := range []struct {
		of, find string
		bad      bool
		n        int
		want     string
	}{{"all", "", false, 10, "kernel smbd wsdd x "}, {"all", "", false, 2, "wsdd x "}, {"kernel", "", false, 10, "kernel "}, {"sharing", "", false, 10, "smbd wsdd "}, {"all", "share", false, 10, "smbd wsdd "}, {"all", "", true, 10, "smbd "}} {
		got := ""
		for _, l := range among(all, unitsOf(c.of), c.find, c.bad, c.n) {
			got += l.From + " "
		}
		if got != c.want {
			t.Errorf("%+v: %q", c, got)
		}
	}
}
