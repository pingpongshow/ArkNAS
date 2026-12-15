package tailnet

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"
)

type boxes struct {
	here   bool
	on     map[string]string
	says   map[string]string
	did    []string
	known  []string
	stored int
	refuse bool
}

func (b *boxes) Here() bool { return b.here }
func (b *boxes) Start(w Wish) error {
	b.on[w.App] = w.Space
	b.did = append(b.did, "start "+w.App)
	if !slices.Contains(b.known, w.App) {
		b.known = append(b.known, w.App)
	}
	return nil
}
func (b *boxes) Stop(a string) error                 { delete(b.on, a); b.did = append(b.did, "stop "+a); return nil }
func (b *boxes) Running() (map[string]string, error) { return maps.Clone(b.on), nil }
func (b *boxes) Status(a string) ([]byte, error)     { return []byte(b.says[a]), nil }
func (b *boxes) Up(a string, x []string) error {
	b.did = append(b.did, a+" "+strings.Join(x, " "))
	return nil
}
func (b *boxes) Tell(a string, x []string) error {
	b.did = append(b.did, a+" "+strings.Join(x, " "))
	if b.refuse && len(x) > 2 {
		return errors.New("not enabled")
	}
	return nil
}
func (b *boxes) Known() []string { return b.known }
func (b *boxes) Forget(a string) error {
	b.known = slices.DeleteFunc(b.known, func(x string) bool { return x == a })
	return nil
}
func (b *boxes) State() string { return strings.Join(b.known, " ") }

func TestBoxes(t *testing.T) {
	h := &boxes{on: map[string]string{}, says: map[string]string{"web": `{"BackendState":"NeedsLogin"}`}}
	want, all := []Wish{{App: "web", Name: "photos", Web: 8080, Space: "/proc/7/ns/net", Names: "/x"}}, []string{"web", "off"}
	m := &Boxes{Host: h, Wanted: func() ([]Wish, []string, error) { return want, all, nil }, Server: func() string { return "https://head.example.org" }, Persist: func() error { h.stored++; return nil }, Log: func(s string) { t.Log(s) }}
	did := func() string { s := strings.Join(h.did, "|"); h.did = nil; return s }
	m.Tick()
	if l := m.List(); len(l) != 2 || l[1].State != "missing" || l[0].App != "off" || l[0].State != "stopped" || did() != "" {
		t.Fatal("without the package", l)
	}
	h.here = true
	m.Tick()
	const up = "web up --reset --accept-dns=false --accept-routes=false --hostname=photos --login-server=https://head.example.org"
	if d := did(); d != "start web|"+up || h.stored != 1 {
		t.Fatal(d, h.stored)
	}
	h.says["web"] = `{"BackendState":"NeedsLogin","AuthURL":"https://login.example.com/a/1"}`
	m.Tick()
	if l := m.List(); l[1].State != "sign-in" || l[1].SignIn != "https://login.example.com/a/1" || did() != "" {
		t.Fatal(l)
	}
	h.says["web"] = `{"BackendState":"Running","AuthURL":"","Self":{"HostName":"photos","DNSName":"photos.tail1.ts.net.","TailscaleIPs":["100.64.0.9"]}}`
	m.Tick()
	if l, d := m.List(), did(); l[1].State != "connected" || l[1].Web != "https://photos.tail1.ts.net/" || l[1].IPs[0] != "100.64.0.9" || d != "web serve reset|web serve --bg --yes 8080" {
		t.Fatal(l, d)
	}
	if m.Tick(); did() != "" {
		t.Fatal("works although nothing changed")
	}
	want[0].Space, want[0].Web = "/proc/9/ns/net", 0 // started again
	m.Tick()
	if d := did(); d != "start web|"+up+"|web serve reset" || m.List()[1].Web != "" {
		t.Fatal(d)
	}
	now := time.Now()
	m.Now = func() time.Time { return now }
	h.refuse, want[0].Web = true, 80
	for range 3 {
		m.Tick()
	}
	if l := m.List(); did() != "web serve reset|web serve --bg --yes 80" || !strings.Contains(l[1].Why, "not enabled") {
		t.Fatal("tries all the time", l)
	}
	now, h.refuse = now.Add(6*time.Minute), false
	if m.Tick(); did() == "" || m.List()[1].Why != "" || m.List()[1].Web == "" {
		t.Fatal("doesn't try again", m.List())
	}
	if m.Forget("web") == nil {
		t.Fatal("one that's wanted is forgotten")
	}
	want, all = nil, nil
	m.Tick()
	if l := m.List(); did() != "stop web" || len(l) != 1 || !l[0].Gone {
		t.Fatal(l)
	}
	if err := m.Forget("web"); err != nil || len(m.List()) != 0 || len(h.known) != 0 {
		t.Fatal(err, m.List())
	}
	for n, ok := range map[string]bool{"photos": true, "a": true, "": false, "-a": false, "a b": false, "A": false, "a_b": false} {
		if GoodName(n) != ok {
			t.Error(n)
		}
	}
}
