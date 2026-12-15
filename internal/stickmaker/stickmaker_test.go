package stickmaker

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"arrayinspect/internal/bundle"
)

// toy is a stick in memory. With some wrong.
type toy struct {
	b     []byte
	real  int64 // what is written behind this is lost, as on sticks that lie about their size
	stop  int64 // it's pulled out when this many bytes were written
	wrote int64
}

func (d *toy) ReadAt(p []byte, at int64) (int, error) { return copy(p, d.b[at:]), nil }
func (d *toy) WriteAt(p []byte, at int64) (int, error) {
	if d.wrote += int64(len(p)); d.stop > 0 && d.wrote > d.stop {
		return 0, errors.New("gone")
	}
	for i := range p {
		d.b[(at+int64(i))%d.real] = p[i]
	}
	return len(p), nil
}
func (d *toy) Settle() error { return nil }
func (d *toy) Close() error  { return nil }

func quiet(int64, int64) {}

func TestWrite(t *testing.T) {
	const M = 1 << 20
	image := make([]byte, 5*M+512*7)
	for i := range image {
		image[i] = byte(i>>9) ^ byte(i*7)
	}
	sum := sha256.Sum256(image)
	s := bundle.Stick{Size: int64(len(image)), SHA256: hex.EncodeToString(sum[:])}
	fresh := func(n int64) *toy { return &toy{b: bytes.Repeat([]byte{0xee}, int(n)), real: n} }
	d := fresh(9*M + 1024)
	if err := Write(d, int64(len(d.b)), bytes.NewReader(image), s, quiet, quiet); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(d.b[:len(image)], image) || !bytes.Equal(d.b[8*M:], make([]byte, M+1024)) {
		t.Error("the stick isn't right")
	}
	if d.b[7*M] != 0xee {
		t.Error("more was erased than needed")
	}
	if Write(fresh(4*M), 4*M, bytes.NewReader(image), s, quiet, quiet) == nil {
		t.Error("it doesn't fit")
	}
	d = fresh(9 * M)
	d.real = 3 * M
	if err := Write(d, 9*M, bytes.NewReader(image), s, quiet, quiet); err == nil || !strings.Contains(err.Error(), "smaller than it claims") {
		t.Error("a stick that lies", err)
	}
	// Wherever it's pulled out, it doesn't look like a good one afterwards.
	for stop := int64(M); stop < 7*M; stop += M / 2 {
		d = fresh(9 * M)
		d.stop = stop
		err := Write(d, 9*M, bytes.NewReader(image), s, quiet, quiet)
		if err == nil {
			t.Fatal(stop, "nobody noticed")
		}
		if stop >= M && !bytes.Equal(d.b[:M], make([]byte, M)) {
			t.Error(stop, "it has a beginning")
		}
	}
	changed := bytes.Clone(image)
	changed[3*M]++
	d = fresh(9 * M)
	if Write(d, 9*M, bytes.NewReader(changed), s, quiet, quiet) == nil || !bytes.Equal(d.b[:M], make([]byte, M)) {
		t.Error("an image that was changed after the check")
	}
}

func TestCheck(t *testing.T) {
	pub, root, _ := ed25519.GenerateKey(nil)
	rp, rel, _ := ed25519.GenerateKey(nil)
	p := filepath.Join(t.TempDir(), "x.img")
	image := bytes.Repeat([]byte("ArkNAS! "), 1<<18)
	sum := sha256.Sum256(image)
	sig, err := bundle.SignStick(bundle.Stick{Version: "1", Build: 5, Size: int64(len(image)), SHA256: hex.EncodeToString(sum[:])}, rel, 2, bundle.Certify(root, 2, rp))
	if err != nil {
		t.Fatal(err)
	}
	trust := bundle.Trust{Root: pub, MinSerial: 2}
	os.WriteFile(p, image, 0o644)
	if _, err := Check(p, trust, quiet); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Error(err)
	}
	os.WriteFile(p+".sig", sig, 0o644)
	if s, err := Check(p, trust, quiet); err != nil || s.Build != 5 {
		t.Error(s, err)
	}
	if _, err := Check(p, bundle.Trust{Root: pub, MinSerial: 3}, quiet); err == nil {
		t.Error("a key that was withdrawn")
	}
	if _, err := Check(p, bundle.Trust{Root: rp}, quiet); err == nil {
		t.Error("somebody else's key")
	}
	os.WriteFile(p+".sig", bytes.Replace(sig, []byte(`\"build\":5`), []byte(`\"build\":6`), 1), 0o644)
	if _, err := Check(p, trust, quiet); err == nil {
		t.Error("a changed description")
	}
	os.WriteFile(p+".sig", sig, 0o644)
	for _, x := range [][]byte{image[:len(image)-512], append(bytes.Clone(image), 0), bytes.Replace(image, []byte("!"), []byte("?"), 1)} {
		os.WriteFile(p, x, 0o644)
		if _, err := Check(p, trust, quiet); err == nil {
			t.Error("a changed image")
		}
	}
}

func TestWindows(t *testing.T) {
	ds, err := answer([]byte("\xef\xbb\xbf" + `[{"Number":0,"Name":"Example NVMe","Serial":"A","Size":1000204886016,"Bus":"NVMe","Media":"Fixed hard disk media","Interface":"SCSI","Boot":true,"ReadOnly":false,"Letters":["C"]},
{"Number":1,"Name":"Example Backup","Serial":"B ","Size":4000787030016,"Bus":"USB","Media":"External hard disk media","Interface":"USB","Boot":false,"ReadOnly":false,"Letters":["E"]},
{"Number":2,"Name":"Example Stick","Serial":"C","Size":31457280000,"Bus":"USB","Media":"Removable Media","Interface":"USB","Boot":false,"ReadOnly":false,"Letters":[]},
{"Number":3,"Name":"Windows To Go","Serial":"D","Size":62914560000,"Bus":"USB","Media":"Removable Media","Interface":"USB","Boot":true,"ReadOnly":false,"Letters":["C"]}]`))
	if err != nil || len(ds) != 4 {
		t.Fatal(ds, err)
	}
	for i, want := range []bool{false, false, true, false} {
		if (ds[i].Why(4e9) == "") != want {
			t.Error(ds[i], ds[i].Why(4e9))
		}
	}
	if ds[2].Why(64e9) == "" || !ds[2].Same(ds[2]) || ds[2].Same(ds[3]) {
		t.Error("size or identity")
	}
}
