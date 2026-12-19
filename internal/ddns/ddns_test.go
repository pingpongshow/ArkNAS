package ddns

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestAgree(t *testing.T) {
	answers := map[string]string{"a": "203.0.113.7\n", "b": "192.168.1.2", "c": "203.0.113.7", "d": "198.51.100.1"}
	ask := func(_ context.Context, s string) (string, error) {
		if s == "x" {
			return "", errors.New("down")
		}
		return answers[s], nil
	}
	a, err := agree(context.Background(), []string{"x", "a", "b", "c"}, false, ask)
	if err != nil || a.String() != "203.0.113.7" {
		t.Error(a, err)
	}
	if _, err := agree(context.Background(), []string{"a", "d"}, false, ask); err == nil || !strings.Contains(err.Error(), "agree") {
		t.Error("two different ones were taken", err)
	}
	if _, err := agree(context.Background(), []string{"x", "b"}, false, ask); err == nil {
		t.Error("a private address was taken")
	}
	if _, err := agree(context.Background(), []string{"a", "c"}, true, ask); err == nil {
		t.Error("IPv4 for IPv6")
	}
}

type world struct {
	*Manager
	now   time.Time
	mu    sync.Mutex
	asked []string
	ip    string
	reply string
}

func start(t *testing.T) *world {
	w := &world{now: time.Unix(1800000000, 0), ip: "203.0.113.7", reply: "good 203.0.113.7"}
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, q *http.Request) {
		w.mu.Lock()
		defer w.mu.Unlock()
		u, p, _ := q.BasicAuth()
		w.asked = append(w.asked, q.URL.Path+"?"+q.URL.RawQuery+" "+u+":"+p)
		if strings.HasPrefix(q.URL.Path, "/duck") {
			io.WriteString(rw, "OK")
			return
		}
		io.WriteString(rw, w.reply)
	}))
	t.Cleanup(srv.Close)
	w.Manager = &Manager{File: filepath.Join(t.TempDir(), "ddns.toml"), Now: func() time.Time { return w.now },
		Bases: map[string]string{"duckdns": srv.URL + "/duck", "noip": srv.URL + "/noip", "dynu": srv.URL + "/dynu", "desec": srv.URL + "/desec"},
		Ask: func(_ context.Context, n string) (netip.Addr, error) {
			if n == "tcp6" {
				return netip.MustParseAddr("2001:db8::1"), nil
			}
			return netip.MustParseAddr(w.ip), nil
		}}
	if err := w.Load(); err != nil {
		t.Fatal(err)
	}
	return w
}

func (w *world) took() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	l := w.asked
	w.asked = nil
	return l
}

func TestUpdates(t *testing.T) {
	w := start(t)
	err := w.Set(Settings{On: true, Names: []Name{{Name: "Home.duckdns.org", Provider: "duckdns", Token: "tok", IPv6: true}, {Name: "x.ddns.net", Provider: "noip", User: "me", Token: "pw"}}})
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(w.File); !strings.Contains(string(b), "tok") {
		t.Error("the token isn't kept")
	}
	if fi, _ := os.Stat(w.File); fi.Mode().Perm() != 0o600 {
		t.Error("others may read the tokens")
	}
	w.Run(context.Background(), false)
	l := w.took()
	if len(l) != 2 || !strings.Contains(l[0], "domains=home") || !strings.Contains(l[0], "ipv6=2001") || !strings.Contains(l[1], "/noip?hostname=x.ddns.net&myip=203.0.113.7 me:pw") || strings.Contains(l[1], "myipv6") {
		t.Error(l)
	}
	w.now = w.now.Add(Every)
	w.Run(context.Background(), false)
	if l := w.took(); len(l) != 0 {
		t.Error("told without a change", l)
	}
	w.ip = "203.0.113.8"
	w.Run(context.Background(), false)
	if l := w.took(); len(l) != 2 {
		t.Error("not told about the change", l)
	}
	v := w.View()
	if v.IP4 != "203.0.113.8" || v.Names[1].IP4 != "203.0.113.8" || !v.Names[0].Token || v.Names[0].Name.Token != "" || !v.Names[1].Token {
		b, _ := json.Marshal(v)
		t.Errorf("%s", b)
	}

	// A refusal is tried again each time, and after three it's a problem.
	w.reply = "badauth"
	w.ip = "203.0.113.9"
	for range 3 {
		w.Run(context.Background(), false)
	}
	if p := w.Problems(); len(p) != 1 || p[0].Name != "x.ddns.net" || !strings.Contains(p[0].Why, "refused") {
		t.Error(p)
	}
	w.reply = "nochg 203.0.113.9"
	w.Run(context.Background(), false)
	if p := w.Problems(); len(p) != 0 {
		t.Error(p)
	}

	// The token stays when it's left empty, and the name is told anew when it changes.
	if err := w.Set(Settings{On: true, Names: []Name{{Name: "x.ddns.net", Provider: "noip", User: "you"}}}); err != nil {
		t.Fatal(err)
	}
	w.took()
	w.Run(context.Background(), false)
	if l := w.took(); len(l) != 1 || !strings.HasSuffix(l[0], "you:pw") {
		t.Error(l)
	}
	if _, tok, ok := w.Credentials("noip"); !ok || tok != "pw" {
		t.Error("credentials")
	}
}

func TestRefuses(t *testing.T) {
	w := start(t)
	for _, n := range []Name{
		{Name: "home", Provider: "duckdns", Token: "t"},
		{Name: "home.example.com", Provider: "duckdns", Token: "t"},
		{Name: "a.example.com", Provider: "nobody", Token: "t"},
		{Name: "a.example.com", Provider: "noip", Token: "t"},
		{Name: "a.example.com", Provider: "dyndns2", User: "u", Token: "t", URL: "http://example.com/nic/update"},
		{Name: "a.example.com", Provider: "cloudflare"},
	} {
		if err := w.Set(Settings{Names: []Name{n}}); err == nil {
			t.Error("taken:", n)
		}
	}
}

func TestCloudflare(t *testing.T) {
	var mu sync.Mutex
	var did []string
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, q *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if q.Header.Get("Authorization") != "Bearer cf" {
			rw.WriteHeader(403)
			io.WriteString(rw, `{"success":false,"errors":[{"message":"Invalid token"}]}`)
			return
		}
		did = append(did, q.Method+" "+q.URL.Path+"?"+q.URL.RawQuery)
		switch {
		case q.URL.Path == "/zones" && q.URL.Query().Get("name") == "example.com":
			io.WriteString(rw, `{"success":true,"result":[{"id":"z1"}]}`)
		case q.URL.Path == "/zones":
			io.WriteString(rw, `{"success":true,"result":[]}`)
		case q.Method == "GET" && q.URL.Query().Get("type") == "A":
			io.WriteString(rw, `{"success":true,"result":[{"id":"r1","content":"198.51.100.1"}]}`)
		case q.Method == "GET":
			io.WriteString(rw, `{"success":true,"result":[]}`)
		default:
			io.WriteString(rw, `{"success":true,"result":{}}`)
		}
	}))
	defer srv.Close()
	m := &Manager{Bases: map[string]string{"cloudflare": srv.URL}}
	err := m.cloudflare(context.Background(), Name{Name: "home.example.com", Provider: "cloudflare", Token: "cf"}, netip.MustParseAddr("203.0.113.7"), netip.MustParseAddr("2001:db8::1"))
	if err != nil {
		t.Fatal(err)
	}
	want := "GET /zones?name=home.example.com|GET /zones?name=example.com|GET /zones/z1/dns_records?type=A&name=home.example.com|PATCH /zones/z1/dns_records/r1?|GET /zones/z1/dns_records?type=AAAA&name=home.example.com|POST /zones/z1/dns_records?"
	if strings.Join(did, "|") != want {
		t.Error(strings.Join(did, "\n"))
	}
	err = m.cloudflare(context.Background(), Name{Name: "home.example.com", Token: "wrong"}, netip.MustParseAddr("203.0.113.7"), netip.Addr{})
	if err == nil || !strings.Contains(err.Error(), "Invalid token") {
		t.Error(err)
	}
}
