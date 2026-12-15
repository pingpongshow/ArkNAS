package stick

import (
	"bytes"
	"strings"
	"testing"
)

func TestEnv(t *testing.T) {
	b := Boot{Good: "a", Next: "b", Tries: 3}
	e, err := FormatEnv(b.Env())
	if err != nil || len(e) != EnvSize || !strings.HasPrefix(string(e), envHead) {
		t.Fatal(err, len(e))
	}
	m, err := ParseEnv(e)
	if err != nil || BootFrom(m) != b {
		t.Fatal(err, BootFrom(m))
	}
	if strings.Trim(string(e[512:]), "#") != "" {
		t.Fatal("values must be in the first sector")
	}
	if _, err := FormatEnv(map[string]string{"x": strings.Repeat("y", 600)}); err == nil {
		t.Fatal("a long state must be refused")
	}
	if _, err := ParseEnv(make([]byte, EnvSize)); err == nil {
		t.Fatal("a blank block must be refused")
	}
}

func TestBootState(t *testing.T) {
	for _, m := range []map[string]string{nil, {"good": "x"}, {"good": "a", "next": "a", "tries": "2"}, {"good": "a", "next": "b", "tries": "9"}, {"good": "a", "next": "b", "tries": "-1"}} {
		if b := BootFrom(m); b.Good != "a" || b.Next != "" {
			t.Errorf("%v gave %+v", m, b)
		}
	}
	b, err := Boot{Good: "a", Bad: "b"}.Trial("b")
	if err != nil || b != (Boot{Good: "a", Next: "b", Tries: 3}) {
		t.Fatal(b, err)
	}
	if _, err := (Boot{Good: "a"}).Trial("a"); err == nil {
		t.Fatal("the good copy must never be put on trial")
	}
	if c := b.Confirm("b"); c != (Boot{Good: "b"}) {
		t.Fatal(c)
	}
	if c := b.Confirm("a"); c != b {
		t.Fatal("running the old copy must not confirm the new one")
	}
}

func FuzzLocate(f *testing.F) {
	h := make([]byte, 8192)
	copy(h[11:], []byte{0, 2, 1, 1, 0, 1})
	h[32], h[36], h[44] = 14, 1, 2
	copy(h[82:], "FAT32")
	h[510], h[511] = 0x55, 0xaa
	f.Add(h)
	f.Fuzz(func(t *testing.T, b []byte) {
		x, err := Locate(bytes.NewReader(b), "config/settings-a.tar")
		if err == nil && (x.Offset < 0 || x.Size <= 0) {
			t.Fatal(x)
		}
	})
}
