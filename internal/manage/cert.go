package manage

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"arrayinspect/internal/access"
	"arrayinspect/internal/notify"
	"arrayinspect/internal/rest"
)

// Certificate proves to browsers that they reached this server. Without one from the owner,
// the server makes its own, which browsers warn about once.
type Certificate struct {
	Dir     string // "/etc/arknas/tls"
	Persist func() error
}

// Pair is a certificate and its key, for the web part.
type Pair struct {
	Cert string `json:"cert"`
	Key  string `json:"key"`
}

func stillGood(p Pair, names []string, now time.Time) bool {
	c, err := tls.X509KeyPair([]byte(p.Cert), []byte(p.Key))
	if err != nil {
		return false
	}
	x, err := x509.ParseCertificate(c.Certificate[0])
	for _, n := range names {
		if err == nil {
			err = x.VerifyHostname(n)
		}
	}
	return err == nil && now.After(x.NotBefore) && x.NotAfter.Sub(now) > 30*24*time.Hour
}

// Get returns the certificate for a server of that name, and makes a new one if needed.
func (c *Certificate) Get(name string, now time.Time) (Pair, error) {
	name = strings.ToLower(name)
	if p, x := c.own(); x != nil && now.Before(x.NotAfter) {
		return p, nil
	}
	return c.made("server", []string{name, name + ".local"}, addresses(), now)
}

// Ending says when the owner's own certificate ends, if there is one.
func (c *Certificate) Ending() (time.Time, bool) {
	if _, x := c.own(); x != nil {
		return x.NotAfter, true
	}
	return time.Time{}, false
}

func (s *Server) certFacts(now time.Time, add func(key string, l notify.Level, title, text, do, page string)) {
	end, own := (&Certificate{Dir: filepath.Join(s.Config, "tls")}).Ending()
	left := end.Sub(now)
	switch {
	case !own || left > 21*24*time.Hour:
	case left <= 0:
		add("server:certificate ended", notify.Warning, "The certificate of the pages has ended", "It ended on "+end.Format(time.DateOnly)+", so the server uses one that it made itself, and browsers warn about it.", "Bring a new one", "/settings/access")
	default:
		add("server:certificate "+end.Format(time.DateOnly), notify.Note, "The certificate of the pages ends soon", "It ends on "+end.Format(time.DateOnly)+".", "Bring a new one before", "/settings/access")
	}
}

// For returns a certificate for one of the names that lead to programs. They have one of
// their own, so that the server's stays the same when a name is added.
func (c *Certificate) For(name string, all []string, now time.Time) (Pair, error) {
	if p, x := c.own(); x != nil && now.Before(x.NotAfter) && x.VerifyHostname(name) == nil {
		return p, nil
	}
	return c.made("names", all, nil, now)
}

func (c *Certificate) made(file string, names []string, at []net.IP, now time.Time) (Pair, error) {
	cf, kf := filepath.Join(c.Dir, file+".crt"), filepath.Join(c.Dir, file+".key")
	a, e1 := os.ReadFile(cf)
	b, e2 := os.ReadFile(kf)
	p := Pair{string(a), string(b)}
	if e1 == nil && e2 == nil && stillGood(p, names, now) {
		return p, nil
	}
	p, err := newPair(names, at, now)
	if err != nil {
		return p, err
	}
	if err := os.MkdirAll(c.Dir, 0o700); err != nil {
		return p, err
	}
	for f, s := range map[string]string{cf: p.Cert, kf: p.Key} {
		if err := put(f, s, 0o600); err != nil {
			return p, err
		}
	}
	return p, c.Persist() // the pair is good, even if it has to be made again after a restart
}

func newPair(names []string, at []net.IP, now time.Time) (Pair, error) {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return Pair{}, err
	}
	n, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return Pair{}, err
	}
	t := &x509.Certificate{
		SerialNumber: n, Subject: pkix.Name{CommonName: names[0], Organization: []string{"ArkNAS, made by this server"}},
		// A server without a battery may begin with a clock that is slow. No browser accepts more than 825 days.
		NotBefore: now.Add(-48 * time.Hour), NotAfter: now.Add(820 * 24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		// Someone may tell their computer to trust it. It can't vouch for any other name then.
		BasicConstraintsValid: true, IsCA: true, MaxPathLenZero: true, PermittedDNSDomainsCritical: true,
		PermittedDNSDomains: names, DNSNames: names,
	}
	for _, i := range at {
		t.IPAddresses = append(t.IPAddresses, i)
		bits := 8 * len(i)
		t.PermittedIPRanges = append(t.PermittedIPRanges, &net.IPNet{IP: i, Mask: net.CIDRMask(bits, bits)})
	}
	der, err := x509.CreateCertificate(rand.Reader, t, t, k.Public(), k)
	if err != nil {
		return Pair{}, err
	}
	kd, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		return Pair{}, err
	}
	var a, b bytes.Buffer
	pem.Encode(&a, &pem.Block{Type: "CERTIFICATE", Bytes: der})
	pem.Encode(&b, &pem.Block{Type: "PRIVATE KEY", Bytes: kd})
	return Pair{a.String(), b.String()}, nil
}

func addresses() (out []net.IP) {
	as, _ := net.InterfaceAddrs()
	for _, a := range as {
		if p, ok := a.(*net.IPNet); ok && !p.IP.IsLoopback() && !p.IP.IsLinkLocalUnicast() {
			if v4 := p.IP.To4(); v4 != nil {
				out = append(out, v4)
			} else {
				out = append(out, p.IP)
			}
		}
	}
	return out
}

// Fingerprint is what a browser shows for a certificate, so that people can compare.
func (p Pair) Fingerprint() string {
	b, _ := pem.Decode([]byte(p.Cert))
	if b == nil {
		return ""
	}
	h := sha256.Sum256(b.Bytes)
	var out []string
	for _, x := range h {
		out = append(out, strings.ToUpper(hex.EncodeToString([]byte{x})))
	}
	return fmt.Sprint(strings.Join(out, ":"))
}

// own is the owner's certificate, if there is one that can be used. Both parts are in one
// file, so that they always fit to each other.
func (c *Certificate) own() (Pair, *x509.Certificate) {
	b, err := os.ReadFile(filepath.Join(c.Dir, "own.pem"))
	if err != nil {
		return Pair{}, nil
	}
	p := Pair{string(b), string(b)}
	x, err := read(p)
	if err != nil {
		return Pair{}, nil
	}
	return p, x
}

func read(p Pair) (*x509.Certificate, error) {
	c, err := tls.X509KeyPair([]byte(p.Cert), []byte(p.Key))
	if err != nil {
		return nil, err
	}
	return x509.ParseCertificate(c.Certificate[0])
}

// SetOwn uses the owner's certificate, or with an empty pair none any more.
func (c *Certificate) SetOwn(p Pair, now time.Time) error {
	f := filepath.Join(c.Dir, "own.pem")
	if p.Cert == "" && p.Key == "" {
		if err := os.Remove(f); err != nil && !os.IsNotExist(err) {
			return err
		}
		return c.Persist()
	}
	x, err := read(p)
	switch {
	case err != nil:
		return rest.Invalid("the certificate and its key can't be used: %s", strings.TrimPrefix(err.Error(), "tls: "))
	case now.After(x.NotAfter):
		return rest.Invalid("this certificate ended on %s", x.NotAfter.Format(time.DateOnly))
	case len(x.DNSNames)+len(x.IPAddresses) == 0:
		return rest.Invalid("this certificate has no names. Browsers would refuse it")
	}
	if err := os.MkdirAll(c.Dir, 0o700); err != nil {
		return err
	}
	if err := put(f, strings.TrimSpace(p.Cert)+"\n"+strings.TrimSpace(p.Key)+"\n", 0o600); err != nil {
		return err
	}
	return c.Persist()
}

// CertSeen describes a certificate.
type CertSeen struct {
	Own         bool      `json:"own"` // the owner's, and not one that the server made
	Names       []string  `json:"names"`
	By          string    `json:"by"`
	Ends        time.Time `json:"ends"`
	Fingerprint string    `json:"fingerprint"`
}

func (s *Server) seeCert(http.ResponseWriter, *http.Request, access.Who) (any, error) {
	p, err := s.Cert()
	if p.Cert == "" {
		return nil, err
	}
	x, err := read(p)
	if err != nil {
		return nil, err
	}
	out := CertSeen{Names: append([]string{}, x.DNSNames...), By: x.Issuer.CommonName, Ends: x.NotAfter, Fingerprint: p.Fingerprint(), Own: p.Cert == p.Key}
	for _, a := range x.IPAddresses {
		out.Names = append(out.Names, a.String())
	}
	return out, nil
}

func (s *Server) setCert(w http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
	var p Pair
	if err := rest.Read(q, &p); err != nil {
		return nil, err
	}
	if err := s.Own(p); err != nil {
		return nil, err
	}
	return s.seeCert(w, q, who)
}
