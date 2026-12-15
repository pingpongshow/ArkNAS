package tailnet

import (
	"errors"
	"net/netip"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type toy struct {
	on     bool
	status string
	ups    []string
	state  string
	fail   error
	fwd    bool
	six    bool
	home   string
	gone   bool
	needs  Needs
	told   []string
	lock   string
	pings  string
	folder string
	forgot bool
}

func (h *toy) Here() bool              { return !h.gone }
func (h *toy) Start(n Needs) error     { h.on, h.needs = true, n; return h.fail }
func (h *toy) Lock() ([]byte, error)   { return []byte(h.lock), nil }
func (h *toy) Tell(a []string) error   { h.told = append(h.told, strings.Join(a, " ")); return nil }
func (h *toy) Receive(f string) error  { h.folder = f; return nil }
func (h *toy) Ping(string) string      { return h.pings }
func (h *toy) Forget() error           { h.forgot, h.state = true, ""; return nil }
func (h *toy) Stop() error             { h.on = false; return nil }
func (h *toy) Running() (bool, Needs)  { return h.on, h.needs }
func (h *toy) Status() ([]byte, error) { return []byte(h.status), nil }
func (h *toy) Up(a []string) error     { h.ups = append(h.ups, strings.Join(a, " ")); return h.fail }
func (h *toy) SignOut() error          { h.status = `{"BackendState":"NeedsLogin"}`; return nil }
func (h *toy) Home() []netip.Prefix {
	return []netip.Prefix{netip.MustParsePrefix(h.home), netip.MustParsePrefix("fd00::/64")}
}
func (h *toy) State() string          { return h.state }
func (h *toy) Forward(six bool) error { h.fwd, h.six = true, six; return nil }

func TestTailnet(t *testing.T) {
	h, kept := &toy{home: "192.0.2.0/24", status: `{"BackendState":"NeedsLogin"}`}, 0
	m := &Manager{File: filepath.Join(t.TempDir(), "t.toml"), Host: h, Persist: func() error { kept++; return nil }, Log: func(string) {}}
	if err := m.Load(); err != nil {
		t.Fatal(err)
	}
	if m.Tick(); h.on || len(h.ups) > 0 || m.View().State != "off" {
		t.Error("it's on without being asked")
	}
	for _, bad := range []string{"ftp://x", "https://", "https://u:p@x", "x --ssh", "https://x/?a"} {
		if m.Set(Settings{On: true, Server: bad}) == nil {
			t.Error(bad, "was taken")
		}
	}
	if err := m.Set(Settings{On: true, Server: "https://head.example.org/", Networks: []string{Home}}); err != nil || !h.on || !h.fwd || h.six || len(h.ups) != 1 || !strings.Contains(h.ups[0], "--advertise-routes=192.0.2.0/24 --login-server=https://head.example.org") || !strings.Contains(h.ups[0], "--ssh=false") {
		t.Fatal(err, h)
	}
	h.status = `{"BackendState":"NeedsLogin","AuthURL":"javascript:alert(1)"}`
	if v := m.View(); v.State != "sign-in" || v.SignIn != "" {
		t.Error(v)
	}
	h.status = `{"BackendState":"NeedsLogin","AuthURL":"https://head.example.org/register/x"}`
	n := len(h.ups)
	if m.Tick(); m.View().SignIn == "" || len(h.ups) != n {
		t.Error("the page to sign in changes all the time", h.ups)
	}
	h.status = `{"BackendState":"NeedsLogin"}` // for a moment, when somebody has just signed in there
	if m.Tick(); len(h.ups) != n {
		t.Error("what is nearly done is begun anew", h.ups)
	}
	m.bare.since = time.Now().Add(-time.Minute)
	if m.Tick(); len(h.ups) != n+1 {
		t.Error("nobody can sign in any more", h.ups)
	}
	if m.Tick(); len(h.ups) != n+1 {
		t.Error("it's asked again and again", h.ups)
	}
	h.status, h.state = `{"BackendState":"Running","Self":{"DNSName":"attic.x.ts.net.","TailscaleIPs":["100.64.0.1"]},"Peer":{"k":{"HostName":"phone","TailscaleIPs":["100.64.0.2"],"Online":true,"CurAddr":"192.0.2.9:1"}}}`, "who I am"
	k := kept
	m.Tick()
	m.Tick()
	if v := m.View(); v.State != "connected" || v.Name != "attic" || v.DNS != "attic.x.ts.net" || len(v.Devices) != 1 || !v.Devices[0].Direct || kept != k+1 {
		t.Error(v, kept)
	}
	if err := m.Set(Settings{On: true}); err == nil {
		t.Error("another server while signed in")
	}
	h.home = "198.51.100.0/24"
	if m.Tick(); !strings.Contains(h.ups[len(h.ups)-1], "198.51.100.0/24") {
		t.Error("it doesn't follow the network")
	}
	h.on = false
	if m.Tick(); !h.on {
		t.Error("it ended, and doesn't come back")
	}
	h.on, h.fail = false, errors.New("no")
	if m.Tick(); m.View().Why == "" {
		t.Error("a fault isn't told")
	}
	h.fail = nil
	if m.Tick(); m.View().Why != "" {
		t.Error(m.View().Why)
	}
	if err := m.Set(Settings{Server: "https://head.example.org"}); err != nil || h.on {
		t.Error(err, "it isn't off")
	}
}

func TestMore(t *testing.T) {
	h := &toy{home: "192.0.2.0/24", gone: true, lock: `{"Enabled":true,"NodeKey":"nodekey:x","NodeKeySigned":false}`,
		status: `{"Version":"1.106.5-t0","BackendState":"Running","AuthURL":"","CurrentTailnet":{"Name":"example.org"},"User":{"7":{"LoginName":"anna@example.org"}},
		"Health":["Some peers are advertising routes but --accept-routes is false","something new"],
		"Self":{"DNSName":"attic.x.ts.net.","UserID":7,"KeyExpiry":"2027-03-01T00:00:00Z","TailscaleIPs":["100.64.0.1"],"AllowedIPs":["100.64.0.1/32"]},
		"Peer":{"a":{"HostName":"zebra","TailscaleIPs":["100.64.0.2"],"Online":true,"ExitNodeOption":true,"UserID":7,"Relay":"fra","RxBytes":5},"b":{"HostName":"a tablet","TailscaleIPs":["100.64.0.3"]},"c":{"HostName":"of others","ShareeNode":true}}}`}
	m := &Manager{File: filepath.Join(t.TempDir(), "t.toml"), Host: h, Persist: func() error { return nil }, Log: func(string) {}}
	want := Settings{On: true, Networks: []string{"198.51.100.7/24", Home}, Names: true, SSH: true, Closed: []string{"ssh", "pages"}, Files: "/mnt/user/inbox/", Port: 5000, Relay: 5001}
	if err := m.Set(want); err != nil || h.on || m.On() || m.View().State != "missing" {
		t.Fatal(err, m.View())
	}
	h.gone = false
	m.Tick()
	m.Tick()
	if !h.on || h.needs != (Needs{5000, true, true}) || h.folder != "/mnt/user/inbox" || len(h.told) != 1 || h.told[0] != "set --relay-server-port=5001" || !strings.Contains(h.ups[0], "--accept-dns=true") || !strings.Contains(h.ups[0], "--advertise-routes=192.0.2.0/24,198.51.100.0/24") {
		t.Errorf("%+v", h)
	}
	v := m.View()
	if v.Network != "example.org" || v.Owner != "anna@example.org" || v.Version != "1.106.5" || v.Until.Year() != 2027 || !v.Waiting || !v.Lock.On || v.Lock.Key != "nodekey:x" || len(v.Notes) != 2 || v.Notes[0].Do == "" || len(v.Homes) != 1 {
		t.Errorf("%+v", v)
	}
	if len(v.Devices) != 2 || v.Devices[0].Name != "zebra" || !v.Devices[0].Exit || v.Devices[0].Owner == "" || v.Devices[0].Got != 5 {
		t.Errorf("%+v", v.Devices)
	}
	h.pings = "pong from zebra (100.64.0.2) via DERP(fra) in 23ms\npong from zebra (100.64.0.2) via 192.0.2.9:41641 in 2.5ms\n"
	if p, err := m.Test("100.64.0.2"); err != nil || !p.Direct || p.MS != 2.5 {
		t.Error(p, err)
	}
	if h.pings = "ping \"100.64.0.2\" timed out\nno reply\n"; true {
		if p, err := m.Test("100.64.0.2"); err != nil || p.Reached || p.Why == "" {
			t.Error(p, err)
		}
	}
	if p := readPing("pong from x (100.64.0.2) via DERP(nyc) in 80ms"); p.Direct || p.Relay != "nyc" || p.MS != 80 {
		t.Error(p)
	}
	if _, err := m.Test("--help"); err == nil {
		t.Error("anything is tested")
	}
	n := len(h.ups)
	if err := m.SignInAgain(); err != nil || len(h.ups) != n+1 || !strings.Contains(h.ups[n], "--force-reauth") {
		t.Error(err, h.ups)
	}
	if m.Tick(); len(h.ups) != n+1 {
		t.Error("it signs in again and again")
	}
	want.Use, want.SSH = "100.64.0.2", false
	if err := m.Set(want); err != nil || h.needs.SSH || !strings.Contains(h.ups[len(h.ups)-1], "--exit-node=100.64.0.2 --exit-node-allow-lan-access=true") {
		t.Error(err, h.ups[len(h.ups)-1])
	}
	for i, f := range []func(*Settings){func(s *Settings) { s.Exit = true }, func(s *Settings) { s.Use = "--x" }, func(s *Settings) { s.Networks = []string{"0.0.0.0/0"} }, func(s *Settings) { s.Networks = []string{"x"} }, func(s *Settings) { s.Closed = []string{"x"} }, func(s *Settings) { s.Files = "/mnt/user/../../etc" }, func(s *Settings) { s.Port = 80 }, func(s *Settings) { s.Relay = s.Port }} {
		x := want
		if f(&x); m.Set(x) == nil {
			t.Error(i, "was taken")
		}
	}
	if err := m.Forget(); err != nil || h.on || !h.forgot || m.View().State != "off" || m.View().Port != 0 {
		t.Error(err, m.View())
	}
}

func TestLock(t *testing.T) {
	l, ok := readLock([]byte(`{"SchemaVersion":"1","Enabled":true,"PublicKey":"tlpub:aa","NodeKey":"nodekey:s","NodeKeySigned":true,"TrustedKeys":[{"Kind":"25519","Votes":1,"Public":"tlpub:aa"},{"Kind":"25519","Votes":2,"Public":"tlpub:bb"}],"FilteredPeers":[{"ID":"n","DNSName":"new-phone.x.ts.net.","TailscaleIPs":["100.64.0.9"],"NodeKey":"nodekey:n"}]}`))
	if !ok || !l.On || !l.Signed || l.Key != "" || !l.Trusted || len(l.Keys) != 2 || !l.Keys[0].Own || l.Keys[1].Own || len(l.Out) != 1 || l.Out[0].Name != "new-phone" {
		t.Fatalf("%+v", l)
	}
	h := &toy{}
	m := &Manager{Host: h, lock: l}
	if m.Sign("nodekey:other") == nil || m.Sign("") == nil || len(h.told) > 0 {
		t.Error("it signs anything")
	}
	if err := m.Sign("nodekey:n"); err != nil || len(h.told) != 1 || h.told[0] != "lock sign nodekey:n" || len(m.lock.Out) != 0 {
		t.Error(err, h.told)
	}
	m.lock.Trusted = false
	if m.lock.Out = l.Out; m.Sign("nodekey:n") == nil {
		t.Error("it signs without being trusted")
	}
}

// Whoever offers the way to the internet passes on both kinds of addresses.
func TestForwardsBoth(t *testing.T) {
	h := &toy{home: "192.0.2.0/24", status: `{"BackendState":"NeedsLogin"}`}
	m := &Manager{File: t.TempDir() + "/t.toml", Host: h, Persist: func() error { return nil }, Log: func(string) {}}
	if err := m.Load(); err != nil {
		t.Fatal(err)
	}
	if err := m.Set(Settings{On: true, Exit: true}); err != nil || !h.fwd || !h.six {
		t.Error(err, h.fwd, h.six)
	}
}
