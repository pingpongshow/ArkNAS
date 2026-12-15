package outgoing

import (
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProxy(t *testing.T) {
	dir, bad := t.TempDir(), error(nil)
	m := &Manager{File: filepath.Join(dir, "proxy.toml"), Env: filepath.Join(dir, "run/env"), Persist: func() error { return bad }}
	if err := m.Load(); err != nil {
		t.Fatal(err)
	}
	asks := func(u string) string {
		q, _ := http.NewRequest("GET", u, nil)
		p, err := m.Proxy(q)
		if err != nil {
			t.Error(err)
		}
		if p == nil {
			return ""
		}
		return p.String()
	}
	if asks("https://example.com") != "" {
		t.Error("there is no proxy")
	}
	c := Config{Server: "proxy.example.com:3128", User: "me", Password: "it's@secret", Direct: []string{"straight.org", "203.0.113.0/24"}}
	if err := m.Set(c); err != nil {
		t.Fatal(err)
	}
	if asks("https://example.com/x") != "http://me:it%27s%40secret@"+c.Server && asks("https://example.com/x") != "http://me:it's%40secret@"+c.Server {
		t.Error(asks("https://example.com/x"))
	}
	for _, u := range []string{"http://tower/x", "http://192.168.1.5", "http://a.local", "https://www.straight.org", "http://STRAIGHT.org.", "http://203.0.113.9", "http://[::1]:8", "http://[::ffff:10.0.0.1]/"} {
		if asks(u) != "" {
			t.Error(u, "goes through the proxy")
		}
	}
	for _, u := range []string{"http://notstraight.org", "http://8.8.8.8", "https://local.example.com"} {
		if asks(u) == "" {
			t.Error(u, "goes directly")
		}
	}
	if x := m.See(); x.Password != "" || !x.Known || !m.At("proxy.example.com:3128") {
		t.Error(x)
	}
	b, _ := os.ReadFile(m.Env)
	if n := strings.Count(string(b), "'"); n != 12 || !strings.Contains(string(b), "NO_PROXY='localhost,") {
		t.Error(string(b))
	}
	// An empty password keeps the known one, but never for another proxy.
	if err := m.Set(Config{Server: c.Server, User: "me"}); err != nil || m.c.Password != c.Password {
		t.Error(err)
	}
	bad = errors.New("the stick is gone")
	if m.Set(Config{Server: "other:1"}) == nil || m.c.Server != c.Server {
		t.Error("it isn't saved, but used")
	}
	bad = nil
	if err := m.Set(Config{Server: "other:1", User: "me"}); err != nil || m.c.Password != "" {
		t.Error("another proxy gets the password", err)
	}
	for _, c := range []Config{{Server: "http://x:1"}, {Server: "x"}, {Server: "x:0"}, {Server: "x:1", Password: "a"}, {Server: "x:1", Direct: []string{"a b"}}, {User: "x"}, {Server: "x:1", User: "a\nB=c"}} {
		if m.Set(c) == nil {
			t.Error(c, "is accepted")
		}
	}
	if err := m.Set(Config{}); err != nil || asks("http://8.8.8.8") != "" {
		t.Error(err)
	}
	if b, _ := os.ReadFile(m.Env); len(b) != 0 {
		t.Error(string(b))
	}
}

func TestTest(t *testing.T) {
	ends := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("hello")) }))
	defer ends.Close()
	defer func(s string) { Page = s }(Page)
	Page = ends.URL
	asked := 0
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if asked++; q.Header.Get("Proxy-Authorization") != "Basic "+base64.StdEncoding.EncodeToString([]byte("anna:open sesame")) {
			w.WriteHeader(http.StatusProxyAuthRequired)
		}
	}))
	defer proxy.Close()
	at := strings.TrimPrefix(proxy.URL, "http://")
	m := &Manager{c: Config{Server: at, User: "anna", Password: "open sesame"}}
	if x, err := m.Test(t.Context(), Config{}); err != nil || !x.Works || asked != 0 {
		t.Error(x, err, asked)
	}
	if x, err := m.Test(t.Context(), Config{Server: at, User: "anna"}); err != nil || !x.Works || asked != 1 { // the known password
		t.Error(x, err, asked)
	}
	if x, err := m.Test(t.Context(), Config{Server: at}); err != nil || x.Works || !strings.Contains(x.Why, "name and password") {
		t.Error(x, err)
	}
	if x, err := m.Test(t.Context(), Config{Server: "127.0.0.1:1"}); err != nil || x.Works || !strings.Contains(x.Why, "doesn't answer") {
		t.Error(x, err)
	}
	if _, err := m.Test(t.Context(), Config{Server: "nowhere"}); err == nil {
		t.Error("a wrong address is tried")
	}
}
