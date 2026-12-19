package docker

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The containers of a Compose group get a page: the one said here, else the label, else the
// only port if it answers as a page.
func TestGroupPages(t *testing.T) {
	m, d := start(t)
	tick(t, m)
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) }))
	defer web.Close()
	u, _ := url.Parse(web.URL)
	port, _ := strconv.Atoi(u.Port())
	m.mu.Lock()
	m.stacks["dinner"] = Stack{Name: "dinner", Web: map[string]string{"app": "http://[IP]:[PORT:3000]/x"}}
	m.stacks["menu"] = Stack{Name: "menu"}
	m.mu.Unlock()
	box := func(id, name, image, group, svc string, out, in int, labels map[string]string) {
		l := map[string]string{project: group, service: svc}
		for k, v := range labels {
			l[k] = v
		}
		d.mu.Lock()
		d.boxes[id] = &toyBox{ID: id, Name: name, Image: image, Ref: image, State: "running", Labels: l, Ports: []map[string]any{{"IP": "0.0.0.0", "PrivatePort": in, "PublicPort": out, "Type": "tcp"}}}
		d.mu.Unlock()
	}
	box("g1", "dinner-app-1", "x/dinner", "dinner", "app", 8123, 3000, map[string]string{WebLabel: "http://[IP]:9/label"})
	box("g2", "dinner-two-1", "x/two", "dinner", "two", 0, 80, map[string]string{WebLabel: "http://[IP]:[PORT:80]/label"})
	box("g3", "menu-web-1", "x/menu", "menu", "web", port, 8080, nil)
	box("g4", "menu-db-1", "postgres:16", "menu", "db", 5433, 5432, nil)
	pages := func() map[string]string {
		v, err := m.Look(t.Context(), "nas")
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, a := range v.Apps {
			out[a.Service] = a.Page
			if a.Guess {
				out[a.Service] += " guess"
			}
		}
		return out
	}
	pages()
	for range 200 { // the port is asked in the background
		m.mu.Lock()
		n := len(m.guessing)
		m.mu.Unlock()
		if n == 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	got := pages()
	want := map[string]string{"app": "http://nas:8123/x", "two": "http://nas:80/label", "web": "http://nas:" + u.Port() + "/ guess", "db": ""}
	for k, w := range want {
		if got[k] != w {
			t.Errorf("%s: %q, not %q", k, got[k], w)
		}
	}
	if _, err := m.SetStack(t.Context(), Stack{Name: "bad", Compose: "services: {}", Renew: "", Web: map[string]string{"app": "javascript:alert(1)"}}, ""); err == nil || !strings.Contains(err.Error(), "can't be the page") {
		t.Error(err)
	}
}

func TestProbe(t *testing.T) {
	tls := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer tls.Close()
	u, _ := url.Parse(tls.URL)
	p, _ := strconv.Atoi(u.Port())
	if s := probe(t.Context(), "127.0.0.1", p); s != "https" {
		t.Error(s)
	}
	l := httptest.NewServer(nil)
	u, _ = url.Parse(l.URL)
	p, _ = strconv.Atoi(u.Port())
	l.Close()
	if s := probe(t.Context(), "127.0.0.1", p); s != "" {
		t.Error("a closed port", s)
	}
}
