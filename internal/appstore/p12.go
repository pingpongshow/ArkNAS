package appstore

import (
	"bytes"
	"crypto/cipher"
	"crypto/des"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/x509"
	"encoding/asn1"
	"errors"
)

// A PKCS #12 file holds a key with its certificate, both locked with a password. Some programs
// take only that, such as those that sign documents. It is written as nearly every program
// reads it: the key with three-key Triple DES, the whole with an HMAC of SHA-1, both keyed as
// RFC 7292 says. The certificate is readable, as is usual.

var (
	oidData       = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 7, 1}
	oidKeyBag     = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 12, 10, 1, 2}
	oidCertBag    = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 12, 10, 1, 3}
	oidX509       = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 22, 1}
	oidTripleDES  = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 12, 1, 3}
	oidLocalKeyID = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 21}
	oidSHA1       = asn1.ObjectIdentifier{1, 3, 14, 3, 2, 26}
)

const p12Rounds = 2048

// der is one element: a tag and what it holds.
func der(tag byte, parts ...[]byte) []byte {
	body := bytes.Join(parts, nil)
	n := len(body)
	var size []byte
	switch {
	case n < 0x80:
		size = []byte{byte(n)}
	case n < 0x100:
		size = []byte{0x81, byte(n)}
	case n < 0x10000:
		size = []byte{0x82, byte(n >> 8), byte(n)}
	default:
		size = []byte{0x83, byte(n >> 16), byte(n >> 8), byte(n)}
	}
	return append(append([]byte{tag}, size...), body...)
}

func must(v any) []byte {
	b, err := asn1.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

const (
	sequence = 0x30
	set      = 0x31
	octets   = 0x04
	explicit = 0xa0
)

// bmp is a password as PKCS #12 uses it: UTF-16, big end first, with two zero bytes at the end.
func bmp(password string) ([]byte, error) {
	var out []byte
	for _, r := range password {
		if r > 0xffff {
			return nil, errors.New("a password for a PKCS #12 file has only characters of the first plane")
		}
		out = append(out, byte(r>>8), byte(r))
	}
	return append(out, 0, 0), nil
}

// p12Key makes a key from a password, as RFC 7292 appendix B says, with SHA-1. id is 1 for a
// key, 2 for an IV and 3 for an HMAC.
func p12Key(id byte, password, salt []byte, rounds, size int) []byte {
	const u, v = 20, 64
	fill := func(b []byte) []byte {
		if len(b) == 0 {
			return nil
		}
		out := make([]byte, v*((len(b)+v-1)/v))
		for i := range out {
			out[i] = b[i%len(b)]
		}
		return out
	}
	d := bytes.Repeat([]byte{id}, v)
	in := append(fill(salt), fill(password)...)
	var out []byte
	for len(out) < size {
		h := sha1.Sum(append(append([]byte{}, d...), in...))
		a := h[:]
		for range rounds - 1 {
			h = sha1.Sum(a)
			a = h[:]
		}
		out = append(out, a...)
		if len(out) >= size {
			break
		}
		b := make([]byte, v)
		for i := range b {
			b[i] = a[i%u]
		}
		for j := 0; j < len(in); j += v {
			carry := 1
			for k := v - 1; k >= 0; k-- {
				x := int(in[j+k]) + int(b[k]) + carry
				in[j+k], carry = byte(x), x>>8
			}
		}
	}
	return out[:size]
}

// pkcs12 locks a key (PKCS #8) and its certificate (DER) with a password.
func pkcs12(key, cert []byte, password string) ([]byte, error) {
	pw, err := bmp(password)
	if err != nil {
		return nil, err
	}
	if _, err := x509.ParseCertificate(cert); err != nil {
		return nil, err
	}
	id := sha1.Sum(cert)
	attrs := der(set, der(sequence, must(oidLocalKeyID), der(set, der(octets, id[:]))))

	salt := make([]byte, 8)
	rand.Read(salt)
	block, err := des.NewTripleDESCipher(p12Key(1, pw, salt, p12Rounds, 24))
	if err != nil {
		return nil, err
	}
	pad := 8 - len(key)%8
	locked := append(append([]byte{}, key...), bytes.Repeat([]byte{byte(pad)}, pad)...)
	cipher.NewCBCEncrypter(block, p12Key(2, pw, salt, p12Rounds, 8)).CryptBlocks(locked, locked)
	shrouded := der(sequence, der(sequence, must(oidTripleDES), der(sequence, der(octets, salt), must(p12Rounds))), der(octets, locked))

	certs := der(sequence, der(sequence, must(oidCertBag), der(explicit, der(sequence, must(oidX509), der(explicit, der(octets, cert)))), attrs))
	keys := der(sequence, der(sequence, must(oidKeyBag), der(explicit, shrouded), attrs))
	data := func(b []byte) []byte { return der(sequence, must(oidData), der(explicit, der(octets, b))) }
	safe := der(sequence, data(certs), data(keys))

	macSalt := make([]byte, 8)
	rand.Read(macSalt)
	m := hmac.New(sha1.New, p12Key(3, pw, macSalt, p12Rounds, 20))
	m.Write(safe)
	mac := der(sequence, der(sequence, der(sequence, must(oidSHA1), []byte{5, 0}), der(octets, m.Sum(nil))), der(octets, macSalt), must(p12Rounds))
	return der(sequence, must(3), der(sequence, must(oidData), der(explicit, der(octets, safe))), mac), nil
}
