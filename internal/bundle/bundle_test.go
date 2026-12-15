package bundle

import (
	"archive/tar"
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"strings"
	"testing"
)

type nop struct{ io.Writer }

func (nop) Close() error { return nil }

func make1(t *testing.T) (tr Trust, root, rel ed25519.PrivateKey, man []byte, files map[string][]byte) {
	rp, root, _ := ed25519.GenerateKey(rand.Reader)
	_, rel, _ = ed25519.GenerateKey(rand.Reader)
	files = map[string][]byte{}
	m := Manifest{Product: "ArkNAS", Version: "0.1", Build: 5, Files: map[string]File{}}
	for _, n := range Required {
		b := []byte("contents of " + n)
		h := sha256.Sum256(b)
		files[n], m.Files[n] = b, File{int64(len(b)), hex.EncodeToString(h[:])}
	}
	man, _ = json.Marshal(m)
	return Trust{rp, 2}, root, rel, man, files
}

func pack(man, sig []byte, files map[string][]byte) []byte {
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	put := func(n string, c []byte) {
		w.WriteHeader(&tar.Header{Name: n, Size: int64(len(c)), Mode: 0o644})
		w.Write(c)
	}
	put(ManifestName, man)
	put(SigName, sig)
	for _, n := range Required {
		if c, ok := files[n]; ok {
			put(n, c)
		}
	}
	w.Close()
	return b.Bytes()
}

func install(b []byte, t Trust) error {
	r, err := NewReader(bytes.NewReader(b), t)
	if err != nil {
		return err
	}
	return r.Each(func(string, int64) (io.WriteCloser, error) { return nop{io.Discard}, nil })
}

func TestBundle(t *testing.T) {
	tr, root, rel, man, files := make1(t)
	cert := Certify(root, 2, rel.Public().(ed25519.PublicKey))
	sig, err := Sign(man, rel, 2, cert)
	if err != nil {
		t.Fatal(err)
	}
	if err := install(pack(man, sig, files), tr); err != nil {
		t.Fatal("a good image was refused:", err)
	}
	refuse := func(why string, b []byte, t2 Trust) {
		t.Helper()
		if err := install(b, t2); err == nil {
			t.Errorf("accepted: %s", why)
		} else {
			t.Logf("%-28s %v", why, err)
		}
	}
	refuse("changed manifest", pack(bytes.Replace(man, []byte(`"build":5`), []byte(`"build":9`), 1), sig, files), tr)
	other, oroot, _ := ed25519.GenerateKey(rand.Reader)
	refuse("another root key", pack(man, sig, files), Trust{other, 0})
	refuse("no root key", pack(man, sig, files), Trust{})
	forged, _ := Sign(man, rel, 2, Certify(oroot, 2, rel.Public().(ed25519.PublicKey)))
	refuse("key approved by someone else", pack(man, forged, files), tr)
	refuse("withdrawn key", pack(man, sig, files), Trust{tr.Root, 3})
	raised, _ := Sign(man, rel, 3, cert)
	refuse("serial number raised", pack(man, raised, files), Trust{tr.Root, 3})
	files["initrd"] = []byte("contents of xnitrd")
	refuse("damaged file", pack(man, sig, files), tr)
	files["initrd"] = []byte("contents of initrd and more")
	refuse("longer file", pack(man, sig, files), tr)
	delete(files, "initrd")
	refuse("missing file", pack(man, sig, files), tr)
	refuse("rubbish", []byte(strings.Repeat("x", 2048)), tr)
}
