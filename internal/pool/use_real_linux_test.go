package pool

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"arrayinspect/internal/luks"
)

// TestRealUse imports every pool, writes to it, and closes it. test/os/pools.py then
// looks whether another system can open them without force.
func TestRealUse(t *testing.T) {
	dir := os.Getenv("ARKNAS_REAL_POOLS")
	if dir == "" {
		t.Skip("ARKNAS_REAL_POOLS isn't set")
	}
	key := luks.Secret(os.Getenv("ARKNAS_POOL_KEY"))
	must(t, os.MkdirAll("/run/arknas/settings", 0o700))
	saves := 0
	l := &Linux{Run: "/run/arknas/pools", Mnt: "/mnt", File: "/run/arknas/settings/pools.toml", Persist: func() error { saves++; return nil }}
	m := New(l)
	must(t, m.Boot(true))
	cfg, err := l.Config(dir)
	must(t, err)
	look := func(name string) Status {
		t.Helper()
		ss, err := m.List()
		must(t, err)
		for _, s := range ss {
			if s.Name == name && s.Listed {
				return s
			}
		}
		t.Fatalf("%s isn't in the list", name)
		return Status{}
	}
	n := 0
	for _, c := range cfg {
		if strings.Contains(c.Name, "~") {
			continue
		}
		t.Run(c.Name, func(t *testing.T) {
			a := Args{From: dir, Name: c.Name}
			if strings.HasPrefix(c.Name, "gone") {
				a.Degraded = true
				if _, err := m.Plan(CmdImport, a); err == nil {
					t.Error("half of its files are missing")
				}
				return
			}
			if strings.HasPrefix(c.FSType, "luks") {
				refuses(t, do(m, CmdImport, a), "key is needed")
				a.Key = luks.Secret("not this one")
				refuses(t, do(m, CmdImport, a), "doesn't open")
				a.Key = key
			}
			if strings.HasPrefix(c.Name, "lost") {
				refuses(t, do(m, CmdImport, a), "is missing")
				a.Degraded = true
			}
			if c.Name == "cut-zfs" || c.Name == "cut-xfs" {
				refuses(t, do(m, CmdImport, a), "didn't close it")
			}
			a.Force = strings.HasPrefix(c.Name, "cut")
			p, err := m.Plan(CmdImport, a)
			must(t, err)
			t.Logf("%q %q", p.Steps, p.Risks)
			must(t, m.Confirm(p.Token))
			s := look(c.Name)
			if s.Where != "/mnt/"+c.Name || s.Use == nil || s.Use.Bytes == 0 || s.Why != "" {
				t.Fatalf("%+v", s)
			}
			out, err := exec.Command("sh", "-c", "cd /mnt/"+c.Name+" && sha256sum --quiet -c /run/sums/"+c.Name).CombinedOutput()
			if err != nil {
				t.Errorf("%v\n%s", err, out)
			}
			must(t, os.WriteFile(s.Where+"/appdata/ours", []byte(strings.Repeat(c.Name+"\n", 5000)), 0o644))
			// Nothing else of these drives may have become writable.
			for _, d := range s.Devices {
				if readonly(d.Node) {
					t.Errorf("%s can't be written", d.Node)
				}
			}
			f, err := os.Open(s.Where + "/appdata/ours")
			must(t, err)
			err = do(m, CmdClose, Args{Name: c.Name})
			f.Close()
			refuses(t, err, "pool.test")
			if look(c.Name).Where == "" {
				t.Fatal("half closed")
			}
			must(t, do(m, CmdClose, Args{Name: c.Name}))
			if s = look(c.Name); s.Where != "" || len(s.Problems) > 0 || s.Vault != s.Locked {
				t.Errorf("%+v", s)
			}
			for _, d := range s.Devices {
				if !readonly(d.Node) {
					t.Errorf("%s isn't locked again", d.Node)
				}
			}
			if _, err := os.Stat("/mnt/" + c.Name); err == nil {
				t.Error("an empty folder was left")
			}
			n++
		})
	}
	// The daemon starts anew, and opens what it may.
	m = New(l)
	err = m.Boot(true)
	t.Log(err)
	ss, e := m.List()
	must(t, e)
	for _, s := range ss {
		if !s.Listed {
			continue
		}
		if closed := strings.HasPrefix(s.Name, "vault") || strings.HasPrefix(s.Name, "lost"); closed != (s.Where == "") || closed != (s.Why != "") {
			t.Errorf("%s: at %q, %s", s.Name, s.Where, s.Why)
		}
	}
	must(t, New(l).Boot(false)) // another one only looks
	for _, s := range ss {
		if s.Listed && s.Vault {
			must(t, do(m, CmdOpen, Args{Name: s.Name, Key: key}))
		}
		if s.Listed && strings.HasPrefix(s.Name, "lost") {
			must(t, do(m, CmdOpen, Args{Name: s.Name, Degraded: true}))
		}
	}
	must(t, m.Stop())
	for _, x := range []string{"zpool list -H", "ls /dev/mapper | grep pool", "ls /mnt | grep -vx disks", "grep /mnt/ /proc/mounts | grep -v ' /mnt/disks '"} {
		if out, _ := exec.Command("sh", "-c", x).CombinedOutput(); len(strings.TrimSpace(string(out))) > 0 {
			t.Errorf("%s: %s", x, out)
		}
	}
	if n != 19 || saves != 19 {
		t.Errorf("%d pools, saved %d times", n, saves)
	}
	b, _ := os.ReadFile(l.File)
	t.Logf("%s", b)
}
