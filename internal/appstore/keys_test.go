package appstore

import (
	"bytes"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/pbkdf2"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	gopkcs12 "golang.org/x/crypto/pkcs12"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

func TestSHA512Crypt(t *testing.T) {
	// The examples of the description of the "$6$" hash.
	for _, c := range []struct {
		pw, salt string
		rounds   int
		want     string
	}{
		{"Hello world!", "saltstring", 5000, "$6$saltstring$svn8UoSVapNtMuq1ukKS4tPQd8iKwSMHWjl/O817G3uBnIFNjnQJuesI68u4OTLiBFdcbYEdFCoEOfaS35inz1"},
		{"Hello world!", "saltstringsaltstring", 10000, "$6$rounds=10000$saltstringsaltst$OW1/O6BYHV6BcXZu8QVeXbDWra3Oeqh0sbHbbMCVNSnCM/UrjmM0Dp8vOuZeHBy/YTBmSK6H9qs/y3RnOaw5v."},
	} {
		if got := sha512crypt(c.pw, c.salt, c.rounds); got != c.want {
			t.Errorf("%s\n%s", got, c.want)
		}
	}
}

func TestHashes(t *testing.T) {
	out, err := Hashes("a {hash:bcrypt:P} b {hash:argon2id:P} c {hash:sha512crypt:P}", map[string]string{"P": "geheim"})
	f := strings.Fields(out)
	if err != nil || len(f) != 6 || bcrypt.CompareHashAndPassword([]byte(f[1]), []byte("geheim")) != nil ||
		!strings.HasPrefix(f[3], "$argon2id$v=19$m=65536,t=3,p=4$") || !strings.HasPrefix(f[5], "$6$") || len(f[5]) != 3+16+1+86 {
		t.Error(out, err)
	}
	if _, err := Hashes("{hash:bcrypt:P}", map[string]string{"P": ""}); err == nil {
		t.Error("a hash of nothing")
	}
	if _, err := Hashes("{hash:md5:P}", map[string]string{"P": "x"}); err == nil {
		t.Error("an unknown hash")
	}
}

func TestKeys(t *testing.T) {
	s := &secrets{named: map[string]string{}, forms: map[string]string{}}
	text := s.fill("{secret:ec256#k}|{secret#k.public}|{secret#k.publicjwks}|{secret:cert:app.example#c}|{secret#c.cert}|{secret#c.cert}|{secret:vapid#v}|{secret#v.public}|{secret:wireguard#w}|{secret#w.public}|{secret:rsa2048#r.jwks}")
	if s.err != nil {
		t.Fatal(s.err)
	}
	p := strings.Split(text, "|")
	blk, _ := pem.Decode([]byte(p[0]))
	key, err := x509.ParsePKCS8PrivateKey(blk.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	blk, _ = pem.Decode([]byte(p[1]))
	if _, err := x509.ParsePKIXPublicKey(blk.Bytes); err != nil || key == nil {
		t.Error(err)
	}
	var set struct{ Keys []map[string]string }
	if json.Unmarshal([]byte(p[2]), &set) != nil || len(set.Keys) != 1 || set.Keys[0]["kty"] != "EC" || set.Keys[0]["d"] != "" || set.Keys[0]["kid"] == "" {
		t.Error(p[2])
	}
	blk, _ = pem.Decode([]byte(p[4]))
	c, err := x509.ParseCertificate(blk.Bytes)
	if err != nil || c.DNSNames[0] != "app.example" || p[4] != p[5] || c.CheckSignature(c.SignatureAlgorithm, c.RawTBSCertificate, c.Signature) != nil {
		t.Error(err, "one certificate, made once")
	}
	if b, _ := base64.RawURLEncoding.DecodeString(p[7]); len(b) != 65 || b[0] != 4 {
		t.Error("VAPID", p[7])
	}
	wk, _ := base64.StdEncoding.DecodeString(p[8])
	wp, _ := base64.StdEncoding.DecodeString(p[9])
	if x, err := ecdh.X25519().NewPrivateKey(wk); err != nil || string(x.PublicKey().Bytes()) != string(wp) {
		t.Error("WireGuard", err)
	}
	if json.Unmarshal([]byte(p[10]), &set) != nil || set.Keys[0]["kty"] != "RSA" || set.Keys[0]["d"] == "" {
		t.Error(p[10])
	}
	// A key that is kept gives the same parts again.
	again := &secrets{named: map[string]string{"k": p[0], "w": p[8]}, forms: map[string]string{"k": "ec256", "w": "wireguard"}}
	if x := again.fill("{secret#k.publicjwks}|{secret#w.public}"); x != p[2]+"|"+p[9] {
		t.Error(x)
	}
	for _, bad := range []string{"cert:a b", "rsa1024", "ec256:x", "vapid:1"} {
		if checkForm(bad) == nil {
			t.Error(bad)
		}
	}
}

func TestKeysInstalled(t *testing.T) {
	useApps(t, fixtures)
	r, err := Prepare("keys", Around{Host: "10.0.0.5", Data: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	env, err := HashEnv(r.Stack.Env)
	v := EnvValues(env)
	if err != nil || bcrypt.CompareHashAndPassword([]byte(v["HASH"]), []byte(v["PASSWORD"])) != nil || !strings.Contains(env, "HASH='$2a$") {
		t.Fatal(env, err)
	}
	if !strings.Contains(v["JWKS"], `"d":`) {
		t.Error(v["JWKS"])
	}
	if pub, err := keyPart("vapid", v["VAPID"], "public"); err != nil || pub != v["VAPID_PUBLIC"] {
		t.Error("VAPID", err)
	}
	data := t.TempDir()
	if err := Lay("arknas/keys", "keys", Around{Host: "10.0.0.5", Data: data}, v); err != nil {
		t.Fatal(err)
	}
	k, _ := os.ReadFile(filepath.Join(data, "keys", "tls", "key.pem"))
	c, _ := os.ReadFile(filepath.Join(data, "keys", "tls", "cert.pem"))
	if _, err := tls.X509KeyPair(c, k); err != nil {
		t.Error("the certificate is of its key:", err)
	}
	if s, _ := os.Stat(filepath.Join(data, "keys", "tls", "key.pem")); s == nil || s.Mode().Perm() != 0o600 {
		t.Error("its key is the owner's only")
	}
	blk, _ := pem.Decode(c)
	if x, err := x509.ParseCertificate(blk.Bytes); err != nil || len(x.IPAddresses) != 1 || x.IPAddresses[0].String() != "10.0.0.5" {
		t.Error("for the server's address", err)
	}
	steps, _, err := Steps("arknas/keys", "keys", Around{Data: data}, v)
	if err != nil || len(steps) != 1 || steps[0].Command[3] != v["PASSWORD"] || !strings.HasPrefix(steps[0].Command[5], "$argon2id$") || steps[0].Seconds() != 300 || steps[0].Version == "" {
		t.Error(steps, err)
	}
}

func TestMoreKeys(t *testing.T) {
	s := &secrets{named: map[string]string{}, forms: map[string]string{"c": "cert:sign.example", "pw": "len24", "n": "nacl"}}
	text := s.fill("{secret#n}|{secret#n.public}|{secret#c.p12:pw}|{secret#pw}|{secret#c.cert}")
	if s.err != nil {
		t.Fatal(s.err)
	}
	p := strings.Split(text, "|")
	// NaCl's box: the public key is the private one times the base point, both in hex.
	k, _ := hex.DecodeString(p[0])
	x, err := ecdh.X25519().NewPrivateKey(k)
	if err != nil || len(p[0]) != 64 || hex.EncodeToString(x.PublicKey().Bytes()) != p[1] {
		t.Error("nacl", p[0], p[1], err)
	}
	// PKCS #12, with the certificate that is the part .cert, and the key of the secret.
	b, err := base64.StdEncoding.DecodeString(p[2])
	if err != nil {
		t.Fatal(err)
	}
	key, cert, err := gopkcs12.Decode(b, p[3])
	if err != nil {
		t.Fatal(err)
	}
	blk, _ := pem.Decode([]byte(p[4]))
	if !bytes.Equal(cert.Raw, blk.Bytes) || cert.Subject.CommonName != "sign.example" || !key.(*ecdsa.PrivateKey).PublicKey.Equal(cert.PublicKey) {
		t.Error("not the certificate of its key")
	}
	if _, _, err := gopkcs12.Decode(b, "wrong"); err == nil {
		t.Error("it opens without its password")
	}
	if openssl, err := exec.LookPath("openssl"); err == nil {
		f := filepath.Join(t.TempDir(), "a.p12")
		os.WriteFile(f, b, 0o600)
		out, err := exec.Command(openssl, "pkcs12", "-in", f, "-passin", "pass:"+p[3], "-nodes", "-info").CombinedOutput()
		if err != nil || !strings.Contains(string(out), "BEGIN CERTIFICATE") || !strings.Contains(string(out), "PRIVATE KEY") || !strings.Contains(string(out), "MAC: sha1") {
			t.Errorf("OpenSSL can't read it: %v\n%s", err, out)
		}
	}
	// Known answers, as Go's reader of these files has them.
	sesame, _ := bmp("sesame")
	if got := p12Key(1, sesame, []byte("\xff\xff\xff\xff\xff\xff\xff\xff"), 2048, 24); string(got) != "\x7c\xd9\xfd\x3e\x2b\x3b\xe7\x69\x1a\x44\xe3\xbe\xf0\xf9\xea\x0f\xb9\xb8\x97\xd4\xe3\x25\xd9\xd1" {
		t.Errorf("key %x", got)
	}
	if got := p12Key(1, []byte{0, 0}, []byte("\xf3\x7e\x05\xb5\x18\x32\x4b\x4b"), 2048, 24); string(got) != "\x00\xf7\x59\xff\x47\xd1\x4d\xd0\x36\x65\xd5\x94\x3c\xb3\xc4\xa3\x9a\x25\x55\xc0\x2a\xed\x66\xe1" {
		t.Errorf("with zeros %x", got)
	}
	// Errors
	for _, f := range []string{"{secret:cert:a#c}{secret#c.p12}", "{secret:cert:a#c}{secret#c.cert:pw}{secret:len24#pw}", "{secret:cert:a#c}{secret#c.p12:nobody}", "{secret:cert:a#c}{secret:ec256#k}{secret#c.p12:k}"} {
		e := entry{Files: []File{{Path: "a", Text: f}}}
		if _, err := e.forms(); err == nil {
			t.Error("taken:", f)
		}
	}
}

func TestPBKDF2(t *testing.T) {
	h, err := hash("pbkdf2", "secret words")
	f := strings.Split(h, "$")
	if err != nil || len(f) != 3 || f[0] != "pbkdf2:sha256:600000" || len(f[1]) != 16 {
		t.Fatal(h, err)
	}
	k, _ := pbkdf2.Key(sha256.New, "secret words", []byte(f[1]), 600000, 32)
	if hex.EncodeToString(k) != f[2] {
		t.Error(h)
	}
}

func TestMoreInstalled(t *testing.T) {
	useApps(t, fixtures)
	r, err := Prepare("more", Around{Data: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	a := *r.App
	if len(a.Ports) != 1 || !a.Ports[0].Local {
		t.Error(a.Ports)
	}
	if err := HashApp(&a, nil); err != nil {
		t.Fatal(err)
	}
	v := Values(a)
	if !strings.HasPrefix(v["ADMIN_HASH"], "pbkdf2:sha256:600000$") || len(v["PRIVATE_KEY"]) != 64 || len(v["PUBLIC_KEY"]) != 64 {
		t.Error(v)
	}
	steps, _, err := Steps("arknas/more", "more", Around{}, v)
	if err != nil || len(steps) != 2 || steps[0].Show != "Its token" || steps[0].Waits() != 600 || !steps[1].Interactive || strings.Join(steps[1].Entrypoint, " ") != "python -m more" || steps[1].Command[2] != v["ADMIN"] {
		t.Error(steps, err)
	}
	if n, ts := Shown("arknas/more"); len(n) != 1 || n[0] != "ADMIN" || ts[0] != "ADMIN" {
		t.Error(n, ts)
	}
	g, err := Prepare("signer", Around{})
	if err != nil {
		t.Fatal(err)
	}
	e := EnvValues(g.Stack.Env)
	b, _ := base64.StdEncoding.DecodeString(e["CERT"])
	if _, c, err := gopkcs12.Decode(b, e["PASS"]); err != nil || c.Subject.CommonName != "sign.example" {
		t.Error("p12", err)
	}
}

func TestJWK64(t *testing.T) {
	s := &secrets{named: map[string]string{}, forms: map[string]string{"k": "ec256"}}
	v := strings.Split(s.fill("{secret#k.jwk64}|{secret#k.publicjwks}"), "|")
	b, err := base64.RawURLEncoding.DecodeString(v[0])
	var k, set map[string]any
	if err != nil || json.Unmarshal(b, &k) != nil || k["d"] == nil || k["crv"] != "P-256" {
		t.Fatal(string(b), err)
	}
	json.Unmarshal([]byte(v[1]), &set)
	if set["keys"].([]any)[0].(map[string]any)["x"] != k["x"] {
		t.Error("not the same key")
	}
}

// Padded forms decode with "=" as Python's urlsafe_b64decode needs, and the public ones have no
// private part.
func TestJWK64Forms(t *testing.T) {
	for _, form := range []string{"ec256", "rsa2048"} {
		s := &secrets{named: map[string]string{}, forms: map[string]string{"k": form}}
		v := strings.Split(s.fill("{secret#k.jwk64}|{secret#k.publicjwk64}|{secret#k.jwk64pad}|{secret#k.publicjwk64pad}"), "|")
		var keys []map[string]any
		for i, x := range v {
			enc := base64.RawURLEncoding
			if i >= 2 {
				enc = base64.URLEncoding
				if len(x)%4 != 0 {
					t.Errorf("%s: %d isn't padded: %q", form, i, x)
				}
			} else if strings.Contains(x, "=") {
				t.Errorf("%s: %d is padded", form, i)
			}
			b, err := enc.DecodeString(x)
			var k map[string]any
			if err != nil || json.Unmarshal(b, &k) != nil {
				t.Fatal(form, i, err)
			}
			keys = append(keys, k)
		}
		if keys[0]["d"] == nil || keys[2]["d"] == nil || keys[1]["d"] != nil || keys[3]["d"] != nil {
			t.Error(form, "private parts are wrong")
		}
		if keys[0]["kid"] != keys[1]["kid"] || keys[0]["kid"] != keys[3]["kid"] {
			t.Error(form, "not the same key")
		}
	}
}

func TestStepRules(t *testing.T) {
	cmd := []string{"x"}
	for _, x := range []Step{
		{Title: "a", Command: cmd, Interactive: true, Show: "Token"},
		{Title: "a", Command: cmd, Interactive: true, WaitPort: 80},
		{Title: "a", Command: cmd, WaitPath: "/x"},
		{Title: "a", Command: cmd, WaitPort: 80, WaitPath: "x"},
		{Title: "a", Command: cmd, WaitPort: 70000},
		{Title: "a", Command: cmd, WaitPort: 80, WaitTime: 4000},
		{Title: "a", Command: cmd, Show: strings.Repeat("x", 81)},
	} {
		if checkSteps([]Step{x}, false) == nil {
			t.Errorf("taken: %+v", x)
		}
	}
	if err := checkSteps([]Step{{Title: "a", Command: cmd, Show: "Token", WaitPort: 80, WaitPath: "/up", WaitTime: 600}}, false); err != nil {
		t.Error(err)
	}
}
