package pool

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"arrayinspect/internal/luks"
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
	untold := func(want string) {
		t.Helper()
		us, err := m.Upkeeps()
		must(t, err)
		if len(us) == 0 || us[0].Trims || us[0].Untold != want {
			t.Errorf("%q: %+v", want, us)
		}
	}
	untold("")
	w.hidden = true // it's encrypted, and was opened by an older version
	refuses(t, do(m, CmdTrim, a), "from its next opening on")
	untold("it's encrypted, and TRIM works from its next opening on, such as after a restart")
	care := Usual
	care.Hide = true
	m.SetCare(care)
	if !w.hide {
		t.Error("the drives are told all the same")
	}
	refuses(t, do(m, CmdTrim, a), "off for encrypted")
	m.SetCare(Usual)
	if w.hidden = false; w.hide {
		t.Error("the drives still aren't told")
	}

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

// ZFS remembers a scrub that another system made. It counts, but not if it's too old or found damage.
func TestScrubElsewhere(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	begin := func(s *Scrub, g Pass) (*renewer, *Manager) {
		a, _ := newToy(t)
		w := &renewer{toy: a, tree: []uint64{11, 12, 13}, on: []uint64{11, 12, 13}, crypt: make([]bool, 3),
			open: make([]bool, 3), full: []bool{true, true, true}, empty: make([]bool, 3), next: 20, least: 2}
		x := Saved{Name: "tank", FS: "zfs", UUID: "77", Start: true, Scrub: s, Since: now} // no profile, as after Unraid
		for _, id := range ids(1, 2, 3) {
			x.Drives = append(x.Drives, SavedDrive{ID: id})
		}
		w.stored, w.ours, w.pass = []Saved{x}, true, g
		m := New(w)
		m.Now = func() time.Time { return now }
		m.Boot(true)
		return w, m
	}
	ago := func(days int) time.Time { return now.AddDate(0, 0, -days) }
	key := Args{Name: "tank", Key: luks.Secret(toyKey)}
	good := Pass{Finished: true, Percent: 100, Began: ago(12), Ended: ago(12).Add(5 * time.Hour)}
	for name, x := range map[string]struct {
		s    *Scrub
		g    Pass
		want string
	}{
		"none":          {nil, Pass{}, "pool scrub"},
		"no time":       {nil, Pass{Finished: true}, "pool scrub"},
		"good":          {nil, good, ""},
		"too old":       {nil, Pass{Finished: true, Began: ago(40), Ended: ago(39)}, "pool scrub"},
		"damage":        {nil, Pass{Finished: true, Began: ago(2), Ended: ago(1), Lost: 3}, "damaged files"},
		"in future":     {nil, Pass{Finished: true, Began: ago(-2), Ended: ago(-3)}, "pool scrub"},
		"after ours":    {&Scrub{Began: ago(60), Ended: ago(59), Outcome: "finished"}, good, ""},
		"ours is newer": {&Scrub{Began: ago(3), Ended: ago(2), Outcome: "finished", Lost: 1}, good, "damaged files"},
	} {
		_, m := begin(x.s, x.g)
		_, err := m.Plan(CmdEncrypt, key)
		if x.want == "" {
			if err != nil {
				t.Errorf("%s: %v", name, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), x.want) {
			t.Errorf("%s: want %q, got %v", name, x.want, err)
		}
	}
	// It's noted, so the page shows it and the next regular one is counted from it.
	w, m := begin(nil, good)
	_, err := m.Tick()
	must(t, err)
	if s := w.stored[0].Scrub; s == nil || !s.Began.Equal(good.Began) || !s.Ended.Equal(good.Ended) || s.Outcome != "finished" {
		t.Errorf("%+v", s)
	}
}
