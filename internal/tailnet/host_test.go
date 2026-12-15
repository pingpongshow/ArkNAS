//go:build linux

package tailnet

import (
	"os"
	"strings"
	"testing"
)

func TestConfined(t *testing.T) {
	if s := confined(Needs{Port: 5}); !strings.Contains(s, "PORT=5\n") || strings.Contains(s, "/mnt") || strings.Contains(s, "Protect") {
		t.Error(s)
	}
	if s := confined(Needs{Files: true}); !strings.Contains(s, "ReadWritePaths=/mnt\n") {
		t.Error(s)
	}
}

func TestCollect(t *testing.T) {
	if os.Getuid() != 0 {
		t.Skip("only root can give files away")
	}
	d := t.TempDir()
	os.Mkdir(d+"/.tailscale", 0o700)
	for n, x := range map[string]string{"a.txt": "old", ".tailscale/a.txt": "new", ".tailscale/b.partial": "half"} {
		os.WriteFile(d+"/"+n, []byte(x), 0o600)
	}
	in, err := os.OpenRoot(d)
	if err != nil {
		t.Fatal(err)
	}
	if err := collect(in); err != nil {
		t.Fatal(err)
	}
	a, _ := os.ReadFile(d + "/a.txt")
	b, _ := os.ReadFile(d + "/a (1).txt")
	if _, err := os.Stat(d + "/.tailscale/b.partial"); string(a) != "old" || string(b) != "new" || err != nil {
		t.Error(string(a), string(b), err)
	}
}
