package public

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestValid(t *testing.T) {
	local := []string{"media.example.com", "media.local", "home.duckdns.org"}
	for _, c := range []struct {
		s  Settings
		ok bool
	}{
		{Settings{On: true, Agreed: true, Names: []Name{{Host: "media.example.com", Check: "http"}}}, true},
		{Settings{On: true, Names: []Name{{Host: "media.example.com", Check: "http"}}}, false}, // not agreed
		{Settings{Agreed: true, Names: []Name{{Host: "media.local", Check: "http"}}}, false},
		{Settings{Agreed: true, Names: []Name{{Host: "other.example.com", Check: "http"}}}, false}, // not a local name
		{Settings{Agreed: true, Names: []Name{{Host: "media.example.com", Check: "duckdns"}}}, false},
		{Settings{Agreed: true, Names: []Name{{Host: "home.duckdns.org", Check: "duckdns", Only: "signin"}}}, true},
		{Settings{Agreed: true, Names: []Name{{Host: "media.example.com", Check: "http", Only: "all"}}}, false},
		{Settings{Agreed: true, Email: "not an address"}, false},
	} {
		if err := c.s.Valid(local); (err == nil) != c.ok {
			t.Errorf("%+v: %v", c.s, err)
		}
	}
}

// pair makes a certificate that ends then, with its key, as kept.
func pair(t *testing.T, host string, until time.Time) []byte {
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: host}, DNSNames: []string{host}, NotBefore: until.Add(-90 * 24 * time.Hour), NotAfter: until}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	kd, _ := x509.MarshalECPrivateKey(k)
	return append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kd})...)
}

func TestKept(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	m := &Manager{File: filepath.Join(dir, "public.toml"), Dir: filepath.Join(dir, "public"), Now: func() time.Time { return now }, Local: func() []string { return []string{"media.example.com", "old.example.com"} }}
	if err := m.Load(); err != nil {
		t.Fatal(err)
	}
	if err := m.Set(Settings{On: true, Agreed: true, Names: []Name{{Host: "media.example.com", Check: "http"}, {Host: "old.example.com", Check: "http", Only: "home"}}}); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(m.Dir, 0o700)
	os.WriteFile(m.certFile("media.example.com"), pair(t, "media.example.com", now.Add(60*24*time.Hour)), 0o600)
	os.WriteFile(m.certFile("old.example.com"), pair(t, "old.example.com", now.Add(10*24*time.Hour)), 0o600)
	if fi, _ := os.Stat(m.File); fi.Mode().Perm() != 0o600 {
		t.Error(fi.Mode())
	}
	m2 := &Manager{File: m.File, Dir: m.Dir, Now: m.Now}
	if err := m2.Load(); err != nil {
		t.Fatal(err)
	}
	if c, k, ok := m2.Cert("media.example.com"); !ok || !strings.Contains(c, "CERTIFICATE") || !strings.Contains(k, "PRIVATE KEY") {
		t.Error("kept certificate")
	}
	if _, _, ok := m2.Cert("other.example.com"); ok {
		t.Error("no certificate for a name that isn't public")
	}
	if on, only := m2.Of("old.example.com"); !on || only != "home" {
		t.Error(on, only)
	}
	if !due(m2.state["old.example.com"], now) || due(m2.state["media.example.com"], now) {
		t.Error("renewed 30 days before the end")
	}
	st := m2.state["old.example.com"]
	st.why, st.tried = "failed", now.Add(-time.Hour)
	if due(st, now) || !due(st, now.Add(25*time.Hour)) {
		t.Error("it waits after a failure")
	}
	if on, admin := m2.Guard(); !on || admin {
		t.Error(on, admin)
	}
}

func TestRecords(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		b, _ := io.ReadAll(q.Body)
		got = append(got, q.Method+" "+q.URL.Path+"?"+q.URL.RawQuery+" "+string(b))
		switch {
		case strings.HasPrefix(q.URL.Path, "/cf/zones") && q.URL.Query().Get("name") == "example.com":
			io.WriteString(w, `{"success":true,"result":[{"id":"Z1"}]}`)
		case strings.HasPrefix(q.URL.Path, "/cf/zones") && q.URL.Query().Get("type") == "TXT":
			io.WriteString(w, `{"success":true,"result":[{"id":"R1","content":"\"v1\""},{"id":"R2","content":"other"}]}`)
		case strings.HasPrefix(q.URL.Path, "/cf/"):
			io.WriteString(w, `{"success":true,"result":[]}`)
		case q.URL.Path == "/duck":
			io.WriteString(w, "OK\n")
		case q.URL.Path == "/desec/domains/example.org/":
			w.WriteHeader(200)
		case strings.HasPrefix(q.URL.Path, "/desec/domains/") && q.Method == "GET":
			w.WriteHeader(404)
		default:
			w.WriteHeader(200)
		}
	}))
	defer srv.Close()
	r := &Records{Token: func(p string) (string, bool) { return "T-" + p, p != "none" }, Bases: map[string]string{"cloudflare": srv.URL + "/cf", "duckdns": srv.URL + "/duck", "desec": srv.URL + "/desec"}}
	ctx := context.Background()
	if err := r.Set(ctx, "cloudflare", "media.example.com", "v1", true); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got[len(got)-1], `POST /cf/zones/Z1/dns_records`) || !strings.Contains(got[len(got)-1], `"name":"_acme-challenge.media.example.com"`) {
		t.Error(got)
	}
	got = nil
	if err := r.Set(ctx, "cloudflare", "media.example.com", "v1", false); err != nil {
		t.Fatal(err)
	}
	if last := got[len(got)-1]; !strings.HasPrefix(last, "DELETE /cf/zones/Z1/dns_records/R1") {
		t.Error(got)
	}
	got = nil
	if err := r.Set(ctx, "duckdns", "media.home.duckdns.org", "v2", true); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got[0], "domains=home&") || !strings.Contains(got[0], "txt=v2") || strings.Contains(got[0], "clear") {
		t.Error(got)
	}
	got = nil
	if err := r.Set(ctx, "desec", "nas.example.org", "v3", true); err != nil {
		t.Fatal(err)
	}
	last := got[len(got)-1]
	var body []map[string]any
	json.Unmarshal([]byte(last[strings.Index(last, " [")+1:]), &body)
	if !strings.HasPrefix(last, "PUT /desec/domains/example.org/rrsets/") || len(body) != 1 || body[0]["subname"] != "_acme-challenge.nas" {
		t.Error(got)
	}
	if err := r.Set(ctx, "cloudflare", "x.example.com", "v", true); err == nil {
		r.Token = func(string) (string, bool) { return "", false }
		if err := r.Set(ctx, "cloudflare", "x.example.com", "v", true); err == nil || !strings.Contains(err.Error(), "Dynamic DNS") {
			t.Error(err)
		}
	}
}

// A server with no public names gives the page empty lists, not null.
func TestViewEmpty(t *testing.T) {
	m := &Manager{File: filepath.Join(t.TempDir(), "public.toml")}
	if err := m.Load(); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(m.View())
	for _, k := range []string{`"names":[]`, `"seen":[]`, `"local":[]`} {
		if !strings.Contains(string(b), k) {
			t.Errorf("%s not in %s", k, b)
		}
	}
}
