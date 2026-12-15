package lan

import (
	"os"
	"path/filepath"
	"testing"
)

func TestHolds(t *testing.T) {
	proc, pool, at := t.TempDir(), t.TempDir(), t.TempDir()
	put := func(f, s string) {
		os.MkdirAll(filepath.Dir(f), 0o755)
		if err := os.WriteFile(f, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put(pool+"/My files/a", "")
	put(proc+"/fs/nfsd/clients/3/states", `- 0x1: { type: open, access: rw, deny: --, superblock: "00:41:9", filename: "Other/a", owner: "x" }`+"\n")
	if holds(proc, at, pool) {
		t.Error("a file that is elsewhere")
	}
	put(proc+"/fs/nfsd/clients/4/states", `- 0x1: { type: deleg, access: r, superblock: "00:41:9", filename: "My\040files/a" }`+"\n")
	if !holds(proc, at, pool) {
		t.Error("a file on this pool isn't noticed")
	}
}
