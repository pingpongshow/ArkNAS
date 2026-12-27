package finish

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"arrayinspect/internal/bundle"
)

// built makes a small stick as os/image/build.sh does without keys.
func fakeBuild(t *testing.T) string {
	t.Helper()
	for _, p := range []string{"mcopy", "mformat"} {
		if _, err := exec.LookPath(p); err != nil {
			t.Skip("needs mtools")
		}
	}
	d := t.TempDir()
	img := filepath.Join(d, "stick.img")
	f, err := os.Create(img)
	if err != nil {
		t.Fatal(err)
	}
	f.Truncate(slotA + 40<<20)
	f.Close()
	at := img + "@@257M"
	run := func(a ...string) {
		if b, err := exec.Command(a[0], a[1:]...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %v %s", a, err, b)
		}
	}
	run("mformat", "-i", at, "-T", "81920", "-h", "16", "-s", "63", "-F", "::")
	for _, n := range bundle.Required {
		os.WriteFile(filepath.Join(d, n), []byte("this is "+n), 0o644)
		run("mcopy", "-i", at, filepath.Join(d, n), "::/")
	}
	os.WriteFile(filepath.Join(d, "build.json"), []byte(`{"version":"1.2.3","build":1801330000,"kernel":"6.18.67-arknas","snapshot":"20261227T000000Z","settings":7,"packages":[]}`), 0o644)
	os.Mkdir(filepath.Join(d, "stick"), 0o755)
	for _, n := range []string{"arknas-stick.exe", "arknas-stick-mac-apple", "arknas-stick-mac-intel", "arknas-stick-linux-x86_64", "arknas-stick-linux-arm64"} {
		os.WriteFile(filepath.Join(d, "stick", n), []byte(n), 0o755)
	}
	return d
}

func testKeys(t *testing.T) (string, bundle.Trust) {
	root := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{1}, 32))
	seed := bytes.Repeat([]byte{2}, 32)
	pub := ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey)
	b, _ := json.Marshal(Key{Serial: 3, Seed: seed, Cert: bundle.Certify(root, 3, pub)})
	p := filepath.Join(t.TempDir(), "release.json")
	os.WriteFile(p, b, 0o600)
	return p, bundle.Trust{Root: root.Public().(ed25519.PublicKey), MinSerial: 3}
}

func TestFinish(t *testing.T) {
	from := fakeBuild(t)
	key, trust := testKeys(t)
	to := filepath.Join(t.TempDir(), "out")
	if err := Finish(from, to, key, "", trust, false); err != nil {
		t.Fatal(err)
	}
	es, _ := os.ReadDir(to)
	if len(es) != 10 {
		t.Fatalf("%d files: %v", len(es), es)
	}
	x := filepath.Join(t.TempDir(), "x")
	if err := Open(filepath.Join(to, "arknas-1.2.3-1801330000.update"), x, trust); err != nil {
		t.Fatal(err)
	}
	for _, n := range bundle.Required {
		if b, _ := os.ReadFile(filepath.Join(x, n)); string(b) != "this is "+n {
			t.Errorf("%s: %q", n, b)
		}
	}
	var m bundle.Manifest
	b, _ := os.ReadFile(filepath.Join(to, "manifest.json"))
	if json.Unmarshal(b, &m); m.Settings != 7 || m.Build != 1801330000 {
		t.Errorf("%+v", m)
	}
	other := trust
	other.Root = ed25519.NewKeyFromSeed(bytes.Repeat([]byte{9}, 32)).Public().(ed25519.PublicKey)
	bad := filepath.Join(t.TempDir(), "bad")
	if err := Finish(from, bad, key, "", other, false); err == nil {
		t.Error("it signs with a key that servers don't trust")
	}
	if err := Finish(from, to, key, "", trust, false); err == nil {
		t.Error("it writes into a folder that has something")
	}
}

func TestCheck(t *testing.T) {
	key, trust := testKeys(t)
	if err := Check(key, trust); err != nil {
		t.Error(err)
	}
	trust.MinSerial++
	if Check(key, trust) == nil {
		t.Error("a withdrawn key is accepted")
	}
	k, _, _ := ReadKey(key)
	k.Cert = nil
	b, _ := json.Marshal(k)
	os.WriteFile(key, b, 0o600)
	trust.MinSerial--
	if Check(key, trust) == nil {
		t.Error("a key without approval is accepted")
	}
}

func TestFinishForTests(t *testing.T) {
	from := fakeBuild(t)
	to := filepath.Join(t.TempDir(), "out")
	if err := Finish(from, to, "", "", bundle.Trust{}, true); err != nil {
		t.Fatal(err)
	}
	trust, _ := ReadTrust(filepath.Join(to, "trust.json"))
	x := filepath.Join(t.TempDir(), "x")
	if err := Open(filepath.Join(to, "arknas-1.2.3-1801330000.update"), x, trust); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(x, "initrd"))
	i := bytes.Index(b, []byte("070701"))
	if i < 0 || i%4 != 0 || !strings.HasPrefix(string(b), "this is initrd") {
		t.Fatalf("the start files aren't as they should be: %q", b)
	}
	if got := unpacked(t, b[i:])["usr/share/arknas/trust.json"]; !json.Valid(got) {
		t.Errorf("the keys that a copy for tests trusts: %q", got)
	}
	if _, err := os.Stat(filepath.Join(to, "arknas-stick.img.sig")); err != nil {
		t.Error(err)
	}
	if ms, _ := filepath.Glob(filepath.Join(to, "*.zip")); len(ms) > 0 {
		t.Error("a copy for tests looks like a release")
	}
}

// unpacked reads a cpio archive as the kernel does: a head of 110 characters, the name and the
// file, each filled up to a multiple of 4.
func unpacked(t *testing.T, b []byte) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	for at := 0; ; {
		if len(b) < at+110 || string(b[at:at+6]) != "070701" {
			t.Fatalf("no head of a file at %d", at)
		}
		number := func(field int) int {
			n, err := strconv.ParseUint(string(b[at+6+8*field:at+14+8*field]), 16, 32)
			if err != nil {
				t.Fatal(err)
			}
			return int(n)
		}
		size, long := number(6), number(11)
		from := (at + 110 + long + 3) &^ 3
		if len(b) < from+size {
			t.Fatal("the archive ends too early")
		}
		name := string(b[at+110 : at+110+long-1])
		if name == "TRAILER!!!" {
			return out
		}
		out[name] = b[from : from+size]
		at = (from + size + 3) &^ 3
	}
}
