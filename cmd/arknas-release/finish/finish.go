// Package finish makes a release out of what was built without keys: it signs it, and packs it. It
// needs nothing but the standard library and internal/bundle, because the release page has it too.
package finish

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/flate"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"arrayinspect/internal/bundle"
)

// built is what the build without keys says about itself, in build.json.
type built struct {
	Version  string      `json:"version"`
	Build    int64       `json:"build"`
	Kernel   string      `json:"kernel"`
	Snapshot string      `json:"snapshot"`
	Settings int         `json:"settings"` // the format of its settings
	Packages [][4]string `json:"packages"` // name, version, and the same of its source
}

// slotA is where the stick's first copy of the system begins, see os/image/inside.sh.
const slotA = (1 + 256) << 20

var plainVersion = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)

// ReadTrust reads the file that says which key servers accept.
func ReadTrust(p string) (t bundle.Trust, err error) {
	b, err := os.ReadFile(p)
	if err != nil {
		return t, err
	}
	return t, json.Unmarshal(b, &t)
}

// Key is a file with a key. The root key has no Cert.
type Key struct {
	Serial uint32 `json:"serial"`
	Seed   []byte `json:"seed"`
	Cert   []byte `json:"cert,omitempty"`
}

// ReadKey reads a key. With - it comes from the standard input, so that it's never on a drive.
func ReadKey(p string) (k Key, key ed25519.PrivateKey, err error) {
	var b []byte
	if p == "-" {
		b, err = io.ReadAll(io.LimitReader(os.Stdin, 64<<10))
	} else {
		b, err = os.ReadFile(p)
	}
	if err != nil {
		return k, nil, err
	}
	if json.Unmarshal(b, &k) != nil || len(k.Seed) != ed25519.SeedSize {
		return k, nil, errors.New("that isn't a key") // without what was in it
	}
	return k, ed25519.NewKeyFromSeed(k.Seed), nil
}

// Check says whether servers accept what a key signs.
func Check(keyAt string, t bundle.Trust) error {
	k, key, err := ReadKey(keyAt)
	if err != nil {
		return err
	}
	b, err := bundle.SignStick(bundle.Stick{Version: "0.0.0", Build: 1, Size: 1 << 20, SHA256: strings.Repeat("0", 64)}, key, k.Serial, k.Cert)
	if err != nil {
		return err
	}
	_, err = bundle.VerifyStick(b, t)
	return err
}

// Pack makes an update file out of a signed folder.
func Pack(dir, to string) error {
	out, err := os.Create(to)
	if err != nil {
		return err
	}
	defer out.Close()
	w := tar.NewWriter(out)
	for _, n := range append([]string{bundle.ManifestName, bundle.SigName}, bundle.Required...) {
		f, err := os.Open(filepath.Join(dir, n))
		if err != nil {
			return err
		}
		st, err := f.Stat()
		if err == nil {
			err = w.WriteHeader(&tar.Header{Name: n, Size: st.Size(), Mode: 0o644, ModTime: time.Unix(0, 0)})
		}
		if err == nil {
			_, err = io.Copy(w, f)
		}
		f.Close()
		if err != nil {
			return err
		}
	}
	if err := w.Close(); err != nil {
		return err
	}
	return out.Close()
}

// Open unpacks an update file. It checks the signature first, then every file.
func Open(file, dir string, t bundle.Trust) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	r, err := bundle.NewReader(f, t)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return r.Each(func(name string, _ int64) (io.WriteCloser, error) { return os.Create(filepath.Join(dir, name)) })
}

func sum(p string) (int64, string, error) {
	f, err := os.Open(p)
	if err != nil {
		return 0, "", err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	return n, hex.EncodeToString(h.Sum(nil)), err
}

func copyFile(from, to string, mode os.FileMode) error {
	f, err := os.Open(from)
	if err != nil {
		return err
	}
	defer f.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, f); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func mcopy(image string, a ...string) error {
	c := exec.Command("mcopy", append([]string{"-m", "-o", "-i", fmt.Sprintf("%s@@%d", image, slotA)}, a...)...)
	c.Env = append(os.Environ(), "MTOOLS_SKIP_CHECK=1")
	if b, err := c.CombinedOutput(); err != nil {
		return fmt.Errorf("mcopy: %v %s", err, bytes.TrimSpace(b))
	}
	return nil
}

// addition is an archive that the kernel unpacks after the rest of the initrd. It replaces the
// file that names the trusted key. Nothing else in a copy for tests is different.
func addition(trust []byte) []byte {
	var b bytes.Buffer
	put := func(name string, mode int, data []byte) {
		fmt.Fprintf(&b, "070701%08X%08X%08X%08X%08X%08X%08X%08X%08X%08X%08X%08X%08X", 0, mode, 0, 0, 1, 0, len(data), 0, 0, 0, 0, len(name)+1, 0)
		b.WriteString(name + "\x00")
		b.Write(make([]byte, (4-b.Len()%4)%4))
		b.Write(data)
		b.Write(make([]byte, (4-b.Len()%4)%4))
	}
	put("usr/share/arknas/trust.json", 0o100644, trust)
	put("TRAILER!!!", 0, nil)
	return b.Bytes()
}

// Finish signs what was built without keys, and makes the files of a release. For tests it
// makes a key of its own, which nothing else trusts.
func Finish(from, to, keyAt, notesAt string, t bundle.Trust, try bool) error {
	var info built
	b, err := os.ReadFile(filepath.Join(from, "build.json"))
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, &info); err != nil {
		return fmt.Errorf("build.json: %w", err)
	}
	if !plainVersion.MatchString(info.Version) || info.Build <= 0 || info.Kernel == "" || info.Settings <= 0 {
		return errors.New("build.json doesn't say which version this is")
	}
	if err := os.Mkdir(to, 0o755); err != nil {
		return err // never into a folder with something in it
	}
	var k Key
	var key ed25519.PrivateKey
	if try {
		seed := func() ed25519.PrivateKey {
			s := make([]byte, ed25519.SeedSize)
			rand.Read(s) // it never fails
			return ed25519.NewKeyFromSeed(s)
		}
		root := seed()
		key = seed()
		t = bundle.Trust{Root: root.Public().(ed25519.PublicKey), MinSerial: 1}
		k = Key{Serial: 1, Cert: bundle.Certify(root, 1, key.Public().(ed25519.PublicKey))}
	} else if keyAt == "" {
		return errors.New("finish needs -key or -test")
	} else {
		var err error
		if k, key, err = ReadKey(keyAt); err != nil {
			return err
		}
	}

	dir := filepath.Join(to, ".copy")
	if err := os.Mkdir(dir, 0o755); err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	img := filepath.Join(to, "arknas-stick.img")
	if err := copyFile(filepath.Join(from, "stick.img"), img, 0o644); err != nil {
		return err
	}
	for _, n := range bundle.Required {
		if err := mcopy(img, "::/"+n, filepath.Join(dir, n)); err != nil {
			return err
		}
	}
	if try {
		tj, _ := json.Marshal(t)
		if err := os.WriteFile(filepath.Join(to, "trust.json"), tj, 0o644); err != nil {
			return err
		}
		p := filepath.Join(dir, "initrd")
		x, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		x = append(x, make([]byte, (4-len(x)%4)%4)...)
		if err := os.WriteFile(p, append(x, addition(tj)...), 0o644); err != nil {
			return err
		}
		if err := mcopy(img, p, "::/initrd"); err != nil {
			return err
		}
	}

	m := bundle.Manifest{Product: "ArkNAS", Version: info.Version, Build: info.Build, Kernel: info.Kernel, Settings: info.Settings, Files: map[string]bundle.File{}}
	if notesAt != "" {
		b, err := os.ReadFile(notesAt)
		if err != nil {
			return err
		}
		if len(b) > 40<<10 {
			return errors.New("the notes are too long")
		}
		m.Notes = string(b)
	}
	for _, n := range bundle.Required {
		size, h, err := sum(filepath.Join(dir, n))
		if err != nil {
			return err
		}
		m.Files[n] = bundle.File{Size: size, SHA256: h}
	}
	mb, err := json.MarshalIndent(m, "", " ")
	if err != nil {
		return err
	}
	sig, err := bundle.Sign(mb, key, k.Serial, k.Cert)
	if err != nil {
		return err
	}
	if _, err := bundle.Verify(mb, sig, t); err != nil {
		return fmt.Errorf("servers wouldn't accept this: %w", err)
	}
	for n, b := range map[string][]byte{bundle.ManifestName: mb, bundle.SigName: sig} {
		if err := os.WriteFile(filepath.Join(dir, n), b, 0o644); err != nil {
			return err
		}
	}
	if err := mcopy(img, filepath.Join(dir, bundle.ManifestName), filepath.Join(dir, bundle.SigName), "::/"); err != nil {
		return err
	}
	name := fmt.Sprintf("arknas-%s-%d.update", info.Version, info.Build)
	if err := Pack(dir, filepath.Join(to, name)); err != nil {
		return err
	}
	size, h, err := sum(img)
	if err != nil {
		return err
	}
	stick, err := bundle.SignStick(bundle.Stick{Version: info.Version, Build: info.Build, Size: size, SHA256: h}, key, k.Serial, k.Cert)
	if err != nil {
		return err
	}
	if _, err := bundle.VerifyStick(stick, t); err != nil {
		return err
	}
	if err := os.WriteFile(img+".sig", stick, 0o644); err != nil {
		return err
	}
	if try {
		return copyFile(filepath.Join(dir, bundle.ManifestName), filepath.Join(to, bundle.ManifestName), 0o644)
	}

	// From here on only what a release needs.
	if err := os.WriteFile(filepath.Join(to, bundle.ManifestName), mb, 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(to, "build.json"), b, 0o644); err != nil {
		return err
	}
	if err := zipped(filepath.Join(to, "arknas-stick-"+info.Version+".zip"), img, img+".sig"); err != nil {
		return err
	}
	for _, p := range []string{img, img + ".sig"} {
		if err := os.Remove(p); err != nil {
			return err
		}
	}
	for old, new := range map[string]string{"arknas-stick.exe": "windows.exe", "arknas-stick-mac-apple": "mac-apple", "arknas-stick-mac-intel": "mac-intel", "arknas-stick-linux-x86_64": "linux-x86_64", "arknas-stick-linux-arm64": "linux-arm64"} {
		if err := copyFile(filepath.Join(from, "stick", old), filepath.Join(to, "arknas-stick-"+info.Version+"-"+new), 0o755); err != nil {
			return err
		}
	}
	return sums(to)
}

func zipped(to string, files ...string) error {
	f, err := os.Create(to)
	if err != nil {
		return err
	}
	defer f.Close()
	z := zip.NewWriter(f)
	z.RegisterCompressor(zip.Deflate, func(w io.Writer) (io.WriteCloser, error) { return flate.NewWriter(w, flate.BestSpeed) })
	for _, p := range files {
		w, err := z.CreateHeader(&zip.FileHeader{Name: filepath.Base(p), Method: zip.Deflate, Modified: time.Now().UTC()})
		if err != nil {
			return err
		}
		r, err := os.Open(p)
		if err != nil {
			return err
		}
		_, err = io.Copy(w, r)
		r.Close()
		if err != nil {
			return err
		}
	}
	if err := z.Close(); err != nil {
		return err
	}
	return f.Close()
}

func sums(dir string) error {
	es, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var l []string
	for _, e := range es {
		if e.Type().IsRegular() {
			_, h, err := sum(filepath.Join(dir, e.Name()))
			if err != nil {
				return err
			}
			l = append(l, h+"  "+e.Name())
		}
	}
	slices.SortFunc(l, func(a, b string) int { return strings.Compare(a[66:], b[66:]) })
	return os.WriteFile(filepath.Join(dir, "SHA256SUMS.txt"), []byte(strings.Join(l, "\n")+"\n"), 0o644)
}
