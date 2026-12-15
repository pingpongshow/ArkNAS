package bundle

import (
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
)

const packageContext = "ArkNAS package v1\n"

// Package describes something that isn't in the system itself, such as a driver with a
// licence that doesn't allow that. It's for one kernel, and signed like the system.
type Package struct {
	Name    string `json:"name"` // such as "nvidia"
	Title   string `json:"title"`
	Version string `json:"version"`
	Kernel  string `json:"kernel"`
	Licence string `json:"licence"` // what its user agrees to, in plain words
	Size    int64  `json:"size"`    // of its filesystem
	SHA256  string `json:"sha256"`
	// Modules are loaded in this order. Devices are made when they are there.
	Modules []string `json:"modules"`
	Kind    string   `json:"kind,omitempty"`    // "open" or "closed" modules
	Devices []string `json:"devices,omitempty"` // the cards that it knows, such as "2b85"
	Stable  bool     `json:"stable,omitempty"`  // its makers recommend it for everybody
}

type signedPackage struct {
	Text string    `json:"text"` // what was signed, letter by letter
	Sig  Signature `json:"signature"`
}

var packaged = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,30}$`)

func (p Package) valid() error {
	b, err := hex.DecodeString(p.SHA256)
	if err != nil || len(b) != 32 || p.Size <= 0 || p.Size > maxFile || !packaged.MatchString(p.Name) || p.Version == "" || p.Kernel == "" || p.Title == "" {
		return errors.New("the description of the package is invalid")
	}
	return nil
}

// SignPackage makes the description that comes first in a package's file.
func SignPackage(p Package, release ed25519.PrivateKey, serial uint32, cert []byte) ([]byte, error) {
	if err := p.valid(); err != nil {
		return nil, err
	}
	b, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	return json.Marshal(signedPackage{string(b), Signature{serial, release.Public().(ed25519.PublicKey), cert, ed25519.Sign(release, append([]byte(packageContext), b...))}})
}

// VerifyPackage checks that description.
func VerifyPackage(b []byte, t Trust) (p Package, err error) {
	var x signedPackage
	if len(b) > maxMeta || json.Unmarshal(b, &x) != nil {
		return p, errors.New("this isn't a package for ArkNAS")
	}
	if err := x.Sig.trusted(t); err != nil {
		return p, err
	}
	if !ed25519.Verify(x.Sig.Key, append([]byte(packageContext), x.Text...), x.Sig.FileSig) {
		return p, errors.New("the signature doesn't match")
	}
	if err := json.Unmarshal([]byte(x.Text), &p); err != nil {
		return p, err
	}
	return p, p.valid()
}
