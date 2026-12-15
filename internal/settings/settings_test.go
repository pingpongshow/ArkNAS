package settings

import (
	"archive/tar"
	"bytes"
	"errors"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
)

// disk behaves like a stick that can lose power. Writes since the last Sync may
// or may not have reached it, in any order, sector by sector.
type disk struct {
	safe    []byte
	pending []write
	budget  int // sectors until the power goes; -1 for never
	garble  bool
	rnd     *rand.Rand
}
type write struct {
	off int64
	b   []byte
}

var errPower = errors.New("power cut")

func (d *disk) ReadAt(p []byte, off int64) (int, error) {
	v := append([]byte(nil), d.safe[off:off+int64(len(p))]...)
	for _, w := range d.pending {
		for i, c := range w.b {
			if j := w.off + int64(i) - off; j >= 0 && j < int64(len(v)) {
				v[j] = c
			}
		}
	}
	return copy(p, v), nil
}
func (d *disk) WriteAt(p []byte, off int64) (int, error) {
	for i := 0; i < len(p); i += 512 {
		if d.budget == 0 {
			return i, errPower
		}
		d.budget--
		d.pending = append(d.pending, write{off + int64(i), append([]byte(nil), p[i:i+512]...)})
	}
	return len(p), nil
}
func (d *disk) Sync() error {
	if d.budget == 0 {
		return errPower
	}
	for _, w := range d.pending {
		copy(d.safe[w.off:], w.b)
	}
	d.pending = nil
	return nil
}

// cut turns the power off: some unflushed sectors made it, others didn't.
func (d *disk) cut() {
	for _, w := range d.pending {
		if d.rnd.Intn(2) == 0 {
			copy(d.safe[w.off:], w.b)
		}
		if d.garble { // a cheap stick spoils the whole block it was working on
			s := w.off / (128 << 10) * (128 << 10)
			d.rnd.Read(d.safe[s:min(s+128<<10, Size)])
		}
	}
	d.pending, d.budget = nil, -1
}

// Every save either fully happens or leaves the previous settings in place.
func TestPowerCuts(t *testing.T) {
	const cuts = 2000
	rnd := rand.New(rand.NewSource(1))
	for _, garble := range []bool{false, true} {
		mk := func() *disk { return &disk{safe: make([]byte, Size), budget: -1, rnd: rnd, garble: garble} }
		a, b := mk(), mk()
		d := [2]Device{a, b}
		cur := []byte("first")
		if _, err := Save(d, cur); err != nil {
			t.Fatal(err)
		}
		old, done := 0, 0
		for i := 0; i < cuts/2; i++ {
			next := make([]byte, 1+rnd.Intn(20000))
			rnd.Read(next)
			a.budget = rnd.Intn(45)
			b.budget = a.budget
			_, err := Save(d, next)
			a.cut()
			b.cut()
			_, got, _, lerr := Load(d)
			switch {
			case lerr != nil:
				t.Fatalf("cut %d (garble %v): settings lost: %v", i, garble, lerr)
			case bytes.Equal(got, next):
				done++
			case err != nil && bytes.Equal(got, cur):
				old++
			default:
				t.Fatalf("cut %d (garble %v): wrong settings came back", i, garble)
			}
			cur = got
		}
		t.Logf("garble %v: %d cuts kept the old settings, %d had finished saving", garble, old, done)
		if old == 0 || done == 0 {
			t.Fatal("the test didn't cut power at useful moments")
		}
	}
}

type broken struct{ *disk }

func (broken) ReadAt([]byte, int64) (int, error) { return 0, errors.New("read error") }

// If a copy can't be read it might be the newest, so it must not be replaced blindly.
func TestUnreadableCopy(t *testing.T) {
	mk := func() *disk { return &disk{safe: make([]byte, Size), budget: -1} }
	if _, err := Save([2]Device{broken{mk()}, broken{mk()}}, []byte("x")); err == nil || errors.Is(err, ErrNone) {
		t.Fatal("expected a read error, got", err)
	}
}

func TestPack(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	os.MkdirAll(filepath.Join(a, "shares"), 0o755)
	os.WriteFile(filepath.Join(a, "shares", "media.toml"), []byte("name = \"media\"\n"), 0o644)
	os.WriteFile(filepath.Join(a, "password"), []byte("secret"), 0o600)
	os.WriteFile(filepath.Join(a, ".tmp-1"), []byte("half"), 0o600)
	p, err := Pack(a)
	if err != nil {
		t.Fatal(err)
	}
	if err := Unpack(p, b); err != nil {
		t.Fatal(err)
	}
	q, _ := Pack(b)
	if !bytes.Equal(p, q) {
		t.Fatal("the settings changed on the way")
	}
	if st, _ := os.Stat(filepath.Join(b, "password")); st.Mode().Perm() != 0o600 {
		t.Fatal("a private file became readable")
	}
	if _, err := os.Stat(filepath.Join(b, ".tmp-1")); err == nil {
		t.Fatal("an unfinished file was saved")
	}
}

func TestUnpackRefusesEscapes(t *testing.T) {
	for _, n := range []string{"../x", "/etc/x", "a/../../x", "a//b"} {
		if err := Unpack(tarWith(n), t.TempDir()); err == nil {
			t.Errorf("%q was accepted", n)
		}
	}
}

func tarWith(name string) []byte {
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	w.WriteHeader(&tar.Header{Name: name, Size: 1, Mode: 0o644, Typeflag: tar.TypeReg})
	w.Write([]byte("x"))
	w.Close()
	return b.Bytes()
}

func TestForget(t *testing.T) {
	mk := func() *disk { return &disk{safe: make([]byte, Size), budget: -1} }
	a, b := mk(), mk()
	d := [2]Device{a, b}
	for _, x := range []string{"a secret", "another secret", "nothing"} {
		if _, err := Save(d, []byte(x)); err != nil {
			t.Fatal(err)
		}
	}
	if err := Forget(d); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(a.safe, []byte("secret")) || bytes.Contains(b.safe, []byte("secret")) {
		t.Error("the copy from before is still there")
	}
	if _, x, _, err := Load(d); err != nil || string(x) != "nothing" {
		t.Error(string(x), err)
	}
	if _, err := Save(d, []byte("new")); err != nil {
		t.Error(err)
	}
}
