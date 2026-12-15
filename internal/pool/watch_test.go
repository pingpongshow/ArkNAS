package pool

import (
	"strings"
	"testing"

	"arrayinspect/internal/health"
)

func alerts(m *Manager) string {
	var out []string
	for _, a := range m.Alerts() {
		out = append(out, string(a.Level)+" "+a.What+": "+a.Text+" "+a.Do)
	}
	return strings.Join(out, "\n")
}

func TestWatch(t *testing.T) {
	w, m := newToy(t)
	must(t, do(m, CmdImport, Args{From: "x"}))
	tick := func() { _, err := m.Tick(); must(t, err) }
	tick()
	if s, ok := m.Standing("cache"); !ok || !s.Open || s.Why != "" || alerts(m) != "" {
		t.Error(s, ok, alerts(m))
	}
	if _, ok := m.Standing("other"); ok {
		t.Error("there is no such pool")
	}
	for g, says := range map[Grade]string{Errors: "warning pool cache: The pool cache had errors: x", Weak: "urgent pool cache: The pool cache works without all", Dead: "urgent pool cache: The pool cache has failed: x"} {
		w.ill = Condition{Grade: g, Text: "x"}
		tick()
		s, _ := m.Standing("cache")
		l, err := m.List()
		must(t, err)
		if !strings.Contains(alerts(m), says) || (s.Why != "") != (g == Dead) || l[0].Grade != g || (l[0].Use == nil) != (g == Dead) {
			t.Errorf("%s: %s %+v %+v", g, alerts(m), s, l)
		}
	}
	w.ill = Condition{}
	// A drive is unplugged, and the filesystem hasn't noticed yet.
	all := w.drives
	w.drives = all[:1]
	w.plugged++
	tick()
	if a := alerts(m); !strings.Contains(a, "SER0002 is missing") || !strings.Contains(a, "pool replace") {
		t.Error(a)
	}
	w.ill = Condition{Grade: Errors, Text: "writing failed 14 times"}
	tick()
	if a := alerts(m); !strings.Contains(a, "SER0002 is missing") {
		t.Error(a)
	}
	w.ill = Condition{}
	w.drives = all
	w.plugged++
	tick()
	if alerts(m) != "" {
		t.Error(alerts(m))
	}
	// Closed on purpose isn't a problem, and not opened at the start is one.
	must(t, do(m, CmdClose, Args{Name: "cache"}))
	tick()
	if s, ok := m.Standing("cache"); !ok || s.Open || s.Why != "the pool is closed" || alerts(m) != "" {
		t.Error(s, alerts(m))
	}
	w.drives = all[:1]
	m = New(w)
	if m.Boot(true) == nil {
		t.Error("opened without a drive")
	}
	tick()
	s, _ := m.Standing("cache")
	if a := m.Alerts(); len(a) != 1 || a[0].Level != health.Urgent || !strings.Contains(a[0].Text, "isn't open: Maker_Model_SER0002 is missing") || !strings.Contains(s.Why, "missing") {
		t.Error(alerts(m), s)
	}
}

// A drive of a Btrfs pool that was away while the pool was written to takes its own place.
func TestRenew(t *testing.T) {
	w, m := newToy(t)
	w.profile, w.used = "raid1", 1e9
	w.label(map[int]uint64{0: 1, 1: 2})
	for i := range w.drives {
		w.drives[i].On[0].Info.Written = 9
	}
	must(t, do(m, CmdImport, Args{From: "x"}))
	must(t, m.Stop())
	w.drives[1].On[0].Info.Written = 5
	m = New(w)
	if err := m.Boot(true); err == nil || !strings.Contains(err.Error(), "SER0002 is missing") {
		t.Fatal(err)
	}
	must(t, do(m, CmdOpen, Args{Name: "cache", Degraded: true}))
	if x, err := m.Owner(func(id string) bool { return id == "Maker_Model_SER0002" }); err != nil || x != "cache" {
		t.Error(x, err)
	}
	refuses(t, do(m, CmdReplace, Args{Name: "cache", Old: "SER0002", Disks: []string{"SER0002"}}), "confirm it with")
	must(t, do(m, CmdReplace, Args{Name: "cache", Old: "SER0002", Disks: []string{"SER0002"}, Erase: []string{"SER0002"}}))
	for range 10 {
		_, err := m.Tick()
		must(t, err)
	}
	l, err := m.List()
	must(t, err)
	if len(l) != 1 || l[0].Change != nil || l[0].Degraded || len(l[0].Devices) != 2 || len(w.stored[0].Drives) != 2 || w.stored[0].Change != nil {
		t.Errorf("%+v\n%+v", l, w.stored)
	}
	if x, _ := m.Owner(func(id string) bool { return id == "Maker_Model_SER0002" }); x != "cache" {
		t.Error("another one could take its drive now")
	}
}
