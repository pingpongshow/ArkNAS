package web

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"html"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"arrayinspect/internal/manage"
	"arrayinspect/internal/names"
)

// passing marks requests that went through here, so that a name that leads back to this
// server doesn't go round for ever.
const passing = "X-Arknas-Passing"

type way struct {
	names.Way
	proxy *httputil.ReverseProxy
}

func hostOf(q *http.Request) string {
	h := q.Host
	if x, _, err := net.SplitHostPort(h); err == nil {
		h = x
	}
	return names.Clean(h)
}

func (s *Server) wayTo(host string) *way {
	if m := s.ways.Load(); m != nil {
		return (*m)[host]
	}
	return nil
}

// WatchNames follows the list of names and where they lead.
func (s *Server) WatchNames(ctx context.Context) {
	var looked time.Time
	for t := time.NewTicker(3 * time.Second); ; {
		c, stop := context.WithTimeout(ctx, 10*time.Second)
		if ws, err := s.askNames(c); err == nil { // else the old ones stay
			s.SetNames(ws)
		}
		s.askGuard(c)
		stop()
		if time.Since(looked) > 30*time.Second {
			n := ownNets()
			s.nets.Store(&n)
			looked = time.Now()
		}
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}

func (s *Server) askNames(ctx context.Context) (ws []names.Way, err error) {
	q, err := http.NewRequestWithContext(ctx, "GET", "http://arknas/names", nil)
	if err != nil {
		return nil, err
	}
	r, err := (&http.Client{Transport: s.manager()}).Do(q)
	if err != nil {
		return nil, err
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s", r.Status)
	}
	return ws, json.NewDecoder(r.Body).Decode(&ws)
}

// SetNames keeps connections to programs whose entry hasn't changed.
func (s *Server) SetNames(ws []names.Way) {
	m := map[string]*way{}
	for _, w := range ws {
		if old := s.wayTo(w.Host); old != nil && old.Way == w {
			m[w.Host] = old
			continue
		}
		x := &way{Way: w}
		if u, err := url.Parse(w.To); err == nil && w.To != "" {
			x.proxy = passOn(u, w.What)
		}
		m[w.Host] = x
	}
	s.ways.Store(&m)
}

func passOn(to *url.URL, what string) *httputil.ReverseProxy {
	t := &http.Transport{DialContext: (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext, TLSHandshakeTimeout: 10 * time.Second,
		MaxIdleConnsPerHost: 20, IdleConnTimeout: time.Minute, DisableCompression: true}
	// At home, programs make their own certificates, which nobody can check.
	if a, err := netip.ParseAddr(to.Hostname()); err == nil && (a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast()) || strings.HasSuffix(to.Hostname(), ".local") {
		t.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	}
	return &httputil.ReverseProxy{
		Transport: t, FlushInterval: -1, ErrorLog: log.New(nowhere{}, "", 0),
		Rewrite: func(p *httputil.ProxyRequest) {
			p.SetURL(to)
			p.Out.Host = p.In.Host // programs make addresses of their own pages from it
			for h := range p.Out.Header {
				if strings.HasPrefix(h, "X-Arknas-") || h == "X-Real-Ip" {
					p.Out.Header.Del(h)
				}
			}
			p.SetXForwarded() // what a visitor claims about it was removed before
			p.Out.Header.Set("X-Real-Ip", p.Out.Header.Get("X-Forwarded-For"))
			p.Out.Header.Set(passing, "1")
			// Browsers don't send our cookie to other names. This is for those that do it wrong.
			// The others go on letter by letter.
			lines := p.Out.Header["Cookie"]
			p.Out.Header.Del("Cookie")
			for _, l := range lines {
				var keep []string
				for _, c := range strings.Split(l, ";") {
					if n, _, _ := strings.Cut(strings.TrimSpace(c), "="); n != manage.Cookie && n != manage.PlainCookie {
						keep = append(keep, strings.TrimSpace(c))
					}
				}
				if len(keep) > 0 {
					p.Out.Header.Add("Cookie", strings.Join(keep, "; "))
				}
			}
		},
		ErrorHandler: func(w http.ResponseWriter, q *http.Request, err error) {
			if q.Context().Err() == nil {
				say(w, http.StatusBadGateway, what+" doesn't answer", "It may still be starting. If it stays like this, look whether it runs, and whether its port is right.")
			}
		},
	}
}

func say(w http.ResponseWriter, code int, title, text string) {
	headers(w.Header())
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	fmt.Fprintf(w, "<!doctype html><html lang=en><meta name=viewport content=\"width=device-width\"><meta name=color-scheme content=\"light dark\"><title>%[1]s</title><h1>%[1]s</h1><p>%[2]s</p></html>\n", html.EscapeString(title), html.EscapeString(text))
}

// Named answers for the names, and leaves everything else to the server's own pages.
func (s *Server) Named(own http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		x := s.wayTo(hostOf(q))
		if s.closed(q, x) {
			say(w, http.StatusForbidden, "Not open to the internet", "This answers only at home and over the VPN.")
			return
		}
		if x == nil {
			own.ServeHTTP(w, q)
			return
		}
		if x.Public && x.Only == "home" && !s.atHome(q) {
			say(w, http.StatusForbidden, x.Host+" is only for the home network", "Connect over the VPN, and try again.")
			return
		}
		if x.Public && x.Only == "signin" && q.TLS != nil {
			if q.URL.Path == signPath {
				s.signIn(w, q, x.Host)
				return
			}
			if !s.signedIn(q, x.Host) {
				http.Redirect(w, q, signPath+"?next="+url.QueryEscape(q.URL.RequestURI()), http.StatusSeeOther)
				return
			}
		}
		switch {
		case q.Header.Get(passing) != "":
			say(w, http.StatusLoopDetected, x.Host+" leads back to this server", "Choose another address for it.")
		case (x.Safe || x.Public) && q.TLS == nil:
			s.Redirect(w, q)
		case x.proxy == nil:
			say(w, http.StatusBadGateway, x.What+" isn't there", strings.ToUpper(x.Why[:min(1, len(x.Why))])+x.Why[min(1, len(x.Why)):]+".")
		case x.Start != "" && q.URL.Path == "/" && q.Method == "GET" && q.URL.RawQuery == "":
			http.Redirect(w, q, x.Start, http.StatusTemporaryRedirect)
		default:
			// Films and uploads take as long as they take.
			c := http.NewResponseController(w)
			c.SetReadDeadline(time.Time{})
			c.SetWriteDeadline(time.Time{})
			x.proxy.ServeHTTP(w, q)
		}
	})
}
