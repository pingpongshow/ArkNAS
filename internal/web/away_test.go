package web

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"arrayinspect/internal/manage"
	"arrayinspect/internal/names"
)

func TestHomeAddr(t *testing.T) {
	nets := []netip.Prefix{netip.MustParsePrefix("2001:db8:1:2::/64")}
	for a, want := range map[string]bool{
		"192.168.1.20": true, "10.0.0.5": true, "127.0.0.1": true, "100.101.102.103": true, "fd00::5": true,
		"2001:db8:1:2::99": true, "::ffff:192.168.1.3": true,
		"203.0.113.7": false, "2001:db8:9::1": false, "8.8.8.8": false,
	} {
		if got := homeAddr(netip.MustParseAddr(a), nets); got != want {
			t.Errorf("%s: %v", a, got)
		}
	}
}

func TestAway(t *testing.T) {
	prog := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) { io.WriteString(w, "program") }))
	defer prog.Close()
	s := &Server{Port: "443"}
	own := http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) { io.WriteString(w, "own pages") })
	h := s.Named(own)
	s.SetNames([]names.Way{{Host: "media.example.com", To: prog.URL, Public: true}, {Host: "photos.example.com", To: prog.URL, Public: true, Only: "home"}, {Host: "nas.home.arpa", To: prog.URL}})
	ask := func(host, from string) (int, string) {
		q := httptest.NewRequest("GET", "https://"+host+"/", nil)
		q.RemoteAddr = from + ":5000"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, q)
		return w.Code, w.Body.String()
	}
	outside, inside := "203.0.113.7", "192.168.1.20"
	// Nothing is public yet: as before.
	if c, b := ask("server", outside); c != 200 || b != "own pages" {
		t.Error(c, b)
	}
	s.guard.Store(&manage.Guard{Public: true})
	for _, x := range []struct {
		host, from string
		code       int
	}{
		{"server", outside, 403}, {"server", inside, 200},
		{"nas.home.arpa", outside, 403}, {"nas.home.arpa", inside, 200},
		{"media.example.com", outside, 200},
		{"photos.example.com", outside, 403}, {"photos.example.com", inside, 200},
	} {
		if c, b := ask(x.host, x.from); c != x.code {
			t.Errorf("%+v: %d %s", x, c, b)
		}
	}
	s.guard.Store(&manage.Guard{Public: true, Admin: true})
	if c, _ := ask("server", outside); c != 200 {
		t.Error("the owner let the own pages be reached", c)
	}
}

func TestChallenged(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "acme")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "m.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	m := http.NewServeMux()
	m.HandleFunc("GET /acme/{token}", func(w http.ResponseWriter, q *http.Request) {
		if q.PathValue("token") != "tok1" {
			http.NotFound(w, q)
			return
		}
		io.WriteString(w, "tok1.thumb")
	})
	go http.Serve(l, m)
	defer l.Close()
	s := &Server{Manager: sock}
	h := s.Challenged(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) { io.WriteString(w, "else") }))
	get := func(path string) (int, string) {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "http://media.example.com"+path, nil))
		return w.Code, strings.TrimSpace(w.Body.String())
	}
	if c, b := get("/.well-known/acme-challenge/tok1"); c != 200 || b != "tok1.thumb" {
		t.Error(c, b)
	}
	if c, _ := get("/.well-known/acme-challenge/other"); c != 404 {
		t.Error(c)
	}
	if _, b := get("/"); b != "else" {
		t.Error(b)
	}
}

func TestSignInFirst(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "sign")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "m.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	m := http.NewServeMux()
	m.HandleFunc("GET /api/v1/auth", func(w http.ResponseWriter, q *http.Request) {
		if c, err := q.Cookie(manage.Cookie); err == nil && c.Value == "good" && q.Header.Get(manage.HostHeader) == "files.example.com" {
			io.WriteString(w, `{"user":"ann","can":[]}`)
			return
		}
		io.WriteString(w, `{"can":[]}`)
	})
	m.HandleFunc("POST /api/v1/auth/login", func(w http.ResponseWriter, q *http.Request) {
		b, _ := io.ReadAll(q.Body)
		if !strings.Contains(string(b), `"password":"right"`) || q.Header.Get("Origin") != "https://files.example.com" {
			w.WriteHeader(403)
			io.WriteString(w, `{"error":"the name or the password isn't right"}`)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: manage.Cookie, Value: "good", Path: "/", Secure: true, HttpOnly: true})
		io.WriteString(w, `{"user":"ann","can":[]}`)
	})
	go http.Serve(l, m)
	defer l.Close()
	prog := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		io.WriteString(w, "program cookie="+q.Header.Get("Cookie"))
	}))
	defer prog.Close()
	s := &Server{Manager: sock, Port: "443"}
	s.SetNames([]names.Way{{Host: "files.example.com", To: prog.URL, Public: true, Only: "signin"}})
	s.guard.Store(&manage.Guard{Public: true})
	h := s.Named(http.NotFoundHandler())
	do := func(method, path, body, cookie string) *httptest.ResponseRecorder {
		var r io.Reader
		if body != "" {
			r = strings.NewReader(body)
		}
		q := httptest.NewRequest(method, "https://files.example.com"+path, r)
		q.RemoteAddr = "203.0.113.7:4000"
		if body != "" {
			q.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		if cookie != "" {
			q.AddCookie(&http.Cookie{Name: manage.Cookie, Value: cookie})
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, q)
		return w
	}
	if w := do("GET", "/films?x=1", "", ""); w.Code != 303 || w.Header().Get("Location") != signPath+"?next=%2Ffilms%3Fx%3D1" {
		t.Fatal(w.Code, w.Header())
	}
	if w := do("GET", "/", "", "forged"); w.Code != 303 {
		t.Error("a cookie that isn't a session", w.Code)
	}
	if w := do("POST", signPath+"?next=/films", "name=ann&password=wrong", ""); w.Code != 403 || !strings.Contains(w.Body.String(), "password") {
		t.Error(w.Code, w.Body.String())
	}
	w := do("POST", signPath+"?next=//evil.example", "name=ann&password=right", "")
	if w.Code != 303 || w.Header().Get("Location") != "/" || !strings.Contains(w.Header().Get("Set-Cookie"), manage.Cookie+"=good") {
		t.Fatal(w.Code, w.Header())
	}
	if w := do("GET", "/films", "", "good"); w.Code != 200 || w.Body.String() != "program cookie=" {
		t.Error(w.Code, w.Body.String())
	}
}
