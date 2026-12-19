package web

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"arrayinspect/internal/manage"
)

// What is reached from the internet. When names are public, only they are: the server's own
// pages and the other names answer only at home and over the VPN, unless the owner chose
// otherwise for the own pages.

// cgnat is where Tailscale gives its addresses, and some providers too.
var cgnat = netip.MustParsePrefix("100.64.0.0/10")

// homeAddr says whether a visitor is at home or comes over the VPN: a private address, or one in
// a network of one of the server's own interfaces, which also covers IPv6 at home.
func homeAddr(a netip.Addr, nets []netip.Prefix) bool {
	a = a.Unmap()
	if a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast() || cgnat.Contains(a) {
		return true
	}
	for _, n := range nets {
		if n.Contains(a) {
			return true
		}
	}
	return false
}

// ownNets are the networks of the server's interfaces. IPv6 ones are taken as /64.
func ownNets() []netip.Prefix {
	as, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	var out []netip.Prefix
	for _, a := range as {
		p, err := netip.ParsePrefix(a.String())
		if err != nil || !p.Addr().IsGlobalUnicast() {
			continue
		}
		if p.Addr().Is6() && p.Bits() > 64 {
			p = netip.PrefixFrom(p.Addr(), 64)
		}
		out = append(out, p.Masked())
	}
	return out
}

func client(q *http.Request) netip.Addr {
	h, _, err := net.SplitHostPort(q.RemoteAddr)
	if err != nil {
		h = q.RemoteAddr
	}
	a, _ := netip.ParseAddr(h)
	return a
}

func (s *Server) atHome(q *http.Request) bool {
	var nets []netip.Prefix
	if n := s.nets.Load(); n != nil {
		nets = *n
	}
	return homeAddr(client(q), nets)
}

// closed says whether a request from the internet is refused: everything but public names,
// once there are any.
func (s *Server) closed(q *http.Request, x *way) bool {
	g := s.guard.Load()
	if g == nil || !g.Public || s.atHome(q) {
		return false
	}
	if x == nil {
		return !g.Admin
	}
	return !x.Public
}

func (s *Server) askGuard(ctx context.Context) error {
	q, err := http.NewRequestWithContext(ctx, "GET", "http://arknas/guard", nil)
	if err != nil {
		return err
	}
	r, err := (&http.Client{Transport: s.manager()}).Do(q)
	if err != nil {
		return err
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		return fmt.Errorf("%s", r.Status)
	}
	var g manage.Guard
	if err := json.NewDecoder(r.Body).Decode(&g); err != nil {
		return err
	}
	s.guard.Store(&g)
	return nil
}

const challenge = "/.well-known/acme-challenge/"

// Challenged answers Let's Encrypt, which looks on port 80 whether a name leads here.
func (s *Server) Challenged(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		token, ok := strings.CutPrefix(q.URL.Path, challenge)
		if !ok {
			next.ServeHTTP(w, q)
			return
		}
		if q.Method != "GET" || token == "" || strings.ContainsAny(token, "/?#%") || len(token) > 200 {
			http.NotFound(w, q)
			return
		}
		ctx, stop := context.WithTimeout(q.Context(), 5*time.Second)
		defer stop()
		r, err := http.NewRequestWithContext(ctx, "GET", "http://arknas/acme/"+url.PathEscape(token), nil)
		if err == nil {
			var a *http.Response
			if a, err = (&http.Client{Transport: s.transport()}).Do(r); err == nil {
				defer a.Body.Close()
				if a.StatusCode == http.StatusOK {
					w.Header().Set("Content-Type", "text/plain")
					io.Copy(w, io.LimitReader(a.Body, 4096))
					return
				}
			}
		}
		http.NotFound(w, q)
	})
}

// ---- signing in before a public name

const signPath = "/.arknas/signin"

// signedIn asks the management service whether the cookie belongs to a session. Answers are
// kept for half a minute.
func (s *Server) signedIn(q *http.Request, host string) bool {
	c, err := q.Cookie(manage.Cookie)
	if err != nil || c.Value == "" {
		return false
	}
	if t, ok := s.passes.Load(host + " " + c.Value); ok && time.Now().Before(t.(time.Time)) {
		return true
	}
	ctx, stop := context.WithTimeout(q.Context(), 5*time.Second)
	defer stop()
	r, err := http.NewRequestWithContext(ctx, "GET", "http://arknas/api/v1/auth", nil)
	if err != nil {
		return false
	}
	s.mark(r, q, host)
	r.AddCookie(&http.Cookie{Name: manage.Cookie, Value: c.Value})
	a, err := (&http.Client{Transport: s.transport()}).Do(r)
	if err != nil {
		return false
	}
	defer a.Body.Close()
	var me manage.Me
	if a.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(a.Body, 1<<20)).Decode(&me) != nil || me.User == "" {
		return false
	}
	s.passes.Store(host+" "+c.Value, time.Now().Add(30*time.Second))
	return true
}

func (s *Server) mark(r, q *http.Request, host string) {
	r.Header.Set(manage.ClientHeader, client(q).String())
	r.Header.Set(manage.HostHeader, host)
	r.Header.Set(manage.SafeHeader, "1")
}

// signIn shows a small form for the name, and signs in with the server's accounts.
func (s *Server) signIn(w http.ResponseWriter, q *http.Request, host string) {
	next := q.URL.Query().Get("next")
	if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.HasPrefix(next, "/\\") {
		next = "/"
	}
	why := ""
	if q.Method == "POST" {
		q.Body = http.MaxBytesReader(w, q.Body, 16<<10)
		if err := q.ParseForm(); err == nil {
			b, _ := json.Marshal(manage.Login{Name: q.PostForm.Get("name"), Password: q.PostForm.Get("password"), Code: q.PostForm.Get("code")})
			ctx, stop := context.WithTimeout(q.Context(), 10*time.Second)
			defer stop()
			r, _ := http.NewRequestWithContext(ctx, "POST", "http://arknas/api/v1/auth/login", strings.NewReader(string(b)))
			s.mark(r, q, host)
			r.Header.Set("Origin", "https://"+host)
			r.Header.Set("Content-Type", "application/json")
			if a, err := (&http.Client{Transport: s.transport()}).Do(r); err != nil {
				why = "The server doesn't answer."
			} else {
				var f struct {
					Error string `json:"error"`
				}
				json.NewDecoder(io.LimitReader(a.Body, 1<<20)).Decode(&f)
				a.Body.Close()
				if a.StatusCode == http.StatusOK {
					for _, c := range a.Header.Values("Set-Cookie") {
						w.Header().Add("Set-Cookie", c)
					}
					http.Redirect(w, q, next, http.StatusSeeOther)
					return
				}
				why = "That didn't work: " + f.Error + "."
				if f.Error == "" {
					why = "The name or the password isn't right."
				}
			}
		}
	}
	headers(w.Header())
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	code := http.StatusUnauthorized
	if why != "" {
		code = http.StatusForbidden
	}
	w.WriteHeader(code)
	fmt.Fprintf(w, `<!doctype html><html lang=en><meta name=viewport content="width=device-width"><meta name=color-scheme content="light dark"><title>Sign in</title>
<body><h1>Sign in</h1><p>%s needs an account of this server.</p>%s
<form method=post action="%s?next=%s"><p><label>Name<br><input name=name autocomplete=username required autofocus></label></p><p><label>Password<br><input name=password type=password autocomplete=current-password required></label></p><p><label>Code from the authenticator app, if there is one<br><input name=code inputmode=numeric autocomplete=one-time-code></label></p><p><button>Sign in</button></p></form></body></html>
`, html.EscapeString(host), map[bool]string{true: "<p><strong>" + html.EscapeString(why) + "</strong></p>"}[why != ""], signPath, url.QueryEscape(next))
}
