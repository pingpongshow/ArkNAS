package settings

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStage(t *testing.T) {
	put := func(d string, m map[string]string) {
		for n, s := range m {
			p := filepath.Join(d, n)
			os.MkdirAll(filepath.Dir(p), 0o755)
			if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	is := func(d, n, want string) {
		t.Helper()
		if b, _ := os.ReadFile(filepath.Join(d, n)); string(b) != want {
			t.Errorf("%s: %q, not %q", n, b, want)
		}
	}
	old, now := t.TempDir(), filepath.Join(t.TempDir(), "etc")
	put(old, map[string]string{"users.toml": "old", "array/array.dat": "old", "shares/a.toml": "old"})
	put(now, map[string]string{"users.toml": "now", "array/array.dat": "now", "shares/b.toml": "now", "pools.toml": "now"})
	data, err := Pack(old)
	if err != nil {
		t.Fatal(err)
	}
	if did, err := Swap(now); did || err != nil {
		t.Fatal(did, err)
	}
	if err := Stage(now, data, []string{"array", "pools.toml", "missing", "../x"}); err != nil {
		t.Fatal(err)
	}
	put(now, map[string]string{"array/array.dat": "later"}) // programs go on until the restart
	whole, _ := Pack(now)                                   // what the stick has then
	for range 2 {                                           // a power cut right after it repeats everything
		again := filepath.Join(t.TempDir(), "etc")
		os.MkdirAll(again, 0o755)
		if err := Unpack(whole, again); err != nil {
			t.Fatal(err)
		}
		if did, err := Swap(again); !did || err != nil {
			t.Fatal(did, err)
		}
		is(again, "users.toml", "old")
		is(again, "array/array.dat", "later")
		is(again, "pools.toml", "now")
		is(again, "shares/a.toml", "old")
		is(again, "shares/b.toml", "")
		is(again, order, "")
		is(again, staged, "")
	}
	if err := Stage(now, []byte("damaged"), nil); err != nil {
		t.Fatal(err)
	}
	if did, err := Swap(now); did || err == nil {
		t.Fatal("a damaged one was used")
	}
	is(now, "users.toml", "now")
	is(now, order, "")
}
