package docker

import (
	"bytes"
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// guessed is whether a port of a container answers as a web page: "http", "https" or "".
type guessed struct {
	scheme string
	at     time.Time
}

// probe asks a port on the server for a page. Any answer counts, also "not found" or "log in
// first", since such a program has a page. A port with TLS answers plain HTTP with an error
// about HTTPS.
var probe = func(ctx context.Context, ip string, port int) string {
	c := &http.Client{
		Timeout:       3 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport:     &http.Transport{Proxy: nil, TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}, // only to see that it answers
	}
	defer c.CloseIdleConnections()
	for _, s := range []string{"http", "https"} {
		q, err := http.NewRequestWithContext(ctx, "GET", s+"://"+net.JoinHostPort(ip, strconv.Itoa(port))+"/", nil)
		if err != nil {
			return ""
		}
		r, err := c.Do(q)
		if err != nil {
			continue
		}
		b, _ := io.ReadAll(io.LimitReader(r.Body, 1024))
		r.Body.Close()
		if s == "http" && r.StatusCode == http.StatusBadRequest && bytes.Contains(bytes.ToLower(b), []byte("https")) {
			continue
		}
		return s
	}
	return ""
}

// guess says whether the only port that a container publishes is a web page, as far as it
// was seen. If that isn't known yet, it's asked in the background. The caller holds mu.
func (m *Manager) guess(id, ip string, port int) string {
	if ip == "" || ip == "0.0.0.0" || ip == "::" {
		ip = "127.0.0.1"
	}
	k := id + " " + ip + " " + strconv.Itoa(port)
	g, ok := m.guesses[k]
	if ok && (g.scheme != "" && time.Since(g.at) < time.Hour || time.Since(g.at) < 10*time.Minute) || m.guessing[k] {
		return g.scheme
	}
	if m.guesses == nil {
		m.guesses, m.guessing = map[string]guessed{}, map[string]bool{}
	}
	if len(m.guessing) >= 4 {
		return g.scheme
	}
	m.guessing[k] = true
	go func() {
		ctx, end := context.WithTimeout(context.Background(), 8*time.Second)
		defer end()
		s := probe(ctx, ip, port)
		m.mu.Lock()
		defer m.mu.Unlock()
		delete(m.guessing, k)
		for o := range m.guesses { // of containers that are gone
			if time.Since(m.guesses[o].at) > 24*time.Hour {
				delete(m.guesses, o)
			}
		}
		m.guesses[k] = guessed{s, time.Now()}
	}()
	return g.scheme
}

// usual says whether a page is an address on the web.
func webAddr(w string) bool {
	return strings.HasPrefix(w, "http://") || strings.HasPrefix(w, "https://")
}
