package firewall

import (
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type toy struct {
	now   string
	n     int
	fail  error
	mark  string
	gone  bool
	pause bool
}

func (h *toy) Apply(r string) error {
	if h.fail != nil {
		return h.fail
	}
	h.now, h.gone = r, false
	h.n++
	return nil
}
func (h *toy) There() bool  { return !h.gone }
func (h *toy) Paused() bool { return h.pause }
func (h *toy) Resume()      { h.pause = false }
func (h *toy) World() ([]netip.Prefix, []string, string) {
	return []netip.Prefix{netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("2001:db8:1::/64")}, []string{"docker.slice", "system.slice/arknas-docker.service"}, h.mark
}

func TestManager(t *testing.T) {
	h := &toy{}
	port, kept := 0, 0
	m := &Manager{File: filepath.Join(t.TempDir(), "f.toml"), Host: h, VPN: func() int { return port }, Persist: func() error { kept++; return nil }, Log: func(string) {}}
	if err := m.Load(); err != nil || !strings.Contains(h.now, "policy drop") || !strings.Contains(h.now, "203.0.113.0/24") || !strings.Contains(h.now, `level 2 "system.slice/arknas-docker.service"`) || strings.Contains(h.now, "51820") {
		t.Fatal(err, h.now)
	}
	if m.Tick(); h.n != 1 {
		t.Error("applied again for nothing")
	}
	port = 51820
	if m.Tick(); h.n != 2 || !strings.Contains(h.now, "udp dport 51820 accept") {
		t.Error("the VPN isn't let through")
	}
	h.gone = true
	if m.Tick(); h.n != 3 {
		t.Error("they were removed, and don't come back")
	}
	h.mark = "new"
	if m.Tick(); h.n != 4 {
		t.Error("Docker's group is another one now")
	}
	out := netip.MustParseAddr("198.51.100.7")
	if err := m.Set(Settings{}, out); err == nil {
		t.Error("somebody locked themselves out")
	}
	if err := m.Set(Settings{Networks: []string{"198.51.100.9/24"}, Ports: []Port{{Port: 9000, To: 9010, Protocol: "tcp"}}}, out); err != nil || !strings.Contains(h.now, "198.51.100.0/24") || !strings.Contains(h.now, "9000-9010") || kept != 1 {
		t.Error(err, h.now)
	}
	for _, bad := range []Settings{{Networks: []string{"0.0.0.0/0"}}, {Networks: []string{"x } accept"}}, {Ports: []Port{{Port: 0, Protocol: "tcp"}}}, {Ports: []Port{{Port: 5, Protocol: "tcp accept"}}}, {Ports: []Port{{Port: 5, To: 4, Protocol: "udp"}}}} {
		if err := m.Set(bad, netip.Addr{}); err == nil {
			t.Errorf("%+v was taken", bad)
		}
	}
	h.pause, h.gone = true, true
	if m.Tick(); !h.gone || !m.View().Paused {
		t.Error("it came back although somebody has switched it off")
	}
	if err := m.Set(m.View().Settings, out); err != nil || h.gone || h.pause {
		t.Error(err, "it doesn't come back")
	}
	was := h.now
	m.Persist = func() error { return errors.New("the stick is gone") }
	if err := m.Set(Settings{Off: true}, out); err == nil || h.now != was || m.View().Off {
		t.Error("what wasn't saved counts", err)
	}
	// Settings that can't be read don't open the server.
	os.WriteFile(m.File, []byte("off = [broken"), 0o600)
	if err := m.Load(); err == nil || !strings.Contains(h.now, "policy drop") || m.View().Why == "" {
		t.Error(err, h.now)
	}
	if m.Tick(); m.View().Why == "" {
		t.Error("the fault isn't told any more")
	}
}

func TestLets(t *testing.T) {
	w := World{Near: []netip.Prefix{netip.MustParsePrefix("203.0.113.0/24")}}
	for a, ok := range map[string]bool{"192.168.4.5": true, "::ffff:10.0.0.1": true, "203.0.113.9": true, "198.51.100.1": false, "2001:db8::1": false, "fe80::1%eth0": true, "127.0.0.1": true} {
		if (Settings{}).Lets(netip.MustParseAddr(a), w) != ok {
			t.Error(a)
		}
	}
}

func TestScreens(t *testing.T) {
	near := []netip.Prefix{netip.MustParsePrefix("192.168.7.0/24")}
	without, with := Settings{}.Rules(World{Near: near}), Settings{}.Rules(World{Near: near, Screens: []int{5901, 5907}, Home: 8800})
	if strings.Contains(without, "5901") || !strings.Contains(with, "5901") || !strings.Contains(with, "5907") || strings.Contains(without, "8800") || !strings.Contains(with, "8800") {
		t.Error("screens of machines", with)
	}
}
