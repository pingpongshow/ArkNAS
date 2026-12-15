package pool

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"

	"arrayinspect/internal/luks"
	"arrayinspect/internal/unraidcfg"
)

// TestRealPeek needs real pools. test/os/pools.py makes them in an emulated PC.
func TestRealPeek(t *testing.T) {
	dir := os.Getenv("ARKNAS_REAL_POOLS")
	if dir == "" {
		t.Skip("ARKNAS_REAL_POOLS isn't set")
	}
	key := luks.Secret(os.Getenv("ARKNAS_POOL_KEY"))
	cfg, err := unraidcfg.Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	l := &Linux{Run: "/run/arknas/pools"}
	find := func(name string) *Pool {
		t.Helper()
		ds, end, err := l.Drives()
		if err != nil {
			t.Fatal(err)
		}
		defer end()
		for _, p := range Arrange(ds, cfg.Pools) {
			if p.Name == name {
				return &p
			}
		}
		t.Fatalf("%s wasn't found", name)
		return nil
	}
	ds, end, err := l.Drives()
	if err != nil {
		t.Fatal(err)
	}
	all := Arrange(ds, cfg.Pools)
	end()
	for _, p := range all {
		t.Run(p.Name, func(t *testing.T) {
			p := find(p.Name)
			if !p.Listed {
				t.Fatalf("isn't in the settings: %+v", p)
			}
			lost := strings.HasPrefix(p.Name, "lost") || strings.HasPrefix(p.Name, "gone")
			if p.Vault {
				if _, err := l.Peek(p, false); !p.Locked || err == nil {
					t.Error("should be locked")
				}
				if err := l.Unlock(p, luks.Secret("another key"), true); !errors.Is(err, luks.ErrKey) {
					t.Error(err)
				}
				if err := l.Unlock(p, key, true); err != nil {
					t.Fatal(err)
				}
				defer func() {
					if err := l.Lock(p); err != nil {
						t.Error(err)
					}
				}()
				p = find(p.Name)
			}
			t.Logf("%s %s, %d drives, clean %v, degraded %v, missing %v, problems %q, notes %q", p.FS, p.Profile, len(p.Devices), p.Clean, p.Degraded, p.Missing, p.Problems, p.Notes)
			if p.Degraded != lost || p.Locked {
				t.Errorf("%+v", p)
			}
			if lost {
				if v, err := l.Peek(p, false); err == nil {
					t.Error("opened without saying that a drive is missing: ", v)
				}
			}
			v, err := l.Peek(p, lost)
			if strings.HasPrefix(p.Name, "gone") {
				if err == nil {
					t.Error("opened without half of its files")
				}
				t.Log(err)
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("%+v", *v)
			defer func() {
				if err := l.Close(p); err != nil {
					t.Error(err)
				}
				if _, err := os.Stat(l.Run + "/" + p.UUID); err == nil {
					t.Error("its folder is still there")
				}
			}()
			if cut := strings.HasPrefix(p.Name, "cut"); cut == p.Clean && p.Name != "cut-btrfs" { // Btrfs may have had nothing left to do
				t.Errorf("closed properly: %v", p.Clean)
			}
			if p.Name == "cut-xfs" {
				return // all its files are still in its journal
			}
			c := exec.Command("sha256sum", "--quiet", "-c", "/run/sums/"+p.Name)
			c.Dir = v.Root
			if out, err := c.CombinedOutput(); err != nil {
				t.Errorf("%v\n%s", err, out)
			}
			if err := os.WriteFile(v.Root+"/new", nil, 0o600); err == nil {
				t.Error("it can be written")
			}
			if v.Bytes == 0 || v.Used == 0 || len(v.Folders) < 2 {
				t.Errorf("%+v", v)
			}
		})
	}
	if len(all) != 20 {
		t.Errorf("%d pools", len(all))
	}
}
