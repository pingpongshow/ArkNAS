package web

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"arrayinspect/internal/manage"
	"arrayinspect/internal/names"
)

func TestNamed(t *testing.T) {
	prog := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if q.Header.Get("Upgrade") == "echo" {
			w.Header().Set("Connection", "Upgrade")
			w.Header().Set("Upgrade", "echo")
			w.WriteHeader(101)
			c, b, _ := http.NewResponseController(w).Hijack()
			l, _ := b.ReadString('\n')
			c.Write([]byte("back " + l))
			c.Close()
			return
		}
		n, _ := io.Copy(io.Discard, q.Body)
		fmt.Fprintf(w, "%s %s host=%s for=%s proto=%s real=%s cookie=%s arknas=%s auth=%s n=%d", q.Method, q.URL.RequestURI(), q.Host, q.Header.Get("X-Forwarded-For"), q.Header.Get("X-Forwarded-Proto"), q.Header.Get("X-Real-Ip"), q.Header.Get("Cookie"), q.Header.Get("X-Arknas-Client"), q.Header.Get("Authorization"), n)
	}))
	defer prog.Close()
	s := &Server{Port: "443"}
	own := http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) { io.WriteString(w, "own pages") })
	front := httptest.NewServer(s.Named(own))
	defer front.Close()
	safe := httptest.NewTLSServer(s.Named(own))
	defer safe.Close()
	s.SetNames([]names.Way{{Host: "media.local", To: prog.URL, What: "jellyfin"}, {Host: "safe.local", To: prog.URL, Safe: true}, {Host: "hole.local", To: prog.URL, Start: "/admin"}, {Host: "off.local", What: "app<b>", Why: "app<b> doesn't run"},
		{Host: "dead.local", To: "http://127.0.0.1:1", What: "dead"}, {Host: "round.local", To: front.URL}})
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }, Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	ask := func(at, host, path string, body io.Reader) (*http.Response, string) {
		t.Helper()
		m := "GET"
		if body != nil {
			m = "POST"
		}
		q, _ := http.NewRequest(m, at+path, body)
		q.Host = host
		q.Header.Set("X-Forwarded-For", "6.6.6.6")
		q.Header.Set("X-Real-Ip", "6.6.6.6")
		q.Header.Set("X-Arknas-Client", "6.6.6.6")
		q.Header.Set("Authorization", "Basic x")
		q.Header.Set("Cookie", manage.Cookie+"=secret; theme=\"a b\"")
		r, err := c.Do(q)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		return r, string(b)
	}
	for _, h := range []string{"attic.local", "", "evil.example", "x.media.local", front.Listener.Addr().String()} {
		if _, b := ask(front.URL, h, "/", nil); b != "own pages" {
			t.Errorf("%q: %s", h, b)
		}
	}
	if r, b := ask(front.URL, "Media.local.:80", "/a%2Fb?c=d", nil); b != "GET /a%2Fb?c=d host=Media.local.:80 for=127.0.0.1 proto=http real=127.0.0.1 cookie=theme=\"a b\" arknas= auth=Basic x n=0" || r.Header.Get("Content-Security-Policy") != "" {
		t.Error(b, r.Header)
	}
	if _, b := ask(safe.URL, "media.local", "/", bytes.NewReader(make([]byte, 5<<20))); !strings.Contains(b, "POST / host=media.local") || !strings.Contains(b, "proto=https") || !strings.HasSuffix(b, "n=5242880") {
		t.Error(b)
	}
	if r, _ := ask(front.URL, "safe.local", "/x?y", nil); r.StatusCode != 307 || r.Header.Get("Location") != "https://safe.local/x?y" {
		t.Error(r.Header)
	}
	if r, _ := ask(front.URL, "hole.local", "/", nil); r.Header.Get("Location") != "/admin" {
		t.Error(r.Header)
	}
	if r, b := ask(front.URL, "off.local", "/", nil); r.StatusCode != 502 || !strings.Contains(b, "App&lt;b&gt; doesn't run.") && !strings.Contains(b, "App&lt;b&gt; doesn&#39;t run.") {
		t.Error(b)
	}
	if r, b := ask(front.URL, "dead.local", "/", nil); r.StatusCode != 502 || !strings.Contains(b, "dead doesn") {
		t.Error(b)
	}
	if r, _ := ask(front.URL, "round.local", "/", nil); r.StatusCode != 508 {
		t.Error("it goes round", r.Status)
	}
	// Live connections.
	n, err := net.Dial("tcp", front.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	fmt.Fprint(n, "GET / HTTP/1.1\r\nHost: media.local\r\nConnection: Upgrade\r\nUpgrade: echo\r\n\r\n")
	b := bufio.NewReader(n)
	if r, err := http.ReadResponse(b, nil); err != nil || r.StatusCode != 101 {
		t.Fatal(r, err)
	}
	fmt.Fprint(n, "hello\n")
	if l, _ := b.ReadString('\n'); l != "back hello\n" {
		t.Error(l)
	}
	s.SetNames(nil)
	if _, b := ask(front.URL, "media.local", "/", nil); b != "own pages" {
		t.Error("switched off, it still answers", b)
	}
}
