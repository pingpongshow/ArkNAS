package names

import (
	"errors"
	"net"
	"net/netip"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"arrayinspect/internal/docker"
)

type host struct{ said []string }

func (h *host) Announce(n []string, _ []netip.Addr) { h.said = n }
func (h *host) Heard() map[string]string {
	out := map[string]string{}
	for _, n := range h.said {
		out[n] = ""
	}
	if _, ok := out["old.local"]; ok {
		out["old.local"] = "another device at home is called old.local"
	}
	return out
}

var h1 = []netip.Addr{netip.MustParseAddr("::ffff:10.0.0.5")}

func (h *host) Addresses() []netip.Addr { return []netip.Addr{netip.MustParseAddr("10.0.0.5")} }

func TestValid(t *testing.T) {
	one := func(h string) Settings { return Settings{Names: []Name{{Host: h, App: "x"}}} }
	for h, ok := range map[string]bool{"media.local": true, "media.example.org": true, "a.b.local": false, "media": false, "attic.local": false, "attic.example.org": false, "10.0.0.5": false, "me dia.local": false, "Media.local": false, "x.localhost": false, "-a.local": false, "": false, ".local": false, "a/b.local": false} {
		if (one(h).Valid("Attic") == nil) != ok {
			t.Error(h)
		}
	}
	for to, ok := range map[string]bool{"http://10.0.0.9:80": true, "https://box.example": true, "http://10.0.0.9/": true, "10.0.0.9": false, "ftp://a": false, "http://a/b": false, "http://u:p@a": false, "http://media.local": false, "http://a?b": false} {
		if (Settings{Names: []Name{{Host: "media.local", To: to}}}.Valid("x") == nil) != ok {
			t.Error(to)
		}
	}
	for _, s := range []Settings{{Names: []Name{{Host: "a.local"}}}, {Names: []Name{{Host: "a.local", App: "x", To: "http://b"}}}, {Names: []Name{{Host: "a.local", App: "x"}, {Host: "a.local", App: "y"}}}, {Names: []Name{{Host: "a.local", App: "x", Port: 70000}}}} {
		if s.Valid("x") == nil {
			t.Errorf("%+v", s)
		}
	}
}

func TestWays(t *testing.T) {
	apps := []docker.Seen{
		{Name: "jellyfin", State: "running", Page: "http://127.0.0.1:8096/"},
		{Name: "pihole", State: "running", Page: "https://127.0.0.1:8443/admin?x=1"},
		{Name: "lan", State: "running", Page: "http://10.0.0.66:80/"},
		{Name: "none", State: "running"}, {Name: "off", State: "stopped", Page: "http://127.0.0.1:1/"}}
	s := Settings{On: true, Names: []Name{{Host: "a.local", App: "jellyfin"}, {Host: "b.local", App: "pihole", Safe: true}, {Host: "c.local", App: "lan", Port: 81}, {Host: "d.local", App: "none"}, {Host: "e.local", App: "none", Port: 9}, {Host: "f.local", App: "off"}, {Host: "g.local", App: "gone"}, {Host: "h.x.org", To: "http://10.0.0.9:1/"}}}
	w := s.Ways(apps)
	for i, want := range []Way{{To: "http://127.0.0.1:8096"}, {To: "https://127.0.0.1:8443", Start: "/admin?x=1", Safe: true}, {To: "http://10.0.0.66:81"}, {Why: "none doesn't say where its page is. Choose its port"}, {To: "http://127.0.0.1:9"}, {Why: "off doesn't run"}, {Why: "there is no container gone"}, {To: "http://10.0.0.9:1"}} {
		want.Host, want.What = w[i].Host, w[i].What
		if w[i] != want {
			t.Errorf("%+v, not %+v", w[i], want)
		}
	}
	if l := s.Local(); len(l) != 7 || slices.Contains(l, "h.x.org") {
		t.Error(l)
	}
}

func TestManager(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	h, server := &host{}, "Attic"
	fail := error(nil)
	apps := func() []docker.Seen { return nil }
	f := filepath.Join(t.TempDir(), "names.toml")
	m := &Manager{File: f, Host: h, Persist: func() error { return fail }, Server: func() string { return server }}
	if err := m.Load(); err != nil || m.Settings().On || len(m.Ways(apps)) != 0 {
		t.Fatal("it isn't off on a new server", err)
	}
	s := Settings{On: true, Names: []Name{{Host: " Media.local. ", To: "http://" + l.Addr().String()}, {Host: "old.local", To: "http://127.0.0.1:" + strconv.Itoa(1)}, {Host: "cam.local", To: "http://127.0.0.1:1"}}}
	if err := m.Set(s); err != nil {
		t.Fatal(err)
	}
	v := m.View(apps)
	if !v.Seen[0].Announced || v.Seen[0].Why != "" || v.Seen[0].Host != "media.local" || v.Seen[1].Announced || v.Seen[1].Why == "" || v.Seen[2].Why != "nothing answers at http://127.0.0.1:1" || v.Addresses[0] != "10.0.0.5" {
		t.Errorf("%+v", v)
	}
	fail = errors.New("no stick")
	if m.Set(Settings{}) == nil || len(m.Ways(apps)) != 3 {
		t.Error("a change that isn't saved counts")
	}
	// Another ending, a name that is paused, and what the name server says.
	fail = nil
	far := &Manager{File: filepath.Join(t.TempDir(), "n"), Host: &host{}, Persist: m.Persist, Server: m.Server, Lookup: func(h string) ([]netip.Addr, error) {
		switch h {
		case "here.home.arpa":
			return h1, nil
		case "there.home.arpa":
			return []netip.Addr{netip.MustParseAddr("10.0.0.6")}, nil
		case "silent.home.arpa":
			return nil, &net.DNSError{IsTimeout: true}
		}
		return nil, &net.DNSError{IsNotFound: true}
	}}
	to := "http://" + l.Addr().String()
	if err := far.Set(Settings{On: true, Ending: " .Home.arpa", Names: []Name{{Host: "here.home.arpa", To: to}, {Host: "there.home.arpa", To: to}, {Host: "silent.home.arpa", To: to}, {Host: "new.home.arpa", To: to}, {Host: "off.local", To: to, Off: true}}}); err != nil {
		t.Fatal(err)
	}
	v = far.View(apps)
	for i, want := range []bool{false, true, false, true, false} {
		if v.Seen[i].Elsewhere != want || v.Seen[i].Why != "" {
			t.Errorf("%+v", v.Seen[i])
		}
	}
	if v.Ending != "home.arpa" || len(far.Ways(apps)) != 4 || len(far.Host.(*host).said) != 0 {
		t.Error(v.Ending, far.Ways(apps), far.Host.(*host).said)
	}
	for e, ok := range map[string]bool{"local": true, "example.org": true, "lan": true, "home.local": false, "a b": false, "localhost": false, "1": false} {
		if (far.Set(Settings{Ending: e}) == nil) != ok {
			t.Error(e)
		}
	}
	fail = errors.New("no stick")
	again := &Manager{File: f, Host: h, Persist: m.Persist, Server: m.Server}
	if err := again.Load(); err != nil || len(again.Ways(apps)) != 3 {
		t.Error(err, "after a restart the names are gone")
	}
	// The server gets one of the names. Its own pages stay reachable.
	server = "media"
	again.Tick()
	if w := again.Ways(apps); len(w) != 2 || slices.Contains(h.said, "media.local") {
		t.Error(w, h.said)
	}
	fail = nil
	if err := again.Set(Settings{Names: s.Names[1:]}); err != nil || len(h.said) != 0 || len(again.Ways(apps)) != 0 {
		t.Error(err, "switched off, it goes on")
	}
}
