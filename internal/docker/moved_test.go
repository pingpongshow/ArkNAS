package docker

import (
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestPort53Moves(t *testing.T) {
	m, d := start(t)
	var mu sync.Mutex
	home, told := []string{"10.0.0.5"}, []string{}
	m.Home = func() []string { mu.Lock(); defer mu.Unlock(); return slices.Clone(home) }
	m.Log = func(s string) {
		if strings.Contains(s, "port 53") {
			mu.Lock()
			defer mu.Unlock()
			told = append(told, s)
		}
	}
	tick(t, m)
	dns := app("dns")
	dns.Ports = []Port{{Outside: 53, Inside: 53, Protocol: "udp"}, {Outside: 8080, Inside: 80, Protocol: "tcp"}}
	own := app("own") // its owner chose the address
	own.Options = "-p 10.0.0.9:53:53/udp"
	for _, a := range []App{dns, own} {
		x, err := m.SetApp("", a, "")
		if y := m.done(t, x, err); y.Error != "" {
			t.Fatal(y)
		}
	}
	at := func(name string) []string {
		d.mu.Lock()
		defer d.mu.Unlock()
		for _, b := range d.boxes {
			if b.Name == name {
				return at53(b.Spec.HostConfig.PortBindings)
			}
		}
		return nil
	}
	settle := func() {
		t.Helper()
		tick(t, m)
		for range 1000 {
			if _, busy := m.Tasks.Busy("dns"); !busy {
				return
			}
			time.Sleep(2 * time.Millisecond)
		}
		t.Fatal("it takes too long")
	}
	if a := at("dns"); !slices.Equal(a, []string{"10.0.0.5"}) || !slices.Equal(at("own"), []string{"10.0.0.9"}) {
		t.Fatal(a, at("own"))
	}
	settle()
	made := d.ids
	if settle(); d.ids != made || len(told) != 0 {
		t.Error("it was made again without a change", d.ids, told)
	}
	// The server moved: the name server follows; the one with its own address stays.
	mu.Lock()
	home = []string{"10.0.0.88"}
	mu.Unlock()
	settle()
	if a := at("dns"); !slices.Equal(a, []string{"10.0.0.88"}) || !slices.Equal(at("own"), []string{"10.0.0.9"}) || d.ids != made+1 {
		t.Error(a, at("own"), d.ids)
	}
	if len(told) != 1 || !strings.Contains(told[0], "dns: port 53 moved to the new address 10.0.0.88") {
		t.Error(told)
	}
	// Without an address for a moment, nothing happens.
	mu.Lock()
	home = nil
	mu.Unlock()
	if settle(); d.ids != made+1 {
		t.Error(d.ids)
	}
}

func TestNoCard(t *testing.T) {
	m, d := start(t)
	tick(t, m)
	none := false
	var told []string
	var mu sync.Mutex
	m.NoCard = func() bool { return none }
	m.Log = func(s string) {
		if strings.Contains(s, "Nvidia") {
			mu.Lock()
			defer mu.Unlock()
			told = append(told, s)
		}
	}
	for _, a := range []App{app("plain"), func() App {
		a := app("emby")
		a.Options = "--runtime=nvidia"
		a.Vars = []Variable{{Name: "NVIDIA_VISIBLE_DEVICES", Value: "all"}}
		return a
	}(), func() App {
		a := app("nvenc")
		a.Devices = []Device{{Outside: "/dev/nvidia0"}}
		return a
	}()} {
		x, err := m.SetApp("", a, "")
		if y := m.done(t, x, err); y.Error != "" {
			t.Fatal(y)
		}
	}
	// The card is gone: they aren't started, and nobody tries again and again.
	none = true
	for _, n := range []string{"emby", "nvenc", "plain"} {
		if _, err := m.Do(t.Context(), n, "stop", ""); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(50 * time.Millisecond)
	for _, n := range []string{"emby", "nvenc", "plain"} {
		m.mu.Lock()
		m.wants(n, true)
		delete(m.tries, n)
		m.mu.Unlock()
	}
	d.mu.Lock()
	d.starts = nil
	d.mu.Unlock()
	tick(t, m)
	tick(t, m)
	d.mu.Lock()
	starts := slices.Clone(d.starts)
	d.mu.Unlock()
	if slices.ContainsFunc(starts, func(s string) bool { return s == "emby" || s == "nvenc" }) || !strings.Contains(d.states(), "plain running") {
		t.Error(starts, d.states())
	}
	v, _ := m.Look(t.Context(), "x")
	for _, a := range v.Apps {
		if (a.Name == "emby" || a.Name == "nvenc") && (a.Fault != noCard || !NeedsCard(a.Why)) {
			t.Errorf("%s: %q", a.Name, a.Fault)
		}
	}
	mu.Lock()
	if len(told) != 2 { // once for each, in the log only
		t.Error(told)
	}
	mu.Unlock()
	// Changing it is refused with the same words, and a card brings it back.
	x, err := m.SetApp("emby", func() App { a := app("emby"); a.Options = "--gpus all"; return a }(), "")
	if y := m.done(t, x, err); !strings.Contains(y.Error, "needs an Nvidia card") {
		t.Error(y.Error)
	}
	none = false
	tick(t, m)
	if !strings.Contains(d.states(), "emby running") {
		t.Error(d.states())
	}
}
