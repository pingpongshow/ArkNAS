// Package web is the only part of the server's pages that talks to the network. It hasn't
// any rights: it can show our files, and pass requests on to the management service, which
// decides about each one.
package web

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"arrayinspect/internal/manage"
	"arrayinspect/internal/names"
	"arrayinspect/internal/rest"
)

// Server is the web server.
type Server struct {
	Manager string // the management service's socket
	Files   fs.FS  // our pages
	Port    string // of the safe connection, such as "443"
	// Plain means that the pages are offered with http://, unencrypted, because the owner
	// didn't switch https:// on. Then there is no safe connection.
	Plain bool

	once   sync.Once
	way    sync.Once
	line   *http.Transport
	proxy  *httputil.ReverseProxy
	mu     sync.Mutex
	certs  map[string]seen // by name; "" is the server itself
	ways   atomic.Pointer[map[string]*way]
	guard  atomic.Pointer[manage.Guard] // what is reached from the internet
	nets   atomic.Pointer[[]netip.Prefix]
	passes sync.Map // sessions that were seen, by name and cookie, until when
}

type seen struct {
	*tls.Certificate
	at time.Time
}

// manager is how the management service is reached.
func (s *Server) manager() *http.Transport {
	t := s.transport().Clone()
	t.DisableKeepAlives = true
	return t
}

// transport is shared by all questions, so that they share its connections too.
func (s *Server) transport() *http.Transport {
	s.way.Do(func() {
		s.line = &http.Transport{MaxIdleConnsPerHost: 20, IdleConnTimeout: time.Minute, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", s.Manager)
		}}
	})
	return s.line
}

// Policy is what browsers may do with our pages: nothing from elsewhere, and no page from
// elsewhere may show ours inside it.
const Policy = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; media-src 'self'; font-src 'self'; connect-src 'self'; manifest-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'"

// Handler answers on the safe connection.
func (s *Server) Handler() http.Handler {
	s.once.Do(func() {
		s.proxy = &httputil.ReverseProxy{
			Rewrite: func(p *httputil.ProxyRequest) {
				p.Out.URL.Scheme, p.Out.URL.Host = "http", "arknas"
				for h := range p.Out.Header {
					if strings.HasPrefix(h, "X-Arknas-") || strings.HasPrefix(h, "X-Forwarded") || h == "Forwarded" {
						p.Out.Header.Del(h)
					}
				}
				host, _, err := net.SplitHostPort(p.In.RemoteAddr)
				if err != nil {
					host = p.In.RemoteAddr
				}
				p.Out.Header.Set(manage.ClientHeader, host)
				p.Out.Header.Set(manage.HostHeader, p.In.Host)
				switch {
				case p.In.TLS != nil:
					p.Out.Header.Set(manage.SafeHeader, "1")
				case s.Plain:
					p.Out.Header.Set(manage.SafeHeader, "0")
				}
			},
			Transport: s.transport(), FlushInterval: -1,
			ErrorLog: log.New(nowhere{}, "", 0),
			ErrorHandler: func(w http.ResponseWriter, q *http.Request, err error) {
				if q.Context().Err() == nil {
					rest.Refuse(w, rest.Fail(http.StatusBadGateway, "failed", "the management service doesn't answer. The server's log says why"))
				}
			},
		}
	})
	files := http.FileServerFS(s.Files)
	return http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		h := w.Header()
		headers(h)
		if q.URL.Path == "/api/v1/files/upload" { // a film over a slow connection
			http.NewResponseController(w).SetReadDeadline(time.Now().Add(48 * time.Hour))
		}
		if q.URL.Path == "/api/v1/system/update/file" { // it's large, and the stick is slow
			http.NewResponseController(w).SetReadDeadline(time.Now().Add(2 * time.Hour))
		}
		if q.URL.Path == "/api" || strings.HasPrefix(q.URL.Path, "/api/") {
			s.proxy.ServeHTTP(w, q)
			return
		}
		if q.Method != "GET" && q.Method != "HEAD" {
			http.Error(w, "This can only be read.", http.StatusMethodNotAllowed)
			return
		}
		// Every address without a file is one of the pages that our program draws itself.
		p := strings.TrimPrefix(path.Clean("/"+q.URL.Path), "/")
		if x, err := fs.Stat(s.Files, p); p == "" || err != nil || x.IsDir() {
			// The names of shares, people, containers and machines may have a dot in them. Our own
			// files are at the top, and in one folder.
			if p != "" && strings.Contains(path.Base(p), ".") && (!strings.Contains(p, "/") || strings.HasPrefix(p, "lasting/")) {
				http.NotFound(w, q)
				return
			}
			h.Set("Cache-Control", "no-cache")
			http.ServeFileFS(w, q, s.Files, "index.html")
			return
		}
		h.Set("Cache-Control", "no-cache")
		if strings.HasPrefix(p, "lasting/") { // their names change with the contents
			h.Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		files.ServeHTTP(w, q)
	})
}

func headers(h http.Header) {
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Content-Security-Policy", Policy)
}

type nowhere struct{}

func (nowhere) Write(b []byte) (int, error) { return len(b), nil }

// Certificate gets ours from the management service, and asks again after a few seconds, because
// the server may get another name.
func (s *Server) Certificate(h *tls.ClientHelloInfo) (*tls.Certificate, error) {
	name := ""
	if h != nil {
		if n := names.Clean(h.ServerName); s.wayTo(n) != nil {
			name = n
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	old := s.certs[name]
	if old.Certificate != nil && time.Since(old.at) < 5*time.Second {
		return old.Certificate, nil
	}
	c, err := s.fetch(name)
	if err != nil {
		if old.Certificate != nil {
			return old.Certificate, nil
		}
		return nil, err
	}
	if s.certs == nil || len(s.certs) > 200 {
		s.certs = map[string]seen{}
	}
	s.certs[name] = seen{c, time.Now()}
	return c, nil
}

func (s *Server) fetch(name string) (*tls.Certificate, error) {
	ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	q, err := http.NewRequestWithContext(ctx, "GET", "http://arknas/certificate?name="+url.QueryEscape(name), nil)
	if err != nil {
		return nil, err
	}
	r, err := (&http.Client{Transport: s.transport()}).Do(q)
	if err != nil {
		return nil, err
	}
	defer r.Body.Close()
	var p manage.Pair
	if r.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the management service has no certificate (%s)", r.Status)
	}
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		return nil, err
	}
	c, err := tls.X509KeyPair([]byte(p.Cert), []byte(p.Key))
	return &c, err
}

// Ports asks the management service where the pages are offered.
func (s *Server) Ports(ctx context.Context) (p manage.Ports, err error) {
	q, err := http.NewRequestWithContext(ctx, "GET", "http://arknas/ports", nil)
	if err != nil {
		return p, err
	}
	r, err := (&http.Client{Transport: s.transport()}).Do(q)
	if err != nil {
		return p, err
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		return p, fmt.Errorf("%s", r.Status)
	}
	return p, json.NewDecoder(r.Body).Decode(&p)
}

// Redirect answers on the connection that isn't safe. It only says where to go.
func (s *Server) Redirect(w http.ResponseWriter, q *http.Request) {
	host := q.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if host == "" || strings.ContainsAny(host, "/\\@?# \"<>") {
		http.Error(w, "unknown address", http.StatusBadRequest)
		return
	}
	if s.Port != "443" {
		host = net.JoinHostPort(host, s.Port)
	} else if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	// For now, in case the port is changed later. Browsers would remember a lasting answer.
	http.Redirect(w, q, "https://"+host+q.URL.RequestURI(), http.StatusTemporaryRedirect)
}

// Serve runs both until the context ends. Without a safe connection, the pages are at the plain one.
func (s *Server) Serve(ctx context.Context, safe, plain net.Listener) error {
	quiet := log.New(nowhere{}, "", 0) // every port scan would leave a line otherwise
	a := &http.Server{Handler: s.Challenged(s.Named(s.Handler())), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 5 * time.Minute, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 64 << 10, ErrorLog: quiet,
		TLSConfig: &tls.Config{MinVersion: tls.VersionTLS12, CipherSuites: strong, GetCertificate: s.Certificate}}
	b := &http.Server{Handler: s.Challenged(s.Named(http.HandlerFunc(s.Redirect))), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 10 * time.Second, MaxHeaderBytes: 16 << 10, ErrorLog: quiet}
	if safe == nil {
		b = &http.Server{Handler: s.Challenged(s.Named(s.Handler())), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 5 * time.Minute, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 64 << 10, ErrorLog: quiet}
	}
	end := make(chan error, 2)
	if safe != nil {
		go func() { end <- a.ServeTLS(safe, "", "") }()
	}
	if plain != nil {
		go func() { end <- b.Serve(plain) }()
	}
	select {
	case err := <-end:
		return err
	case <-ctx.Done():
	}
	c, stop := context.WithTimeout(context.Background(), 3*time.Second)
	defer stop()
	a.Shutdown(c)
	b.Shutdown(c)
	a.Close()
	b.Close()
	return nil
}

// strong is what browsers of the last ten years know. Go would also offer older ways that
// don't protect the length of what is sent as well.
var strong = []uint16{
	tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256, tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384, tls.TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256,
	tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256, tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384, tls.TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256,
}
