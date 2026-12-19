package web

import (
	"bufio"
	"context"
	"crypto/tls"
	"io/fs"
	"log"
	"net"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The home page has a port of its own. What everybody at home may see comes also without
// encryption there, because the server's own certificate makes browsers warn people. As soon as
// somebody signs in, it has to be the safe connection, which is at the same port.

// homeAsks are the only requests that pass at that port. Those for signed-in people work just
// with the safe connection: browsers don't even send the cookie with the other one.
var homeAsks = []string{"GET /auth", "GET /auth/look", "POST /auth/login", "POST /auth/logout", "GET /home", "GET /home/all", "PUT /home/settings", "GET /home/background", "GET /home/widgets"}
var plainAsks = []string{"GET /auth/look", "GET /home", "GET /home/background", "GET /home/widgets"}

// HomeHandler answers at the home page's port.
func (s *Server) HomeHandler() http.Handler {
	all := s.Handler()
	return http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		p := path.Clean("/" + q.URL.Path)
		if a, ok := strings.CutPrefix(p, "/api/v1"); ok || p == "/api" || strings.HasPrefix(p, "/api/") {
			asks := homeAsks
			if q.TLS == nil && !s.Plain {
				asks = plainAsks
			}
			one, isIcon := strings.CutPrefix(a, "/home/icon/")
			if !slices.Contains(asks, q.Method+" "+a) && (q.Method != "GET" || !isIcon || one == "") {
				http.NotFound(w, q)
				return
			}
			all.ServeHTTP(w, q)
			return
		}
		if q.TLS == nil && !s.Plain && p != "/" && !strings.HasPrefix(p, "/lasting/") && p != "/icon.svg" {
			s.safe(w, q)
			return
		}
		if p == "/" || p == "/admin" {
			if q.Method != "GET" && q.Method != "HEAD" {
				http.Error(w, "This can only be read.", http.StatusMethodNotAllowed)
				return
			}
			headers(w.Header())
			w.Header().Set("Cache-Control", "no-cache")
			http.ServeFileFS(w, q, s.Files, "home.html")
			return
		}
		if x, err := fs.Stat(s.Files, strings.TrimPrefix(p, "/")); err != nil || x.IsDir() || strings.HasSuffix(p, ".html") {
			http.NotFound(w, q)
			return
		}
		all.ServeHTTP(w, q)
	})
}

// safe sends somebody to the safe connection at the same port.
func (s *Server) safe(w http.ResponseWriter, q *http.Request) {
	if q.Host == "" || strings.ContainsAny(q.Host, "/\\@?# \"<>") {
		http.Error(w, "unknown address", http.StatusBadRequest)
		return
	}
	http.Redirect(w, q, "https://"+q.Host+q.URL.RequestURI(), http.StatusTemporaryRedirect)
}

// WatchHome offers the home page where the settings say, and follows when they change.
func (s *Server) WatchHome(ctx context.Context) {
	at, close, failed := 0, func() {}, 0
	defer func() { close() }()
	for t := time.NewTicker(3 * time.Second); ; {
		c, stop := context.WithTimeout(ctx, 5*time.Second)
		p, err := s.Ports(c)
		stop()
		if err == nil && p.Home != at {
			close()
			at, close = 0, func() {}
			if p.Home != 0 {
				l, err := net.Listen("tcp", ":"+strconv.Itoa(p.Home))
				if err == nil {
					at, failed = p.Home, 0
					close = s.ServeHome(l)
				} else if failed != p.Home { // once is enough
					failed = p.Home
					log.Printf("the home page can't be at port %d: %v", p.Home, err)
				}
			}
		}
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}

// ServeHome answers both kinds of connections at one port, until the function it returns is called.
func (s *Server) ServeHome(l net.Listener) func() {
	b := &both{Listener: l, out: make(chan net.Conn), end: make(chan struct{}), tls: &tls.Config{MinVersion: tls.VersionTLS12, CipherSuites: strong, GetCertificate: s.Certificate, NextProtos: []string{"http/1.1"}}, few: make(chan bool, 200)}
	go b.work()
	v := &http.Server{Handler: s.HomeHandler(), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: time.Minute, IdleTimeout: time.Minute, MaxHeaderBytes: 64 << 10, ErrorLog: log.New(nowhere{}, "", 0)}
	go v.Serve(b)
	return func() {
		b.Close()
		v.Close()
	}
}

// both finds out from a connection's first byte which kind it is.
type both struct {
	net.Listener
	out  chan net.Conn
	end  chan struct{}
	few  chan bool
	tls  *tls.Config
	once sync.Once
}

func (b *both) work() {
	defer b.Close()
	for {
		c, err := b.Listener.Accept()
		if err != nil {
			select {
			case <-b.end:
				return
			case <-time.After(100 * time.Millisecond): // too many files, or the like
				continue
			}
		}
		select {
		case b.few <- true:
		default: // too many that say nothing
			c.Close()
			continue
		}
		go func() {
			defer func() { <-b.few }()
			c.SetReadDeadline(time.Now().Add(10 * time.Second))
			r := bufio.NewReader(c)
			first, err := r.Peek(1)
			if err != nil {
				c.Close()
				return
			}
			c.SetReadDeadline(time.Time{})
			var x net.Conn = &begun{c, r}
			if first[0] == 0x16 { // how TLS begins
				x = tls.Server(x, b.tls)
			}
			select {
			case b.out <- x:
			case <-b.end:
				c.Close()
			}
		}()
	}
}

func (b *both) Accept() (net.Conn, error) {
	select {
	case c := <-b.out:
		return c, nil
	case <-b.end:
		return nil, net.ErrClosed
	}
}

func (b *both) Close() (err error) {
	b.once.Do(func() { close(b.end); err = b.Listener.Close() })
	return err
}

// begun is a connection of which something was read already.
type begun struct {
	net.Conn
	r *bufio.Reader
}

func (b *begun) Read(p []byte) (int, error) { return b.r.Read(p) }
