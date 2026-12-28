package manage

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWasPublic(t *testing.T) {
	dir := t.TempDir()
	if WasPublic(dir) {
		t.Error("without the settings of then")
	}
	for s, want := range map[string]bool{"schema = 1\non = true\n": true, "schema = 1\non = false\n": false, "on = [": true} {
		if err := os.WriteFile(filepath.Join(dir, "public.toml"), []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
		if WasPublic(dir) != want {
			t.Errorf("%q", s)
		}
	}
}
