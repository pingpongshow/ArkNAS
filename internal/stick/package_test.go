package stick

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
)

type place struct {
	b    []byte
	lose bool // it forgets what is written behind the first MB
}

func (p *place) ReadAt(b []byte, at int64) (int, error) { return copy(b, p.b[at:]), nil }
func (p *place) WriteAt(b []byte, at int64) (int, error) {
	if len(b)%512 != 0 || at%512 != 0 || at+int64(len(b)) > int64(len(p.b)) {
		return 0, errors.New("not whole sectors inside")
	}
	if p.lose && at%(3<<20) > 1<<20 {
		return len(b), nil
	}
	return copy(p.b[at:], b), nil
}
func (p *place) Sync() error { return nil }
func (p *place) Size() int64 { return int64(len(p.b)) }

func TestPackagePlace(t *testing.T) {
	p := &place{b: make([]byte, 6<<20)}
	get := func() (string, error) {
		var out *bytes.Buffer
		err := GetPackage(p, func() (io.Writer, error) { out = &bytes.Buffer{}; return out, nil })
		if err != nil {
			return "", err
		}
		return out.String(), nil
	}
	put := func(s string) error { return PutPackage(p, strings.NewReader(s), int64(len(s))) }
	if _, err := get(); !errors.Is(err, ErrNoPackage) {
		t.Fatal(err)
	}
	one, two, three := strings.Repeat("a package ", 250007), strings.Repeat("another ", 200001), "a small one"
	for _, x := range []string{one, two, three, one} {
		if err := put(x); err != nil {
			t.Fatal(err)
		}
		if got, err := get(); err != nil || got != x {
			t.Fatal(err, len(got), len(x))
		}
	}
	if PutPackage(p, strings.NewReader(""), 5<<20) == nil {
		t.Error("too large a package was taken")
	}
	// The power fails while one is written, and later the newest one is damaged.
	if err := PutPackage(p, strings.NewReader(two[:1<<20]), int64(len(two))); err == nil {
		t.Error("half a package is enough")
	}
	if got, err := get(); err != nil || got != one {
		t.Error("the one before is gone:", err)
	}
	if put(two) != nil {
		t.Fatal("it isn't written")
	}
	for i := range p.b { // both have this byte in their contents, and only the newest is hit
		if i%(3<<20) == packStart+9 && p.b[i] == two[9] {
			p.b[i] ^= 1
			break
		}
	}
	if got, err := get(); err != nil || got != one {
		t.Error("damage isn't seen, or the older one isn't used", err)
	}
	p.lose = true
	if err := put(strings.Repeat("7", 5<<19)); err == nil {
		t.Error("a stick that forgets isn't seen")
	}
	p.lose = false
	if WipePackage(p) != nil {
		t.Fatal()
	}
	if _, err := get(); !errors.Is(err, ErrNoPackage) {
		t.Error("it's still there")
	}
}
