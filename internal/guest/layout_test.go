package guest

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLayout(t *testing.T) {
	sys := t.TempDir()
	part := func(n, start, size string) {
		d := filepath.Join(sys, "block", "sdf", n)
		os.MkdirAll(d, 0o755)
		for f, v := range map[string]string{"partition": "1", "start": start, "size": size} {
			os.WriteFile(filepath.Join(d, f), []byte(v+"\n"), 0o644)
		}
	}
	if l := layout(sys, "sdf"); l != "" {
		t.Error(l)
	}
	part("sdf1", "2048", "60000000")
	one := layout(sys, "sdf")
	if one != " sdf1:2048+60000000" {
		t.Error(one)
	}
	// Made a boot drive: other partitions.
	os.RemoveAll(filepath.Join(sys, "block", "sdf", "sdf1"))
	part("sdf1", "2048", "1048576")
	part("sdf2", "1050624", "4194304")
	if l := layout(sys, "sdf"); l == one || l != " sdf1:2048+1048576 sdf2:1050624+4194304" {
		t.Error(l)
	}
}
