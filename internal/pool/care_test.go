package pool

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestCare(t *testing.T) {
	w, m := newToy(t)
	now := time.Date(2026, 3, 10, 12, 0, 0, 0, time.Local)
	m.Now = func() time.Time { return now }
	w.ssd = true
	must(t, do(m, CmdImport, Args{From: "x"}))
	w.log = nil
	tick := func() string { n, err := m.Tick(); must(t, err); return strings.Join(n, "; ") }
	var did []string
	last := now
	for end := now.AddDate(0, 0, 95); now.Before(end); now = now.Add(7 * time.Minute) {
		n := tick()
		if n == "" {
			continue
		}
		if h := now.Hour(); h < 3 || h > 5 {
			t.Error("not at night: ", now, n)
		}
		did = append(did, fmt.Sprintf("%s after %.0f days", strings.TrimPrefix(n, "pool cache: "), now.Sub(last).Hours()/24))
		last = now
		if w.pass.Running {
			w.pass = Pass{Finished: true}
		}
	}
	if n := strings.Count(strings.Join(did, ","), "regular scrub begins"); n != 3 && n != 4 {
		t.Errorf("%d scrubs: %q", n, did)
	}
	if n := strings.Count(strings.Join(w.log, ","), "trim"); n < 13 || n > 15 {
		t.Errorf("trimmed %d times", n)
	}
	m.SetCare(Care{Full: 90, Urgent: 97})
	w.log = nil
	for end := now.AddDate(0, 0, 60); now.Before(end); now = now.Add(time.Hour) {
		tick()
	}
	if len(w.log) != 0 {
		t.Error("never means never: ", w.log)
	}

	// Started by a person, cut short, and then with a result.
	a := Args{Name: "cache"}
	refuses(t, do(m, CmdScrubStop, a), "no scrub is running")
	must(t, do(m, CmdScrub, a))
	refuses(t, do(m, CmdScrub, a), "runs already")
	refuses(t, do(m, CmdConvert, Args{Name: "cache", Profile: "single"}), "a scrub is running")
	m = New(w) // the daemon was restarted, and the scrub is gone
	m.Now = func() time.Time { return now }
	must(t, m.Boot(true))
	w.pass = Pass{}
	w.log = nil
	tick()
	if strings.Join(w.log, ",") != "scrub" || !w.stored[0].Scrub.running() {
		t.Error(w.log, w.stored)
	}
	w.pass = Pass{Finished: true, Lost: 2, Files: []string{"one", "two"}}
	if n := tick(); !strings.Contains(n, "2 places") {
		t.Error(n)
	}
	if a := alerts(m); !strings.Contains(a, "urgent files cache") || !strings.Contains(a, "one, two") {
		t.Error(a)
	}
	w.log = nil
	must(t, do(m, CmdScrub, a))
	w.pass = Pass{Finished: true, Fixed: 8192}
	if n := tick(); !strings.Contains(n, "every file is right") || strings.Join(w.log, ",") != "scrub,forget" || alerts(m) != "" {
		t.Error(n, w.log, alerts(m))
	}
	must(t, do(m, CmdScrub, a))
	w.pass = Pass{Finished: true} // it ends at the same moment
	must(t, do(m, CmdScrubStop, a))
	if tick(); w.stored[0].Scrub.Outcome != "finished" {
		t.Errorf("%+v", w.stored[0].Scrub)
	}
	must(t, do(m, CmdScrub, a))
	w.pass = Pass{Running: true}
	must(t, do(m, CmdScrubStop, a))
	if s := w.stored[0].Scrub; s.Outcome != "stopped" {
		t.Errorf("%+v", s)
	}
	must(t, do(m, CmdScrub, a))
	w.pass = Pass{}
	for range 10 {
		w.pass = Pass{}
		tick()
	}
	if s := w.stored[0].Scrub; s.Outcome != "failed" || !strings.Contains(s.Why, "several times") {
		t.Errorf("%+v", s)
	}
	w.ssd = false
	refuses(t, do(m, CmdTrim, a), "don't support")

	// Space.
	m.SetCare(Usual)
	w.room = Room{Bytes: 1000}
	var log []string
	for _, n := range []uint64{89, 90, 89, 88, 87, 97, 96, 95, 94, 50} {
		w.room.Used = n * 10
		tick()
		l := "-"
		if x := m.Alerts(); len(x) == 1 {
			l = string(x[0].Level[:1])
		}
		log = append(log, fmt.Sprint(n, l))
	}
	if s := strings.Join(log, " "); s != "89- 90w 89w 88w 87- 97u 96u 95u 94w 50-" {
		t.Error(s)
	}
	w.room = Room{Bytes: 1000, Used: 500, Tight: true}
	tick()
	if a := alerts(m); !strings.Contains(a, "no room left for its own records") {
		t.Error(a)
	}
	for _, c := range []Care{{Full: 90, Urgent: 90}, {Scrub: -1, Full: 90, Urgent: 97}, {From: 1440, Full: 90, Urgent: 97}} {
		if c.Valid() == nil {
			t.Errorf("%+v", c)
		}
	}
}
