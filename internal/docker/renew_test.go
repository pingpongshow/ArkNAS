package docker

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestRenew(t *testing.T) {
	m, d := start(t)
	tick(t, m)
	step := func(string, int64, int64) {}
	for n, own := range map[string]string{"plain": "", "never": "no", "always": "yes"} {
		a := app(n)
		a.Renew = own
		x, err := m.SetApp("", a, "")
		m.done(t, x, err)
	}
	tick(t, m)
	all := func(want string) {
		t.Helper()
		done, bad, err := m.RenewAll(t.Context(), step)
		if err != nil || len(bad) > 0 {
			t.Error(bad, err)
		}
		if slices.Sort(done); strings.Join(done, " ") != want {
			t.Errorf("updated %q, not %q", done, want)
		}
	}
	later := func(days int) {
		f := m.found["a/b:latest"]
		f.Since = f.Since.AddDate(0, 0, -days)
		m.found["a/b:latest"] = f
	}
	d.there["a/b:latest"] = "three"
	s := m.Settings()
	s.Renew = Renew{Days: 2, At: "04:30"}
	if err := m.SetSettings(s); err != nil {
		t.Fatal(err)
	}
	all("") // it's too new
	later(2)
	m.loadFound() // only what is on the stick counts after a restart
	all("")
	later(2)
	all("always")
	s.Renew.On = true
	if err := m.SetSettings(s); err != nil {
		t.Fatal(err)
	}
	later(2)
	all("plain")
	if x := d.states(); !strings.Contains(x, "never running one") || !strings.Contains(x, "plain running three") {
		t.Error(x)
	}

	// One that doesn't work is tried three times, and the old one goes on.
	d.there["a/b:latest"], d.fails = "four", "four"
	s.Renew.Days = 0
	if err := m.SetSettings(s); err != nil {
		t.Fatal(err)
	}
	n := 0
	for range 5 {
		_, bad, err := m.RenewAll(t.Context(), step)
		if err != nil {
			t.Fatal(err)
		}
		n += len(bad)
	}
	if n < most || n > 2*most || !strings.Contains(d.states(), "plain running three") {
		t.Error(n, d.states())
	}

	at := func(h, min int) time.Time { return time.Date(2026, 5, 4, h, min, 0, 0, time.Local) }
	m.renewed = time.Time{}
	for _, x := range []struct {
		now time.Time
		yes bool
	}{{at(4, 29), false}, {at(4, 30), true}, {at(4, 31), false}, {at(5, 0), false}, {at(4, 0).AddDate(0, 0, 1), false}, {at(4, 45).AddDate(0, 0, 1), true}} {
		if m.RenewNow(x.now) != x.yes {
			t.Error(x.now)
		}
	}
	m.set.Copy = "/mnt/cache/docker.img" // a trial
	if m.RenewNow(at(4, 45).AddDate(0, 0, 2)) {
		t.Error("something is updated during a trial")
	}
}

func TestHold(t *testing.T) {
	m, d := start(t)
	tick(t, m)
	for _, n := range []string{"vpn", "peer", "other"} {
		a := app(n)
		if n == "peer" {
			a.Network = "container:vpn"
		}
		x, err := m.SetApp("", a, "")
		m.done(t, x, err)
	}
	tick(t, m)
	release, err := m.Hold(t.Context(), []string{"vpn"})
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		tick(t, m)
	}
	if x := d.states(); !strings.Contains(x, "vpn exited") || !strings.Contains(x, "other running") {
		t.Error(x)
	}
	if _, err := m.Do(t.Context(), "vpn", "start", ""); err == nil {
		t.Error("it was started while somebody holds it")
	}
	x, err := m.Do(t.Context(), "vpn", "update", "") // this one waits
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)
	if y, _ := m.Tasks.Get(x.ID); !y.Ended.IsZero() {
		t.Error("it was updated while somebody holds it")
	}
	d.there["a/b:latest"] = "three"
	release()
	for range 600 {
		if y, _ := m.Tasks.Get(x.ID); !y.Ended.IsZero() {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	tick(t, m)
	if x := d.states(); !strings.Contains(x, "vpn running three") {
		t.Error(x)
	}
	// Docker ties a network to the container that was there, so whoever used it is made anew.
	for range 300 {
		if _, busy := m.Tasks.Busy("peer"); !busy {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if x := d.states(); !strings.Contains(x, "peer running three") {
		t.Error("it has lost its network:", x)
	}
	us, err := m.Units(t.Context())
	if err != nil || len(us) != 3 || us[0].Folders[0] != "/mnt/cache/other" || !us[0].Runs {
		t.Error(us, err)
	}
	f := m.Files("other")
	m.Do(t.Context(), "other", "remove", "")
	if err := m.Again(t.Context(), "other", f, ""); err != nil {
		t.Error(err)
	}
	if a, ok := m.App("other"); !ok || a.Image != "a/b:latest" {
		t.Error(a, ok)
	}
	if m.Again(t.Context(), "another", f, "") == nil {
		t.Error("a description was used for another one")
	}
}
