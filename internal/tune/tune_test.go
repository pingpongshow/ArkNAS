package tune

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTune(t *testing.T) {
	top := t.TempDir()
	at := func(k string) string { return filepath.Join(top, "sys", k) }
	for k, v := range map[string]string{"vm/dirty_ratio": "20", "vm/dirty_background_ratio": "10", "vm/dirty_expire_centisecs": "3000", "net/core/rmem_max": "212992", "net/ipv4/tcp_rmem": "4096\t131072\t6291456"} {
		os.MkdirAll(filepath.Dir(at(k)), 0o755)
		os.WriteFile(at(k), []byte(v+"\n"), 0o644)
	}
	cards := map[string]bool{"eth0": true}
	fresh := func() *Manager {
		return &Manager{File: top + "/tune.toml", Persist: func() error { return nil }, Proc: top + "/sys", Before: top + "/before", Cards: func() []string { return []string{"eth0"} }, Card: func(c string, own bool) error { cards[c] = own; return nil }}
	}
	is := func(k, want string) {
		t.Helper()
		if b, _ := os.ReadFile(at(k)); strings.TrimSpace(string(b)) != want {
			t.Errorf("%s is %s and not %s", k, b, want)
		}
	}
	m := fresh()
	if err := m.Load(); err != nil {
		t.Fatal(err)
	}
	if err := m.Set(Settings{Dirty: 5, Begin: 2, Network: "fast", Plain: []string{"eth0"}}); err != nil {
		t.Fatal(err)
	}
	is("vm/dirty_ratio", "5")
	is("vm/dirty_expire_centisecs", "3000")
	is("net/ipv4/tcp_rmem", "4096 131072 67108864")
	if cards["eth0"] {
		t.Error("the card still does it itself")
	}
	// The service starts again, and everything is taken back.
	m = fresh()
	if err := m.Load(); err != nil || m.Get().Dirty != 5 {
		t.Fatal(err, m.Get())
	}
	if err := m.Set(Settings{}); err != nil {
		t.Fatal(err)
	}
	is("vm/dirty_ratio", "20")
	is("vm/dirty_background_ratio", "10")
	is("net/core/rmem_max", "212992")
	is("net/ipv4/tcp_rmem", "4096\t131072\t6291456")
	if !cards["eth0"] {
		t.Error("the card wasn't put back")
	}
	for _, s := range []Settings{{Dirty: 90}, {Begin: 30}, {Dirty: 5}, {Seconds: 1000}, {Network: "x"}, {Plain: []string{"../x"}}, {Plain: []string{"eth7"}}} {
		if m.Set(s) == nil {
			t.Error("taken:", s)
		}
	}
}
