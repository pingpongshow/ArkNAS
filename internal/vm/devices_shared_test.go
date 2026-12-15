package vm

import (
	"os"
	"path/filepath"
	"testing"
)

// An opened encrypted disk is the disk below it, from both sides.
func TestShared(t *testing.T) {
	sys := t.TempDir()
	for _, d := range []string{"devices/sda/sda1", "devices/sdb/sdb1", "devices/dm-0/slaves", "devices/dm-1/slaves", "class/block"} {
		os.MkdirAll(filepath.Join(sys, d), 0o755)
	}
	for n, at := range map[string]string{"sda": "sda", "sda1": "sda/sda1", "sdb": "sdb", "sdb1": "sdb/sdb1", "dm-0": "dm-0", "dm-1": "dm-1"} {
		os.Symlink(filepath.Join(sys, "devices", at), filepath.Join(sys, "class/block", n))
	}
	for _, p := range []string{"sda/sda1", "sdb/sdb1"} {
		os.WriteFile(filepath.Join(sys, "devices", p, "partition"), []byte("1"), 0o644)
	}
	os.Symlink("../../sda/sda1", filepath.Join(sys, "devices/dm-0/slaves/sda1"))
	os.Symlink("../../dm-0", filepath.Join(sys, "devices/dm-1/slaves/dm-0")) // one on top of the other
	for _, c := range []struct {
		a, b string
		want bool
	}{{"sda", "dm-0", true}, {"dm-1", "sda1", true}, {"dm-1", "dm-0", true}, {"sdb1", "sdb", true}, {"sdb", "dm-0", false}, {"sda", "sdb", false}} {
		if Shared(sys, c.a, c.b) != c.want || Shared(sys, c.b, c.a) != c.want {
			t.Error(c)
		}
	}
}
