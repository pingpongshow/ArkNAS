// Package public gives names that are reached from the internet certificates that every
// browser trusts, from Let's Encrypt, and renews them by itself. Nothing is reachable from the
// internet unless the owner opens ports in the router and switches it on here.
package public

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"net/mail"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/BurntSushi/toml"
	"golang.org/x/crypto/acme"
)

// Let's Encrypt, and its place for trying, which gives certificates that browsers don't trust
// but has far higher limits.
const (
	Production = "https://acme-v02.api.letsencrypt.org/directory"
	Staging    = "https://acme-staging-v02.api.letsencrypt.org/directory"
)

// Checks are the ways to show the authority that a name is ours.
var Checks = []string{"http", "cloudflare", "duckdns", "desec"}

// Settings are what the owner chooses. It's off on a new server.
type Settings struct {
	Schema  int    `toml:"schema" json:"-"`
	On      bool   `toml:"on" json:"on"`
	Email   string `toml:"email,omitempty" json:"email"` // the authority writes before a certificate ends, if renewing fails
	Agreed  bool   `toml:"agreed" json:"agreed"`         // to the authority's terms
	Staging bool   `toml:"staging,omitempty" json:"staging,omitempty"`
	// Admin lets the server's own pages be reached from the internet. It's off, and should stay so.
	Admin bool   `toml:"admin_from_internet,omitempty" json:"admin_from_internet,omitempty"`
	Names []Name `toml:"name,omitempty" json:"names"`
}

// Name is one of the names under Local names that is reached from the internet.
type Name struct {
	Host  string `toml:"host" json:"host"`
	Check string `toml:"check" json:"check"`                   // one of Checks
	Only  string `toml:"only,omitempty" json:"only,omitempty"` // "" for everybody, "home" for home and VPN, "signin" for those with an ArkNAS account
}

// Seen is a name and its certificate.
type Seen struct {
	Name
	Until   time.Time `json:"until,omitzero"`   // the certificate ends then
	Renewed time.Time `json:"renewed,omitzero"` // when it was got
	Tried   time.Time `json:"tried,omitzero"`
	Why     string    `json:"why,omitempty"` // why the last try failed
	Busy    bool      `json:"busy,omitempty"`
}

// View is for the page.
type View struct {
	Settings
	Seen  []Seen   `json:"seen"`
	Local []string `json:"local"` // the names under Local names that could be public
	Terms string   `json:"terms,omitempty"`
	// The server's ports for http:// and https://, to which the router passes 80 and 443.
	HTTP  int  `json:"http"`
	HTTPS int  `json:"https"`
	Safe  bool `json:"safe"` // https:// is on
}

// Manager keeps the settings and the certificates.
type Manager struct {
	File    string // public.toml in the folder of settings
	Dir     string // where the account and the certificates are kept, only for root
	Persist func() error
	Log     func(string)
	Now     func() time.Time
	// DNS sets and removes the record that proves a name, by the provider. Credentials come
	// from Dynamic DNS.
	DNS func(ctx context.Context, provider, host, value string, set bool) error
	// Local are the names under Local names, which can be made public.
	Local func() []string
	// Directory replaces the authority's address in tests.
	Directory string

	mu     sync.Mutex
	s      Settings
	state  map[string]*state
	tokens map[string]string // for HTTP-01: what is answered at /.well-known/acme-challenge/
	busy   sync.Mutex
	next   time.Time
}

type state struct {
	cert            *tls.Certificate
	pemCert, pemKey string
	until, renewed  time.Time
	tried           time.Time
	why             string
	busy            bool
}

func (m *Manager) now() time.Time {
	if m.Now == nil {
		return time.Now()
	}
	return m.Now()
}

func (m *Manager) log(s string) {
	if m.Log != nil {
		m.Log(s)
	}
}

// Load reads the settings and the certificates that were got before.
func (m *Manager) Load() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.state, m.tokens, m.s = map[string]*state{}, map[string]string{}, Settings{Schema: 1}
	b, err := os.ReadFile(m.File)
	if os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	var s Settings
	if _, err := toml.Decode(string(b), &s); err != nil || s.Schema != 1 {
		return fmt.Errorf("%s can't be read", m.File)
	}
	m.s = s
	for _, n := range s.Names {
		st := &state{}
		m.state[n.Host] = st
		if b, err := os.ReadFile(m.certFile(n.Host)); err == nil {
			st.load(b)
		}
	}
	return nil
}

func (m *Manager) certFile(host string) string { return filepath.Join(m.Dir, host+".pem") }

// load takes a certificate with its key, as kept in one file.
func (st *state) load(b []byte) {
	var certs, key []byte
	for rest := b; ; {
		var p *pem.Block
		if p, rest = pem.Decode(rest); p == nil {
			break
		}
		if strings.Contains(p.Type, "PRIVATE KEY") {
			key = pem.EncodeToMemory(p)
		} else {
			certs = append(certs, pem.EncodeToMemory(p)...)
		}
	}
	c, err := tls.X509KeyPair(certs, key)
	if err != nil {
		return
	}
	st.cert, st.pemCert, st.pemKey = &c, string(certs), string(key)
	if x, err := x509.ParseCertificate(c.Certificate[0]); err == nil {
		st.until, st.renewed = x.NotAfter, x.NotBefore
	}
}

var hostName = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]{0,62}$`)

// Valid checks the settings. local are the names under Local names.
func (s Settings) Valid(local []string) error {
	if len(s.Names) > 30 {
		return errors.New("at most 30 public names")
	}
	if s.Email != "" {
		if a, err := mail.ParseAddress(s.Email); err != nil || a.Address != s.Email {
			return fmt.Errorf("%q isn't an email address", s.Email)
		}
	}
	if s.On && len(s.Names) > 0 && !s.Agreed {
		return errors.New("agree to the terms of Let's Encrypt first")
	}
	seen := map[string]bool{}
	for _, n := range s.Names {
		switch {
		case !hostName.MatchString(n.Host) || strings.HasSuffix(n.Host, ".local") || strings.HasSuffix(n.Host, ".arpa") || strings.HasSuffix(n.Host, ".lan") || strings.HasSuffix(n.Host, ".home"):
			return fmt.Errorf("%s isn't a name on the internet, such as media.example.com", n.Host)
		case !slices.Contains(local, n.Host):
			return fmt.Errorf("%s isn't under Local names. Add it there first, with the program it leads to", n.Host)
		case seen[n.Host]:
			return fmt.Errorf("%s is there twice", n.Host)
		case !slices.Contains(Checks, n.Check):
			return fmt.Errorf("%s: %q isn't a way to prove the name", n.Host, n.Check)
		case n.Only != "" && n.Only != "home" && n.Only != "signin":
			return fmt.Errorf("%s: %q isn't known", n.Host, n.Only)
		case n.Check == "duckdns" && !strings.HasSuffix(n.Host, ".duckdns.org"):
			return fmt.Errorf("%s isn't a name at DuckDNS", n.Host)
		}
		seen[n.Host] = true
	}
	return nil
}

// Settings are as they are now.
func (m *Manager) Settings() Settings {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.s
	s.Names = slices.Clone(s.Names)
	return s
}

// Set changes the settings.
func (m *Manager) Set(s Settings) error {
	s.Email = strings.TrimSpace(s.Email)
	for i := range s.Names {
		s.Names[i].Host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(s.Names[i].Host), "."))
	}
	var local []string
	if m.Local != nil {
		local = m.Local()
	}
	if err := s.Valid(local); err != nil {
		return err
	}
	s.Schema = 1
	var b bytes.Buffer
	if err := toml.NewEncoder(&b).Encode(s); err != nil {
		return err
	}
	if err := os.WriteFile(m.File+".new", b.Bytes(), 0o600); err != nil {
		return err
	}
	if err := os.Rename(m.File+".new", m.File); err != nil {
		return err
	}
	m.mu.Lock()
	old := m.s
	for _, n := range s.Names {
		if i := slices.IndexFunc(old.Names, func(o Name) bool { return o.Host == n.Host }); i < 0 || old.Names[i].Check != n.Check || old.Staging != s.Staging {
			if st := m.state[n.Host]; st != nil {
				st.tried, st.why = time.Time{}, "" // it's tried at once
			}
		}
		if m.state[n.Host] == nil {
			m.state[n.Host] = &state{}
		}
	}
	m.s, m.next = s, time.Time{}
	m.mu.Unlock()
	var err error
	if m.Persist != nil {
		err = m.Persist()
	}
	return err
}

// View is everything for the page.
func (m *Manager) View() View {
	m.mu.Lock()
	defer m.mu.Unlock()
	v := View{Settings: m.s, Seen: []Seen{}, Local: []string{}}
	v.Names = append([]Name{}, v.Names...) // [] rather than null on the page when there are none
	for _, n := range m.s.Names {
		x := Seen{Name: n}
		if st := m.state[n.Host]; st != nil {
			x.Until, x.Renewed, x.Tried, x.Why, x.Busy = st.until, st.renewed, st.tried, st.why, st.busy
		}
		v.Seen = append(v.Seen, x)
	}
	if m.Local != nil {
		for _, h := range m.Local() {
			if hostName.MatchString(h) && !strings.HasSuffix(h, ".local") {
				v.Local = append(v.Local, h)
			}
		}
	}
	v.Terms = "https://letsencrypt.org/repository/"
	return v
}

// Of is how a name is reached, for the web part: "" if it isn't public.
func (m *Manager) Of(host string) (public bool, only string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.s.On {
		return false, ""
	}
	for _, n := range m.s.Names {
		if n.Host == host {
			return true, n.Only
		}
	}
	return false, ""
}

// Guard says whether names are public, and whether the server's own pages may be reached
// from the internet then.
func (m *Manager) Guard() (on, admin bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.s.On && len(m.s.Names) > 0, m.s.Admin
}

// Cert gives the certificate of a public name, if there is one that is still good.
func (m *Manager) Cert(host string) (cert, key string, ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.state[host]
	if !m.s.On || st == nil || st.cert == nil || !m.now().Before(st.until) {
		return "", "", false
	}
	return st.pemCert, st.pemKey, true
}

// Answer is what the authority is shown at /.well-known/acme-challenge/token.
func (m *Manager) Answer(token string) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.tokens[token]
	return a, ok
}

// renewBefore is how long before a certificate ends that a new one is got. Let's Encrypt's
// last 90 days, so it's renewed after about 60.
const renewBefore = 30 * 24 * time.Hour

// due says whether a name needs a certificate now. After a failure it waits, longer each time
// up to a day, because the authority allows only a few failures an hour.
func due(st *state, now time.Time) bool {
	switch {
	case st.busy:
		return false
	case st.why != "" && now.Sub(st.tried) < wait(st):
		return false
	case st.cert == nil:
		return true
	}
	return st.until.Sub(now) < renewBefore
}

func wait(st *state) time.Duration {
	if st.cert != nil && st.until.Sub(st.tried) > 7*24*time.Hour {
		return 24 * time.Hour
	}
	return 6 * time.Hour
}

// Tick gets the certificates that are due, one at a time. It returns at once.
func (m *Manager) Tick() {
	m.mu.Lock()
	now := m.now()
	if !m.s.On || !m.s.Agreed || now.Before(m.next) {
		m.mu.Unlock()
		return
	}
	m.next = now.Add(time.Minute)
	var n *Name
	for _, x := range m.s.Names {
		st := m.state[x.Host]
		if st == nil {
			st = &state{}
			m.state[x.Host] = st
		}
		if due(st, now) {
			x := x
			n = &x
			break
		}
	}
	m.mu.Unlock()
	if n == nil || !m.busy.TryLock() {
		return
	}
	go func() {
		defer m.busy.Unlock()
		ctx, stop := context.WithTimeout(context.Background(), 10*time.Minute)
		defer stop()
		m.Get(ctx, n.Host)
	}()
}

// Get gets a certificate for a name now, and keeps it.
func (m *Manager) Get(ctx context.Context, host string) error {
	m.mu.Lock()
	s := m.s
	i := slices.IndexFunc(s.Names, func(n Name) bool { return n.Host == host })
	st := m.state[host]
	if i < 0 || st == nil {
		m.mu.Unlock()
		return fmt.Errorf("%s isn't a public name", host)
	}
	if st.busy {
		m.mu.Unlock()
		return fmt.Errorf("a certificate for %s is being got", host)
	}
	st.busy, st.tried = true, m.now()
	m.mu.Unlock()
	certs, key, err := m.order(ctx, s, s.Names[i])
	m.mu.Lock()
	defer m.mu.Unlock()
	st.busy = false
	if err != nil {
		st.why = err.Error()
		m.log("no certificate for " + host + ": " + st.why)
		return err
	}
	b := append(certs, key...)
	if err := os.MkdirAll(m.Dir, 0o700); err != nil {
		st.why = err.Error()
		return err
	}
	if err := os.WriteFile(m.certFile(host)+".new", b, 0o600); err == nil {
		err = os.Rename(m.certFile(host)+".new", m.certFile(host))
	}
	st.load(b)
	st.why = ""
	m.log("a certificate for " + host + " was got, until " + st.until.Format(time.DateOnly))
	if m.Persist != nil {
		go m.Persist()
	}
	return nil
}

// account is the key with which the server is known to the authority. It's made once.
func (m *Manager) account() (crypto.Signer, error) {
	f := filepath.Join(m.Dir, "account.key")
	if b, err := os.ReadFile(f); err == nil {
		p, _ := pem.Decode(b)
		if p == nil {
			return nil, errors.New("the account key can't be read")
		}
		return x509.ParseECPrivateKey(p.Bytes)
	}
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	der, err := x509.MarshalECPrivateKey(k)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(m.Dir, 0o700); err != nil {
		return nil, err
	}
	return k, os.WriteFile(f, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}), 0o600)
}

// order asks the authority for a certificate, and proves the name the chosen way.
func (m *Manager) order(ctx context.Context, s Settings, n Name) (certs, key []byte, err error) {
	ak, err := m.account()
	if err != nil {
		return nil, nil, err
	}
	dir := Production
	if s.Staging {
		dir = Staging
	}
	if m.Directory != "" {
		dir = m.Directory
	}
	c := &acme.Client{Key: ak, DirectoryURL: dir, UserAgent: "ArkNAS"}
	a := &acme.Account{}
	if s.Email != "" {
		a.Contact = []string{"mailto:" + s.Email}
	}
	if _, err := c.Register(ctx, a, func(string) bool { return s.Agreed }); err != nil && !errors.Is(err, acme.ErrAccountAlreadyExists) {
		return nil, nil, fmt.Errorf("Let's Encrypt doesn't accept the account: %w", err)
	}
	o, err := c.AuthorizeOrder(ctx, acme.DomainIDs(n.Host))
	if err != nil {
		return nil, nil, plain(err)
	}
	for _, u := range o.AuthzURLs {
		z, err := c.GetAuthorization(ctx, u)
		if err != nil {
			return nil, nil, plain(err)
		}
		if z.Status == acme.StatusValid {
			continue
		}
		if err := m.prove(ctx, c, z, n); err != nil {
			return nil, nil, err
		}
	}
	if o, err = c.WaitOrder(ctx, o.URI); err != nil {
		return nil, nil, plain(err)
	}
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	csr, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: n.Host}, DNSNames: []string{n.Host}}, k)
	if err != nil {
		return nil, nil, err
	}
	ders, _, err := c.CreateOrderCert(ctx, o.FinalizeURL, csr, true)
	if err != nil {
		return nil, nil, plain(err)
	}
	for _, d := range ders {
		certs = append(certs, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: d})...)
	}
	kd, err := x509.MarshalECPrivateKey(k)
	if err != nil {
		return nil, nil, err
	}
	return certs, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kd}), nil
}

// prove answers one challenge: a file on port 80, or a record in the name's DNS.
func (m *Manager) prove(ctx context.Context, c *acme.Client, z *acme.Authorization, n Name) error {
	kind := "http-01"
	if n.Check != "http" {
		kind = "dns-01"
	}
	var ch *acme.Challenge
	for _, x := range z.Challenges {
		if x.Type == kind {
			ch = x
		}
	}
	if ch == nil {
		return fmt.Errorf("Let's Encrypt doesn't offer the check %s for %s", kind, n.Host)
	}
	if kind == "http-01" {
		a, err := c.HTTP01ChallengeResponse(ch.Token)
		if err != nil {
			return err
		}
		m.mu.Lock()
		m.tokens[ch.Token] = a
		m.mu.Unlock()
		defer func() { m.mu.Lock(); delete(m.tokens, ch.Token); m.mu.Unlock() }()
	} else {
		v, err := c.DNS01ChallengeRecord(ch.Token)
		if err != nil {
			return err
		}
		if m.DNS == nil {
			return errors.New("no DNS provider can be used")
		}
		if err := m.DNS(ctx, n.Check, n.Host, v, true); err != nil {
			return err
		}
		defer m.DNS(context.WithoutCancel(ctx), n.Check, n.Host, v, false)
		if err := waitTXT(ctx, "_acme-challenge."+n.Host, v); err != nil {
			return err
		}
	}
	if _, err := c.Accept(ctx, ch); err != nil {
		return plain(err)
	}
	if _, err := c.WaitAuthorization(ctx, z.URI); err != nil {
		if kind == "http-01" {
			return fmt.Errorf("Let's Encrypt couldn't reach %s on port 80. Look whether the router passes port 80 on to this server, and whether the name leads to your public address: %w", n.Host, plain(err))
		}
		return plain(err)
	}
	return nil
}

// plain makes the authority's errors shorter.
func plain(err error) error {
	var e *acme.Error
	if errors.As(err, &e) && e.Detail != "" {
		return fmt.Errorf("Let's Encrypt: %s", e.Detail)
	}
	var o *acme.OrderError
	if errors.As(err, &o) {
		return fmt.Errorf("Let's Encrypt refused the order (%s)", o.Status)
	}
	var a *acme.AuthorizationError
	if errors.As(err, &a) && len(a.Errors) > 0 {
		return plain(a.Errors[0])
	}
	return err
}

// Forget removes a name's certificate, as when it's no longer public.
func (m *Manager) Forget(host string) {
	os.Remove(m.certFile(host))
	m.mu.Lock()
	delete(m.state, host)
	m.mu.Unlock()
}

// Problems are names whose certificate ends soon, for notices.
func (m *Manager) Problems() (out []Seen) {
	now, v := m.now(), m.View()
	for _, x := range v.Seen {
		if v.On && x.Why != "" && (x.Until.IsZero() || x.Until.Sub(now) < 14*24*time.Hour) {
			out = append(out, x)
		}
	}
	return out
}
