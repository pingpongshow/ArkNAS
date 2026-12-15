package names

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"arrayinspect/internal/docker"
)

// hole answers like Pi-hole 6.
type hole struct {
	sync.Mutex
	password string
	hosts    []string
	places   int // that are taken
	broken   bool
}

func (h *hole) ServeHTTP(w http.ResponseWriter, q *http.Request) {
	h.Lock()
	defer h.Unlock()
	say := func(code int, x any) { w.WriteHeader(code); json.NewEncoder(w).Encode(x) }
	type m = map[string]any
	if h.broken {
		say(500, m{"error": m{"key": "x", "message": "full"}})
		return
	}
	if q.URL.Path == "/api/auth" && q.Method == "POST" {
		var x struct{ Password string }
		json.NewDecoder(q.Body).Decode(&x)
		if x.Password != h.password {
			say(401, m{"session": m{"valid": false, "sid": nil}})
			return
		}
		h.places++
		say(200, m{"session": m{"valid": true, "sid": "a+b="}})
		return
	}
	if q.Header.Get("X-FTL-SID") != "a+b=" {
		say(401, m{})
		return
	}
	e, _ := strings.CutPrefix(q.URL.Path, "/api/config/dns/hosts/")
	switch {
	case q.URL.Path == "/api/auth":
		h.places--
		w.WriteHeader(204)
	case q.Method == "GET":
		say(200, m{"config": m{"dns": m{"hosts": h.hosts}}})
	case q.Method == "PUT" && slices.Contains(h.hosts, e):
		say(400, m{"error": m{"key": "bad_request", "message": "Item already present"}})
	case q.Method == "PUT":
		h.hosts = append(h.hosts, e)
		say(201, m{})
	case !slices.Contains(h.hosts, e):
		say(404, m{"error": m{"key": "not_found", "message": "x"}})
	default:
		h.hosts = slices.DeleteFunc(h.hosts, func(x string) bool { return x == e })
		w.WriteHeader(204)
	}
}

type moving struct {
	host
	at []netip.Addr
}

func (m *moving) Addresses() []netip.Addr { return m.at }

func TestPiHole(t *testing.T) {
	h := &hole{password: "right", hosts: []string{"10.0.0.1 router.home.arpa", "10.0.0.9 cam.home.arpa"}}
	w := httptest.NewServer(h)
	defer w.Close()
	at := &moving{at: []netip.Addr{netip.MustParseAddr("10.0.0.5")}}
	d := t.TempDir()
	fresh := func() *Manager {
		m := &Manager{File: filepath.Join(d, "names.toml"), Link: filepath.Join(d, "pihole.toml"), Host: at, Persist: func() error { return nil }, Server: func() string { return "box" },
			Apps: func() []docker.Seen {
				return []docker.Seen{{Name: "pihole", State: "running", Page: w.URL + "/admin/"}}
			},
			Secret: func(app, name string) string { return map[string]string{"pihole" + webPassword: "right"}[app+name] }}
		if err := m.Load(); err != nil {
			t.Fatal(err)
		}
		return m
	}
	m := fresh()
	set := func(names ...string) {
		t.Helper()
		s := Settings{On: true}
		for _, n := range names {
			s.Names = append(s.Names, Name{Host: n, To: "http://127.0.0.1:1"})
		}
		if err := m.Set(s); err != nil {
			t.Fatal(err)
		}
	}
	// has waits until Pi-hole knows exactly these, besides the two that were there.
	has := func(want ...string) {
		t.Helper()
		slices.Sort(want)
		var now []string
		for range 200 {
			m.Tick()
			h.Lock()
			now = slices.DeleteFunc(slices.Clone(h.hosts), func(e string) bool { return e == "10.0.0.1 router.home.arpa" || e == "10.0.0.9 cam.home.arpa" })
			n := len(h.hosts) - len(now)
			h.Unlock()
			if n != 2 {
				t.Fatal("somebody else's entry is gone")
			}
			slices.Sort(now)
			if slices.Equal(now, want) {
				m.entering.Lock() // it's finished, too
				m.entering.Unlock()
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("%v instead of %v, %s", now, want, m.View(m.Apps).PiHole.Why)
	}
	set("tv.home.arpa", "media.local", "cam.home.arpa")
	for _, p := range []PiHole{{On: true}, {On: true, App: "a", To: "http://b"}, {On: true, To: "ftp://b"}, {On: true, To: "http://a:b@c"}, {On: true, App: "other"}, {On: true, To: w.URL, Password: "wrong"}, {On: true, To: "http://127.0.0.1:1"}} {
		if err := m.SetPiHole(t.Context(), p); err == nil || m.link().On {
			t.Error("accepted", p)
		}
	}
	has()
	if err := m.SetPiHole(t.Context(), PiHole{On: true, App: "pihole"}); err != nil {
		t.Fatal(err)
	}
	has("10.0.0.5 tv.home.arpa") // not the one for .local, and not the one that somebody else has
	v := m.View(m.Apps)
	if x := v.PiHole; !x.On || x.Password || x.Why != "" || !slices.Equal(x.Entered, []string{"tv.home.arpa"}) || !slices.Equal(x.Taken, []string{"cam.home.arpa"}) || !v.Seen[0].Entered || v.Seen[1].Entered {
		t.Errorf("%+v", v)
	}
	set("tv.home.arpa", "music.home.arpa")
	has("10.0.0.5 tv.home.arpa", "10.0.0.5 music.home.arpa")

	// The address changes, also while this service is off. Without any, nothing is removed.
	m = fresh()
	at.at = nil
	for range 5 {
		m.Tick()
		time.Sleep(5 * time.Millisecond)
	}
	has("10.0.0.5 tv.home.arpa", "10.0.0.5 music.home.arpa")
	at.at = []netip.Addr{netip.MustParseAddr("10.0.0.6")}
	has("10.0.0.6 tv.home.arpa", "10.0.0.6 music.home.arpa")

	// Pi-hole is away while a name goes. It's told, and done later.
	h.Lock()
	h.broken = true
	h.Unlock()
	set("tv.home.arpa")
	for range 200 {
		if m.Tick(); m.View(m.Apps).PiHole.Why != "" {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if x := m.View(m.Apps).PiHole; !strings.Contains(x.Why, "full") {
		t.Errorf("%+v", x)
	}
	h.Lock()
	h.broken = false
	h.Unlock()
	m.mu.Lock()
	m.next = time.Now()
	m.mu.Unlock()
	has("10.0.0.6 tv.home.arpa")

	// Another Pi-hole: the former one forgets the names. A password of its own is kept.
	h2 := &hole{password: "second"}
	w2 := httptest.NewServer(h2)
	defer w2.Close()
	if err := m.SetPiHole(t.Context(), PiHole{On: true, To: w2.URL + "/admin/", Password: "second"}); err != nil {
		t.Fatal(err)
	}
	if err := m.SetPiHole(t.Context(), PiHole{On: true, To: w2.URL}); err != nil {
		t.Fatal(err)
	}
	has()
	if !slices.Equal(h2.hosts, []string{"10.0.0.6 tv.home.arpa"}) || !m.View(m.Apps).PiHole.Password {
		t.Error(h2.hosts)
	}
	if i, err := os.Stat(m.Link); err != nil || i.Mode().Perm() != 0o600 {
		t.Error("others could read the password", err)
	}
	// It ends.
	if err := m.SetPiHole(t.Context(), PiHole{}); err != nil || len(h2.hosts) != 0 || m.View(m.Apps).PiHole.On {
		t.Error(err, h2.hosts)
	}
	if h.places != 0 || h2.places != 0 {
		t.Error("it stays signed in", h.places, h2.places)
	}
	if err := m.ForgetPiHole(); err != nil || m.link().To != "" {
		t.Error(err)
	}
}
