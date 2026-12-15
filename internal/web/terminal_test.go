package web

import (
	"bufio"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"arrayinspect/internal/manage"
)

func (b *browser) cookie() string {
	u, _ := url.Parse(b.w.url)
	for _, c := range b.Jar.Cookies(u) {
		if c.Name == manage.Cookie {
			return c.Value
		}
	}
	return ""
}

type noSSH struct{}

func (noSSH) Use(bool, string) error      { return nil }
func (noSSH) Running() bool               { return false }
func (noSSH) Hash(string) (string, error) { return "$hash", nil }
func (noSSH) Root(string) error           { return nil }
func (noSSH) Free(int) error              { return nil }

// echo sends back what it gets.
type echo struct {
	*io.PipeReader
	w *io.PipeWriter
}

func newEcho() *echo                        { r, w := io.Pipe(); return &echo{r, w} }
func (e *echo) Write(b []byte) (int, error) { go e.w.Write(append([]byte{}, b...)); return len(b), nil }
func (e *echo) Size(int, int) error         { return nil }
func (e *echo) Close() error                { e.w.Close(); return nil }
func (e *echo) Why() string                 { return "it's over" }

// A command line of the server is for administrators who are signed in with a browser, and
// only for whoever opened it.
func TestTerminal(t *testing.T) {
	w := begin(t)
	a, b := w.sign("anna", "admin"), w.sign("bert", "admin")
	size := manage.Terminal{Cols: 80, Rows: 24}
	var tok manage.NewToken
	if s, c := a.do("POST", "/auth/tokens", manage.TokenWish{Password: "password of anna", Name: "x", Can: []string{"system:change", "docker:change"}, Days: 7}, &tok); s != 200 {
		t.Fatal(s, c)
	}
	key, plug, other, none := w.browser(), w.browser(), w.sign("vera", "viewer"), w.browser()
	key.h = map[string]string{"Authorization": "Bearer " + tok.Text}
	plug.h = map[string]string{"Authorization": "Bearer arknas_plugin_x"}
	across := *a
	across.h = map[string]string{"Sec-Fetch-Site": "cross-site"}
	away := *a
	away.h = map[string]string{"Origin": "https://elsewhere.example"}
	for _, p := range []string{"/terminals", "/docker/apps/box/terminal"} {
		key.wants(403, "forbidden", "POST", p, size)
		other.wants(403, "forbidden", "POST", p, size)
		across.wants(403, "forbidden", "POST", p, size)
		away.wants(403, "forbidden", "POST", p, size)
		none.wants(401, "sign-in", "POST", p, size)
		plug.wants(401, "sign-in", "POST", p, size)
	}
	var x manage.TerminalSeen
	if s, c := a.do("POST", "/terminals", size, &x); s != 200 || x.ID == "" {
		t.Fatal(s, c)
	}

	b.wants(404, "unknown", "GET", "/terminals/"+x.ID, nil)
	a.wants(404, "unknown", "GET", "/terminals/another", nil)

	u, _ := http.NewRequest("GET", w.url, nil)
	c, err := tls.Dial("tcp", u.Host, &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(10 * time.Second))
	io.WriteString(c, "GET /api/v1/terminals/"+x.ID+" HTTP/1.1\r\nHost: "+u.Host+"\r\nOrigin: https://"+u.Host+"\r\nCookie: "+manage.Cookie+"="+a.cookie()+"\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n\r\n")
	r := bufio.NewReader(c)
	for i := 0; ; i++ {
		l, err := r.ReadString('\n')
		if err != nil || i == 0 && !strings.Contains(l, " 101 ") {
			t.Fatal(l, err)
		}
		if l == "\r\n" {
			break
		}
	}
	get := func() string { return frame(t, r) }
	if s := get(); s != "\x01" {
		t.Errorf("%q", s)
	}
	send(c, "\x00hello")
	if s := get(); s != "\x00hello" {
		t.Errorf("%q", s)
	}
	// Switching terminals off ends it.
	m := struct {
		Terminal bool `json:"terminal"`
	}{}
	a.wants(200, "", "PUT", "/system/settings", m)
	w.m.Lines.Tidy()
	if s := get(); s != "\x02it's over" {
		t.Errorf("%q", s)
	}
	a.wants(409, "off", "POST", "/terminals", size)
}

func frame(t *testing.T, r *bufio.Reader) string {
	var h [2]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		t.Fatal(err)
	}
	b := make([]byte, h[1]&0x7f)
	io.ReadFull(r, b)
	return string(b)
}

func send(c net.Conn, s string) {
	c.Write(append([]byte{0x82, 0x80 | byte(len(s)), 0, 0, 0, 0}, s...))
}
