// Package unlock opens encrypted storage without anyone typing the key: with a key on a
// USB stick, or with the help of another device on the network.
//
// The storage has one key of its own, and always a passphrase that people
// know. What is kept on the boot stick is that key, locked in a box for each way. A way has
// a pair of keys: the public one puts the storage's key into the box, so that a new key of
// the storage can be added without the stick or the helper. The private one is needed to
// open the box, and it's locked with a secret that isn't on this server.
package unlock

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"

	"golang.org/x/crypto/argon2"

	"arrayinspect/internal/luks"
)

// Box is a key that only the right secret opens.
type Box []byte

var errBox = errors.New("the secret doesn't fit")

const label = "arknas unlock 1 "

func random(n int) []byte {
	b := make([]byte, n)
	rand.Read(b) // never fails: the program ends instead
	return b
}

// lock encrypts with a key made from a secret. what keeps boxes of different kinds and
// different ways apart.
func lock(secret, plain []byte, what string) (Box, error) {
	salt := random(32)
	g, err := machine(secret, salt, what)
	if err != nil {
		return nil, err
	}
	return append(salt, g.Seal(nil, make([]byte, g.NonceSize()), plain, []byte(what))...), nil
}

func open(secret []byte, b Box, what string) ([]byte, error) {
	if len(b) < 32+16 {
		return nil, errBox
	}
	g, err := machine(secret, b[:32], what)
	if err != nil {
		return nil, err
	}
	out, err := g.Open(nil, make([]byte, g.NonceSize()), b[32:], []byte(what))
	if err != nil {
		return nil, errBox
	}
	return out, nil
}

// machine makes a key that is used for one message only, because the salt is random. So
// its counter may begin at zero.
func machine(secret, salt []byte, what string) (cipher.AEAD, error) {
	k, err := hkdf.Key(sha256.New, secret, salt, label+what, 32)
	if err != nil {
		return nil, err
	}
	defer clear(k)
	b, err := aes.NewCipher(k)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(b)
}

// join puts several secrets together, so that all of them are needed.
func join(parts ...[]byte) (out []byte) {
	for _, p := range parts {
		out = binary.BigEndian.AppendUint32(out, uint32(len(p)))
		out = append(out, p...)
	}
	return out
}

// stretch makes guessing a short PIN slow. It only matters for someone who has both the
// boot stick and the stick with the key.
func stretch(pin string, salt []byte) []byte {
	return argon2.IDKey([]byte(pin), salt, 4, 256<<10, 2, 32)
}

// put locks a key for the owner of a private key.
func put(public []byte, k luks.Secret, way string) (Box, error) {
	to, err := ecdh.X25519().NewPublicKey(public)
	if err != nil {
		return nil, err
	}
	mine, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	shared, err := mine.ECDH(to)
	if err != nil {
		return nil, err
	}
	defer clear(shared)
	b, err := lock(join(shared, mine.PublicKey().Bytes(), public), k, "storage "+way)
	return append(mine.PublicKey().Bytes(), b...), err
}

func take(private []byte, b Box, way string) (luks.Secret, error) {
	me, err := ecdh.X25519().NewPrivateKey(private)
	if err != nil {
		return nil, err
	}
	if len(b) < 32 {
		return nil, errBox
	}
	from, err := ecdh.X25519().NewPublicKey(b[:32])
	if err != nil {
		return nil, err
	}
	shared, err := me.ECDH(from)
	if err != nil {
		return nil, err
	}
	defer clear(shared)
	return open(join(shared, b[:32], me.PublicKey().Bytes()), b[32:], "storage "+way)
}
