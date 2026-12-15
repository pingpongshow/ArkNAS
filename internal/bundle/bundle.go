// Package bundle describes and checks signed system images.
//
// Two keys are involved. The root key stays offline and only signs release keys.
// A release key signs images. A leaked release key is replaced by signing a new
// one with a higher serial number and raising the lowest accepted serial.
package bundle

import (
	"archive/tar"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
)

const (
	imageContext = "ArkNAS image v1\n"
	keyContext   = "ArkNAS release key v1\n"
	ManifestName = "manifest.json"
	SigName      = "manifest.sig"
	maxMeta      = 64 << 10
	maxFile      = 4<<30 - 1 // FAT32 limit
)

// Required are the files every image must have.
var Required = []string{"boot.cfg", "initrd", "system.squashfs", "vmlinuz"}

type File struct {
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Manifest lists an image's files. Build only ever goes up.
type Manifest struct {
	Product string `json:"product"`
	Version string `json:"version"`
	Build   int64  `json:"build"`
	Kernel  string `json:"kernel"`
	// Settings is the format of the settings that this version reads. Versions from before it was
	// counted say nothing, and read format 1.
	Settings int             `json:"settings,omitempty"`
	Files    map[string]File `json:"files"`
	Notes    string          `json:"notes,omitempty"` // what is new, for people
}

// Signature carries the release key together with the root key's approval of it.
type Signature struct {
	Serial  uint32 `json:"serial"`
	Key     []byte `json:"key"`
	KeySig  []byte `json:"key_sig"`
	FileSig []byte `json:"file_sig"`
}

// Trust is what a server accepts.
type Trust struct {
	Root      ed25519.PublicKey
	MinSerial uint32
}

func keyMessage(serial uint32, key []byte) []byte {
	return []byte(fmt.Sprintf("%s%d\n%x\n", keyContext, serial, key))
}

// Certify signs a release key with the root key.
func Certify(root ed25519.PrivateKey, serial uint32, release ed25519.PublicKey) []byte {
	return ed25519.Sign(root, keyMessage(serial, release))
}

// Sign signs a manifest.
func Sign(manifest []byte, release ed25519.PrivateKey, serial uint32, cert []byte) ([]byte, error) {
	return json.Marshal(Signature{serial, release.Public().(ed25519.PublicKey), cert,
		ed25519.Sign(release, append([]byte(imageContext), manifest...))})
}

// trusted checks that the root key has approved the key.
func (s Signature) trusted(t Trust) error {
	if len(t.Root) != ed25519.PublicKeySize {
		return errors.New("this system has no valid root key")
	}
	if len(s.Key) != ed25519.PublicKeySize || !ed25519.Verify(t.Root, keyMessage(s.Serial, s.Key), s.KeySig) {
		return errors.New("signed with a key we don't trust")
	}
	if s.Serial < t.MinSerial {
		return errors.New("signed with a key that has been withdrawn")
	}
	return nil
}

// Verify checks the signature first and only then looks at the contents.
func Verify(manifest, sig []byte, t Trust) (*Manifest, error) {
	var s Signature
	if err := json.Unmarshal(sig, &s); err != nil {
		return nil, errors.New("the signature can't be read")
	}
	if err := s.trusted(t); err != nil {
		return nil, err
	}
	if !ed25519.Verify(s.Key, append([]byte(imageContext), manifest...), s.FileSig) {
		return nil, errors.New("the signature doesn't match")
	}
	var m Manifest
	if err := json.Unmarshal(manifest, &m); err != nil {
		return nil, err
	}
	if m.Product != "ArkNAS" || m.Build <= 0 {
		return nil, errors.New("this isn't an ArkNAS image")
	}
	for _, f := range Required {
		if _, ok := m.Files[f]; !ok {
			return nil, fmt.Errorf("the image has no %s", f)
		}
	}
	if len(m.Files) != len(Required) {
		return nil, errors.New("the image has unexpected files")
	}
	for n, f := range m.Files {
		if b, err := hex.DecodeString(f.SHA256); err != nil || len(b) != sha256.Size || f.Size <= 0 || f.Size > maxFile {
			return nil, fmt.Errorf("the entry for %s is invalid", n)
		}
	}
	return &m, nil
}

// Copy copies one file of the image and checks it on the way.
func (m *Manifest) Copy(w io.Writer, r io.Reader, name string) error {
	f, ok := m.Files[name]
	if !ok {
		return fmt.Errorf("%s is not part of the image", name)
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(w, h), io.LimitReader(r, f.Size+1))
	if err != nil {
		return err
	}
	if n != f.Size || hex.EncodeToString(h.Sum(nil)) != f.SHA256 {
		return fmt.Errorf("%s is damaged", name)
	}
	return nil
}

// Reader reads an update file: a tar with the manifest, its signature, and then
// the files in alphabetical order.
type Reader struct {
	t                   *tar.Reader
	Manifest            *Manifest
	RawManifest, RawSig []byte
	left                []string
}

func NewReader(r io.Reader, t Trust) (*Reader, error) {
	b := &Reader{t: tar.NewReader(r)}
	var err error
	if b.RawManifest, err = b.small(ManifestName); err != nil {
		return nil, err
	}
	if b.RawSig, err = b.small(SigName); err != nil {
		return nil, err
	}
	if b.Manifest, err = Verify(b.RawManifest, b.RawSig, t); err != nil {
		return nil, err
	}
	for n := range b.Manifest.Files {
		b.left = append(b.left, n)
	}
	sort.Strings(b.left)
	return b, nil
}

func (b *Reader) small(name string) ([]byte, error) {
	h, err := b.t.Next()
	if err != nil || h.Name != name || h.Size > maxMeta {
		return nil, errors.New("this isn't an ArkNAS update file")
	}
	return io.ReadAll(b.t)
}

// Each hands over every file in turn. A missing, extra or damaged file is an error.
func (b *Reader) Each(open func(name string, size int64) (io.WriteCloser, error)) error {
	for _, n := range b.left {
		h, err := b.t.Next()
		if err != nil || h.Name != n {
			return fmt.Errorf("the update file is incomplete: %s is missing", n)
		}
		w, err := open(n, b.Manifest.Files[n].Size)
		if err != nil {
			return err
		}
		if err := b.Manifest.Copy(w, b.t, n); err != nil {
			w.Close()
			return err
		}
		if err := w.Close(); err != nil {
			return err
		}
	}
	return nil
}
