// Package outgoing leads what the server asks from the internet through a proxy, where a
// network demands that. Addresses at home are always asked directly.
package outgoing

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/BurntSushi/toml"
)

// Config is the proxy. Without a server there is none.
type Config struct {
	Server   string   `toml:"server" json:"server"`     // such as "proxy.example.com:3128"
	TLS      bool     `toml:"tls,omitempty" json:"tls"` // the way to it is encrypted too
	User     string   `toml:"user,omitempty" json:"user"`
	Password string   `toml:"password,omitempty" json:"password,omitempty"` // never shown again. Empty keeps the known one
	Known    bool     `toml:"-" json:"known"`                               // there is a password
	Direct   []string `toml:"direct,omitempty" json:"direct"`               // names and networks that are asked without it
}

// Manager keeps it.
type Manager struct {
	File    string // "/etc/arknas/proxy.toml"
	Env     string // "/run/arknas/proxy.env", for other programs
	Persist func() error

	mu sync.RWMutex
	c  Config
}

var (
	host = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)
	name = regexp.MustCompile(`^\.?[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)
	// home are those that a proxy outside couldn't reach.
	home = []string{"localhost", "127.0.0.0/8", "::1/128", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "169.254.0.0/16", "100.64.0.0/10", "fc00::/7", "fe80::/10", ".local", ".lan", ".internal", ".home.arpa"}
)

func (c Config) valid() error {
	if c.Server == "" {
		if c.User != "" || c.Password != "" || len(c.Direct) > 0 || c.TLS {
			return errors.New("give the address of the proxy, or leave everything empty")
		}
		return nil
	}
	i := strings.LastIndexByte(c.Server, ':')
	if i < 0 {
		return errors.New("the address of the proxy has a port, as in proxy.example.com:3128")
	}
	h := strings.TrimSuffix(strings.TrimPrefix(c.Server[:i], "["), "]")
	if _, err := netip.ParseAddr(h); err != nil && !host.MatchString(h) {
		return fmt.Errorf("%q isn't the address of a proxy. It has no http:// in front, and a port, as in proxy.example.com:3128", c.Server)
	}
	if n, err := strconv.Atoi(c.Server[i+1:]); err != nil || n < 1 || n > 65535 {
		return errors.New("the port of the proxy is a number from 1 to 65535")
	}
	for _, s := range []string{c.User, c.Password} {
		if len(s) > 200 || strings.ContainsFunc(s, func(r rune) bool { return r < ' ' || r == 127 }) {
			return errors.New("the name and password for the proxy can't have control characters")
		}
	}
	if c.Password != "" && c.User == "" {
		return errors.New("a password needs a name with it")
	}
	for _, d := range c.Direct {
		if _, err := netip.ParsePrefix(d); err == nil {
			continue
		}
		if _, err := netip.ParseAddr(d); err != nil && !name.MatchString(d) {
			return fmt.Errorf("%q is neither a name such as example.com nor a network such as 10.8.0.0/24", d)
		}
	}
	return nil
}

func (c Config) url() *url.URL {
	u := &url.URL{Scheme: "http", Host: c.Server}
	if c.TLS {
		u.Scheme = "https"
	}
	if c.User != "" {
		u.User = url.UserPassword(c.User, c.Password)
	}
	return u
}

// straight says whether a host is asked without the proxy.
func (c Config) straight(h string) bool {
	h = strings.ToLower(strings.TrimSuffix(h, "."))
	ip, err := netip.ParseAddr(h)
	ip = ip.Unmap()
	if err != nil && !strings.Contains(h, ".") {
		return true // a computer at home
	}
	for _, d := range append(slices.Clone(home), c.Direct...) {
		d = strings.ToLower(d)
		if p, e := netip.ParsePrefix(d); e == nil {
			if err == nil && p.Contains(ip) {
				return true
			}
		} else if n := strings.TrimPrefix(d, "."); h == n || strings.HasSuffix(h, "."+n) {
			return true
		}
	}
	return false
}

// Proxy is for http.Transport.
func (m *Manager) Proxy(q *http.Request) (*url.URL, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.c.Server == "" || m.c.straight(q.URL.Hostname()) {
		return nil, nil
	}
	return m.c.url(), nil
}

// At says whether addr, such as "10.0.0.1:3128", is the proxy itself.
func (m *Manager) At(addr string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.c.Server != "" && addr == m.c.Server
}

// env is for programs that aren't ours, in a form that systemd reads. Quotes in the password
// are written as in addresses, so they can't end the text.
func (c Config) env() string {
	if c.Server == "" {
		return ""
	}
	u, no := c.url().String(), strings.Join(append(slices.Clone(home), c.Direct...), ",")
	s := ""
	for _, n := range []string{"HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy"} {
		s += n + "='" + strings.ReplaceAll(u, "'", "%27") + "'\n"
	}
	return s + "NO_PROXY='" + no + "'\nno_proxy='" + no + "'\n"
}

func put(f string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
		return err
	}
	return errors.Join(os.WriteFile(f+".new", b, 0o600), os.Rename(f+".new", f))
}

// Load reads the settings, and tells other programs.
func (m *Manager) Load() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	var c Config
	if _, err := toml.DecodeFile(m.File, &c); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("the settings of the proxy can't be read: %w", err)
	}
	if err := c.valid(); err != nil {
		return err
	}
	m.c = c
	return put(m.Env, []byte(c.env()))
}

// See shows the settings without the password.
func (m *Manager) See() Config {
	m.mu.RLock()
	defer m.mu.RUnlock()
	c := m.c
	c.Known, c.Password, c.Direct = c.Password != "", "", append([]string{}, c.Direct...)
	return c
}

// recall fills in the known password, and checks everything.
func (m *Manager) recall(c Config) (Config, error) {
	c.Server, c.Known = strings.TrimSpace(c.Server), false
	if c.Password == "" && c.User != "" && c.User == m.c.User && c.Server == m.c.Server {
		c.Password = m.c.Password
	}
	return c, c.valid()
}

// Tested says whether the internet is reached.
type Tested struct {
	Works  bool   `json:"works"`
	Millis int    `json:"milliseconds,omitempty"`
	Why    string `json:"why,omitempty"`
}

// Page is asked for a test. It exists for examples only, and belongs to no company.
var Page = "https://example.com/"

// Test asks for a page with these settings, without using them for anything else. Without a
// proxy it's asked directly.
func (m *Manager) Test(ctx context.Context, c Config) (Tested, error) {
	m.mu.RLock()
	c, err := m.recall(c)
	m.mu.RUnlock()
	if err != nil {
		return Tested{}, err
	}
	way := &http.Transport{DisableKeepAlives: true}
	if c.Server != "" {
		way.Proxy = http.ProxyURL(c.url())
	}
	ctx, done := context.WithTimeout(ctx, 15*time.Second)
	defer done()
	q, err := http.NewRequestWithContext(ctx, "GET", Page, nil)
	if err != nil {
		return Tested{}, err
	}
	began := time.Now()
	r, err := way.RoundTrip(q)
	if err != nil {
		return Tested{Why: why(err, c)}, nil
	}
	r.Body.Close()
	x := Tested{Works: r.StatusCode < 400, Millis: max(1, int(time.Since(began).Milliseconds()))}
	if !x.Works {
		x.Why = fmt.Sprintf("the page of the test is refused with the code %d", r.StatusCode)
		if r.StatusCode == http.StatusProxyAuthRequired {
			x.Why = "the proxy wants a name and password, or these are wrong"
		}
	}
	return x, nil
}

// why says in plain words what went wrong.
func why(err error, c Config) string {
	var no *net.DNSError
	var bad *tls.CertificateVerificationError
	var at *net.OpError
	s := err.Error()
	switch {
	case strings.Contains(s, "Proxy Authentication Required"):
		return "the proxy wants a name and password, or these are wrong"
	case strings.Contains(s, "Forbidden"):
		return "the proxy doesn't let this server through"
	case errors.As(err, &no) && c.Server != "":
		return "the proxy's name " + no.Name + " isn't known. Is it written correctly, and do the name servers work?"
	case errors.As(err, &no):
		return "names in the internet can't be looked up. Check the name servers"
	case errors.As(err, &bad) || strings.Contains(s, "first record does not look like a TLS handshake"):
		return "the encrypted connection doesn't work: " + s
	case errors.Is(err, context.DeadlineExceeded):
		return "nobody answered within 15 seconds"
	case errors.As(err, &at) && (at.Op == "dial" || at.Op == "proxyconnect") && c.Server != "":
		return "the proxy doesn't answer at " + c.Server + ". Check its address and port"
	case errors.As(err, &at) && at.Op == "dial":
		return "the internet isn't reached. Does the router answer, and does this network need a proxy?"
	}
	return s
}

// Set changes them. Programs that run already learn it when they start again.
func (m *Manager) Set(c Config) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, err := m.recall(c)
	if err != nil {
		return err
	}
	var b bytes.Buffer
	if err := toml.NewEncoder(&b).Encode(c); err != nil {
		return err
	}
	old, had := os.ReadFile(m.File)
	err = put(m.File, b.Bytes())
	if err == nil {
		err = m.Persist()
	}
	if err != nil {
		if had == nil {
			os.WriteFile(m.File, old, 0o600)
		} else {
			os.Remove(m.File)
		}
		return err
	}
	m.c = c
	return put(m.Env, []byte(c.env()))
}
