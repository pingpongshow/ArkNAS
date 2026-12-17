package appstore

import (
	"crypto"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"regexp"
	"slices"
	"strings"
	"time"

	"arrayinspect/internal/docker"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/bcrypt"
)

// Keys are secrets with parts. The secret itself is always the private part, so that it can be
// kept as one of a program's values; the other parts are made from it:
//
//	{secret:rsa2048#k}, {secret:rsa4096#k}, {secret:ec256#k}   private key, PEM (PKCS #8)
//	  {secret#k.public}       public key, PEM
//	  {secret#k.jwks}         {"keys":[…]} with the private key, for a program that signs
//	  {secret#k.publicjwks}   the same with only the public key
//	  {secret#k.jwk64}        one JWK with the private key, JSON in base64url without "=" (JOSE)
//	  {secret#k.publicjwk64}  the same with only the public key
//	  {secret#k.jwk64pad}, {secret#k.publicjwk64pad}   the same two, base64url with "="
//	{secret:cert:NAME#t}      private key (P-256, PEM) of a certificate for NAME
//	  {secret#t.cert}         the certificate, made by itself, valid for 10 years
//	{secret:vapid#v}          VAPID private key, base64url
//	  {secret#v.public}       its public key
//	{secret:wireguard#w}      WireGuard private key, base64
//	  {secret#w.public}       its public key
var keyParts = map[string][]string{
	"rsa2048": {"public", "jwks", "publicjwks", "jwk64", "publicjwk64", "jwk64pad", "publicjwk64pad"}, "rsa4096": {"public", "jwks", "publicjwks", "jwk64", "publicjwk64", "jwk64pad", "publicjwk64pad"}, "ec256": {"public", "jwks", "publicjwks", "jwk64", "publicjwk64", "jwk64pad", "publicjwk64pad"},
	"cert": {"cert", "p12"}, "vapid": {"public"}, "wireguard": {"public"}, "nacl": {"public"},
}

// kind is the kind of a form, such as "cert" for "cert:example.org".
func kind(form string) string {
	k, _, _ := strings.Cut(form, ":")
	if _, ok := keyParts[k]; ok {
		return k
	}
	return ""
}

var certName = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)

// makeKey makes the private part of a key.
func makeKey(form string) (string, error) {
	k, arg, _ := strings.Cut(form, ":")
	if arg != "" && k != "cert" || k == "cert" && !certName.MatchString(arg) {
		return "", fmt.Errorf("{secret:%s} isn't a form that can be made", form)
	}
	switch k {
	case "rsa2048", "rsa4096":
		bits := map[string]int{"rsa2048": 2048, "rsa4096": 4096}[k]
		p, err := rsa.GenerateKey(rand.Reader, bits)
		if err != nil {
			return "", err
		}
		return private(p)
	case "ec256", "cert":
		p, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return "", err
		}
		return private(p)
	case "vapid":
		p, err := ecdh.P256().GenerateKey(rand.Reader)
		if err != nil {
			return "", err
		}
		return base64.RawURLEncoding.EncodeToString(p.Bytes()), nil
	case "wireguard":
		b := make([]byte, 32)
		rand.Read(b)
		b[0] &= 248
		b[31] = b[31]&127 | 64
		return base64.StdEncoding.EncodeToString(b), nil
	case "nacl": // a key of NaCl's box, as libsodium makes it: 32 random bytes, in hex
		b := make([]byte, 32)
		rand.Read(b)
		return hex.EncodeToString(b), nil
	}
	return "", fmt.Errorf("{secret:%s} isn't a form that can be made", form)
}

func private(p any) (string, error) {
	b, err := x509.MarshalPKCS8PrivateKey(p)
	if err != nil {
		return "", err
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: b})), nil
}

// keyPart makes a part of a key from its private part.
func keyPart(form, secret, part string) (string, error) {
	k, arg, _ := strings.Cut(form, ":")
	if !slices.Contains(keyParts[k], part) {
		return "", fmt.Errorf("{secret:%s} has no part .%s", form, part)
	}
	switch k {
	case "vapid":
		b, err := base64.RawURLEncoding.DecodeString(secret)
		if err != nil {
			return "", err
		}
		p, err := ecdh.P256().NewPrivateKey(b)
		if err != nil {
			return "", err
		}
		return base64.RawURLEncoding.EncodeToString(p.PublicKey().Bytes()), nil
	case "nacl":
		b, err := hex.DecodeString(secret)
		if err != nil {
			return "", err
		}
		p, err := ecdh.X25519().NewPrivateKey(b)
		if err != nil {
			return "", err
		}
		return hex.EncodeToString(p.PublicKey().Bytes()), nil
	case "wireguard":
		b, err := base64.StdEncoding.DecodeString(secret)
		if err != nil {
			return "", err
		}
		p, err := ecdh.X25519().NewPrivateKey(b)
		if err != nil {
			return "", err
		}
		return base64.StdEncoding.EncodeToString(p.PublicKey().Bytes()), nil
	}
	blk, _ := pem.Decode([]byte(secret))
	if blk == nil {
		return "", errors.New("a key that was kept can't be read")
	}
	p, err := x509.ParsePKCS8PrivateKey(blk.Bytes)
	if err != nil {
		return "", err
	}
	signer, ok := p.(crypto.Signer)
	if !ok {
		return "", errors.New("a key that was kept can't be read")
	}
	switch part {
	case "public":
		b, err := x509.MarshalPKIXPublicKey(signer.Public())
		if err != nil {
			return "", err
		}
		return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: b})), nil
	case "jwks", "publicjwks":
		return jwks(p, part == "jwks")
	case "jwk64", "publicjwk64", "jwk64pad", "publicjwk64pad":
		// One key as JSON in base64url, as some programs take it: with its private part or only
		// the public one. JOSE leaves out the "=" at the end; "pad" keeps it, for programs that
		// decode with Python's urlsafe_b64decode.
		k, err := jwk(p, !strings.HasPrefix(part, "public"))
		if err != nil {
			return "", err
		}
		b, err := json.Marshal(k)
		if strings.HasSuffix(part, "pad") {
			return base64.URLEncoding.EncodeToString(b), err
		}
		return b64(b), err
	case "cert":
		return certificate(p, arg)
	case "p12":
		return "", fmt.Errorf("{secret:%s} has a part .p12 only with a password, as in .p12:NAME", form)
	}
	return "", fmt.Errorf("{secret:%s} has no part .%s", form, part)
}

// p12 is a PKCS #12 file in base64 of a certificate and its key, locked with password.
func p12(secret, cert, password string) (string, error) {
	k, _ := pem.Decode([]byte(secret))
	c, _ := pem.Decode([]byte(cert))
	if k == nil || c == nil {
		return "", errors.New("a key that was kept can't be read")
	}
	b, err := pkcs12(k.Bytes, c.Bytes, password)
	return base64.StdEncoding.EncodeToString(b), err
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// jwks is a set of one key, as JSON Web Keys (RFC 7517) give it. Its id is made from the public
// key, so that it stays the same.
func jwks(p any, withPrivate bool) (string, error) {
	k, err := jwk(p, withPrivate)
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(map[string][]map[string]string{"keys": {k}})
	return string(b), err
}

// jwk is a key as JSON Web Key.
func jwk(p any, withPrivate bool) (map[string]string, error) {
	k := map[string]string{"use": "sig"}
	switch x := p.(type) {
	case *rsa.PrivateKey:
		k["kty"], k["alg"] = "RSA", "RS256"
		k["n"], k["e"] = b64(x.N.Bytes()), b64(big.NewInt(int64(x.E)).Bytes())
		if withPrivate {
			x.Precompute()
			k["d"], k["p"], k["q"] = b64(x.D.Bytes()), b64(x.Primes[0].Bytes()), b64(x.Primes[1].Bytes())
			k["dp"], k["dq"], k["qi"] = b64(x.Precomputed.Dp.Bytes()), b64(x.Precomputed.Dq.Bytes()), b64(x.Precomputed.Qinv.Bytes())
		}
	case *ecdsa.PrivateKey:
		pub, err := x.PublicKey.ECDH()
		if err != nil {
			return nil, err
		}
		raw := pub.Bytes() // 0x04, x, y
		k["kty"], k["alg"], k["crv"] = "EC", "ES256", "P-256"
		k["x"], k["y"] = b64(raw[1:33]), b64(raw[33:65])
		if withPrivate {
			d, err := x.ECDH()
			if err != nil {
				return nil, err
			}
			k["d"] = b64(d.Bytes())
		}
	default:
		return nil, errors.New("this key has no JSON form")
	}
	pub, _ := x509.MarshalPKIXPublicKey(p.(crypto.Signer).Public())
	id := sha256.Sum256(pub)
	k["kid"] = b64(id[:8])
	return k, nil
}

// certificate is one for name, signed by its own key.
func certificate(p any, name string) (string, error) {
	pub := p.(crypto.Signer).Public()
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		return "", err
	}
	now := time.Now().Add(-time.Hour)
	t := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: name}, NotBefore: now, NotAfter: now.AddDate(10, 0, 0),
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, BasicConstraintsValid: true}
	if ip := net.ParseIP(name); ip != nil {
		t.IPAddresses = []net.IP{ip}
	} else {
		t.DNSNames = []string{name}
	}
	b, err := x509.CreateCertificate(rand.Reader, t, t, pub, p)
	if err != nil {
		return "", err
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: b})), nil
}

// ---- hashes of passwords

// hashMark is the hash of one of a program's values, such as a password that the person typed or
// one that was made up: {hash:bcrypt:ADMIN_PASSWORD}, {hash:argon2id:…} or {hash:sha512crypt:…}.
// It's made when the program is installed, from the value then.
var hashMark = regexp.MustCompile(`\{hash:([a-z0-9]+):([A-Za-z_][A-Za-z0-9_]*)\}`)

// HashKinds are the hashes that can be made.
var HashKinds = []string{"bcrypt", "argon2id", "sha512crypt", "pbkdf2"}

// Hashes fills in the hashes of a text from values. A value that is missing is an error, as is
// an empty one: a hash of nothing would let anybody in.
func Hashes(text string, values map[string]string) (string, error) {
	var bad error
	out := hashMark.ReplaceAllStringFunc(text, func(m string) string {
		p := hashMark.FindStringSubmatch(m)
		v := values[p[2]]
		if v == "" || hashMark.MatchString(v) {
			bad = errors.Join(bad, fmt.Errorf("the value %s that %s is made of is empty", p[2], m))
			return m
		}
		h, err := hash(p[1], v)
		bad = errors.Join(bad, err)
		return h
	})
	return out, bad
}

func hash(kind, password string) (string, error) {
	salt := make([]byte, 16)
	rand.Read(salt)
	switch kind {
	case "bcrypt":
		if len(password) > 72 {
			return "", errors.New("bcrypt takes passwords of at most 72 bytes")
		}
		b, err := bcrypt.GenerateFromPassword([]byte(password), 12)
		return string(b), err
	case "argon2id":
		const m, t, p = 64 << 10, 3, 4
		k := argon2.IDKey([]byte(password), salt, t, m, p, 32)
		r := base64.RawStdEncoding
		return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, m, t, p, r.EncodeToString(salt), r.EncodeToString(k)), nil
	case "sha512crypt":
		const letters = "./0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
		s := make([]byte, 16)
		for i := range s {
			s[i] = letters[int(salt[i])%len(letters)]
		}
		return sha512crypt(password, string(s), 5000), nil
	case "pbkdf2": // as Werkzeug writes it, which Flask programs use
		const letters, rounds = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789", 600000
		s := make([]byte, 16)
		for i := range s {
			s[i] = letters[int(salt[i])%len(letters)]
		}
		k, err := pbkdf2.Key(sha256.New, password, s, rounds, 32)
		return fmt.Sprintf("pbkdf2:sha256:%d$%s$%x", rounds, s, k), err
	}
	return "", fmt.Errorf("{hash:%s} isn't a hash that can be made", kind)
}

// sha512crypt is the "$6$" hash of glibc's crypt(3), as its author describes it.
func sha512crypt(password, salt string, rounds int) string {
	if len(salt) > 16 {
		salt = salt[:16]
	}
	pw, s := []byte(password), []byte(salt)
	b := sha512.New()
	b.Write(pw)
	b.Write(s)
	b.Write(pw)
	sumB := b.Sum(nil)
	a := sha512.New()
	a.Write(pw)
	a.Write(s)
	for n := len(pw); n > 0; n -= 64 {
		a.Write(sumB[:min(n, 64)])
	}
	for n := len(pw); n > 0; n >>= 1 {
		if n&1 != 0 {
			a.Write(sumB)
		} else {
			a.Write(pw)
		}
	}
	sumA := a.Sum(nil)
	dp := sha512.New()
	for range pw {
		dp.Write(pw)
	}
	sumDP := dp.Sum(nil)
	p := make([]byte, 0, len(pw))
	for n := len(pw); n > 0; n -= 64 {
		p = append(p, sumDP[:min(n, 64)]...)
	}
	ds := sha512.New()
	for range 16 + int(sumA[0]) {
		ds.Write(s)
	}
	sumDS := ds.Sum(nil)
	sb := make([]byte, 0, len(s))
	for n := len(s); n > 0; n -= 64 {
		sb = append(sb, sumDS[:min(n, 64)]...)
	}
	c := sumA
	for i := range rounds {
		h := sha512.New()
		if i&1 != 0 {
			h.Write(p)
		} else {
			h.Write(c)
		}
		if i%3 != 0 {
			h.Write(sb)
		}
		if i%7 != 0 {
			h.Write(p)
		}
		if i&1 != 0 {
			h.Write(c)
		} else {
			h.Write(p)
		}
		c = h.Sum(nil)
	}
	const letters = "./0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	var out []byte
	put := func(b2, b1, b0 byte, n int) {
		w := uint(b2)<<16 | uint(b1)<<8 | uint(b0)
		for ; n > 0; n-- {
			out = append(out, letters[w&63])
			w >>= 6
		}
	}
	order := [][3]int{{0, 21, 42}, {22, 43, 1}, {44, 2, 23}, {3, 24, 45}, {25, 46, 4}, {47, 5, 26}, {6, 27, 48}, {28, 49, 7}, {50, 8, 29}, {9, 30, 51}, {31, 52, 10},
		{53, 11, 32}, {12, 33, 54}, {34, 55, 13}, {56, 14, 35}, {15, 36, 57}, {37, 58, 16}, {59, 17, 38}, {18, 39, 60}, {40, 61, 19}, {62, 20, 41}}
	for _, o := range order {
		put(c[o[0]], c[o[1]], c[o[2]], 4)
	}
	put(0, 0, c[63], 2)
	head := "$6$"
	if rounds != 5000 {
		head += fmt.Sprintf("rounds=%d$", rounds)
	}
	return head + salt + "$" + string(out)
}

// HashApp fills in the hashes of a container from the list, from its values as they are now.
// Values that are hidden, as the pages send those they didn't change, are those of was.
func HashApp(a *docker.App, was *docker.App) error {
	values := Values(*a)
	for n, v := range values {
		if v == docker.Hidden && was != nil {
			values[n] = Values(*was)[n]
		}
		if values[n] == docker.Hidden {
			values[n] = ""
		}
	}
	var bad []error
	for i := range a.Vars {
		v, err := Hashes(a.Vars[i].Value, values)
		a.Vars[i].Value, bad = v, append(bad, err)
	}
	for _, s := range []*string{&a.Command, &a.Options} {
		v, err := Hashes(*s, values)
		*s, bad = v, append(bad, err)
	}
	return errors.Join(bad...)
}

// HashEnv does the same for the values of a group.
func HashEnv(env string) (string, error) {
	values := EnvValues(env)
	var out strings.Builder
	var bad []error
	for l := range strings.Lines(env) {
		if n, v, ok := strings.Cut(l, "="); ok && hashMark.MatchString(v) {
			h, err := Hashes(v, values)
			bad = append(bad, err)
			// A hash has $ in it, which Compose would take for a value of its own.
			if err == nil {
				h = strings.TrimRight(h, "\n")
				h = "'" + h + "'\n"
			}
			l = n + "=" + h
		}
		out.WriteString(l)
	}
	return out.String(), errors.Join(bad...)
}

// EnvValues are the values of a group, by their names.
func EnvValues(env string) map[string]string {
	out := map[string]string{}
	for l := range strings.Lines(env) {
		l = strings.TrimSpace(l)
		if n, v, ok := strings.Cut(l, "="); ok && !strings.HasPrefix(l, "#") {
			if len(v) >= 2 && (v[0] == '\'' || v[0] == '"') && v[len(v)-1] == v[0] {
				v = v[1 : len(v)-1]
			}
			out[strings.TrimSpace(strings.TrimPrefix(n, "export "))] = v
		}
	}
	return out
}
