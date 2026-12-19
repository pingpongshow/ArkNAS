package manage

import (
	"arrayinspect/internal/access"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"arrayinspect/internal/api"
	"arrayinspect/internal/settings"
)

type quietHost struct {
	Host
	did string
}

func (h *quietHost) Name() string            { return "attic" }
func (h *quietHost) Power(what string) error { h.did = what; return nil }

func confServer(t *testing.T, files map[string]string) (*Server, *quietHost) {
	h := &quietHost{}
	s := &Server{Config: t.TempDir(), Host: h, Version: "1.0.0", Persist: func() error { return nil }}
	s.api = api.Dial(filepath.Join(t.TempDir(), "nobody.sock"))
	for n, v := range files {
		confPut(t, filepath.Join(s.Config, n), v)
	}
	return s, h
}

func confPut(t *testing.T, f, v string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(f), 0o755)
	if err := os.WriteFile(f, []byte(v), 0o600); err != nil {
		t.Fatal(err)
	}
}

func confRead(s *Server, n string) string {
	b, _ := os.ReadFile(filepath.Join(s.Config, n))
	return string(b)
}

// A part is reset at the next start, the rest stays, and it can be taken back.
func TestResetAndUndo(t *testing.T) {
	s, h := confServer(t, map[string]string{"machine-id": "me", "users.toml": "[[user]]\nname=\"anna\"\n", "network.toml": "fixed", "shares/Films.toml": "x", "array/array.dat": "layout", "pools.toml": "pools"})
	if err := s.doReset(Reset{What: "part", Part: "network"}, "Resetting: Network"); err == nil || h.did != "" {
		t.Fatal("it goes on although nobody knows what storage does", err, h.did)
	}
	tmp, err := s.mixed("", []string{"network"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.replace(tmp, "Resetting: Network", stays, true); err != nil || h.did != "reboot" {
		t.Fatal(err, h.did)
	}
	if confRead(s, "network.toml") != "fixed" {
		t.Error("it's changed before the restart")
	}
	confPut(t, filepath.Join(s.Config, "array/array.dat"), "newer layout")
	if did, err := settings.Swap(s.Config); !did || err != nil {
		t.Fatal(did, err)
	}
	if confRead(s, "network.toml") != "" || confRead(s, "shares/Films.toml") != "x" || confRead(s, "array/array.dat") != "newer layout" || confRead(s, "machine-id") != "me" {
		t.Error("the wrong settings are left")
	}
	u := s.undo()
	if u == nil || u.What != "Resetting: Network" || time.Until(u.Until) < 29*24*time.Hour {
		t.Fatalf("%+v", u)
	}
	// All settings: only who the server is and where its disks are.
	if err := s.replace(t.TempDir(), "Resetting all settings", stays, true); err != nil {
		t.Fatal(err)
	}
	if _, err := settings.Swap(s.Config); err != nil || confRead(s, "users.toml") != "" || confRead(s, "pools.toml") != "pools" || confRead(s, "machine-id") != "me" || s.undo() == nil {
		t.Error("all settings", err)
	}
	// What was kept has the settings, but nothing older in it again.
	b, _, err := s.plainConfig()
	if err != nil || strings.Contains(string(b), undoFile) {
		t.Error("a copy has what is kept for going back in it", err)
	}
}

// Erasing leaves nothing but the note for the start.
func TestErase(t *testing.T) {
	s, _ := confServer(t, map[string]string{"machine-id": "me", "users.toml": "x", "array/array.dat": "layout"})
	tmp := t.TempDir()
	confPut(t, filepath.Join(tmp, settings.Fresh), "")
	if err := s.replace(tmp, "Erasing the config", nil, false); err != nil {
		t.Fatal(err)
	}
	if _, err := settings.Swap(s.Config); err != nil {
		t.Fatal(err)
	}
	es, _ := os.ReadDir(s.Config)
	if len(es) != 1 || es[0].Name() != settings.Fresh {
		t.Error("something is left", es)
	}
}

// Copies are encrypted, made only after changes, and only the newest are kept.
func TestConfigCopies(t *testing.T) {
	s, _ := confServer(t, map[string]string{"machine-id": "me", "users.toml": "[[user]]\nname=\"anna\"\n"})
	mntFolder = t.TempDir()
	defer func() { mntFolder = "/mnt" }()
	os.MkdirAll(filepath.Join(mntFolder, "user", "safe"), 0o755)
	os.Symlink("/etc", filepath.Join(mntFolder, "user", "safe", "link"))
	for _, bad := range []string{"", "/etc", mntFolder, mntFolder + "/user", mntFolder + "/user/none", mntFolder + "/user/../../etc"} {
		if r, _, err := spot(bad); err == nil {
			r.Close()
			t.Error("accepted", bad)
		}
	}
	salt := strings.Repeat("ab", 16)
	s.confs.set = &Copies{On: true, Set: true, Folder: mntFolder + "/user/safe/link/x", Keep: 2, Salt: salt, Key: strings.Repeat("cd", 32)}
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := s.CopyConfig(now, true); err == nil {
		t.Error("it follows a link out of the share")
	}
	s.confs.set.Folder = mntFolder + "/user/safe/config"
	if err := s.CopyConfig(now, true); err != nil {
		t.Fatal(err)
	}
	for d := 1; d < 5; d++ {
		if d != 2 { // on that day nothing changes
			confPut(t, filepath.Join(s.Config, "network.toml"), strings.Repeat("x", d))
		}
		if err := s.CopyConfig(now.AddDate(0, 0, d), false); err != nil {
			t.Fatal(err)
		}
		if err := s.CopyConfig(now.AddDate(0, 0, d).Add(time.Hour), false); err != nil {
			t.Fatal(err)
		}
	}
	confPut(t, mntFolder+"/user/safe/config/attic-mine.arknas", "somebody's own")
	l, err := s.copies(s.confs.set.Folder)
	names := []string{}
	for _, c := range l {
		names = append(names, c.Name)
	}
	slices.Sort(names)
	if err != nil || !slices.Equal(names, []string{"attic-2026-01-05-030405.arknas", "attic-2026-01-06-030405.arknas", "attic-mine.arknas"}) {
		t.Error(names, err)
	}
	b, err := s.fetched("attic-2026-01-06-030405.arknas")
	if err != nil || strings.Contains(string(b), "anna") {
		t.Fatal("not encrypted", err)
	}
	if _, _, err := unseal("wrong", b); err == nil {
		t.Error("any passphrase opens it")
	}
	if _, err := s.fetched("../../../etc/passwd"); err == nil {
		t.Error("another file can be read")
	}
	// With the real way from a passphrase to the key.
	a := About{Server: "attic", Salt: make([]byte, 16), Nonce: make([]byte, 24)}
	c, err := sealWith(stretch("a long passphrase", a.Salt), a, []byte("data"))
	if err != nil {
		t.Fatal(err)
	}
	if _, d, err := unseal("a long passphrase", c); err != nil || string(d) != "data" {
		t.Error(string(d), err)
	}
}

func TestDifferences(t *testing.T) {
	s, _ := confServer(t, map[string]string{"users.toml": "[[user]]\nname=\"anna\"\n[[user]]\nname=\"ben\"\n", "shares/Films.toml": "x", "network.toml": "a", "themes.toml": "t"})
	d, _ := confServer(t, map[string]string{"users.toml": "[[user]]\nname=\"anna\"\n", "shares/Films.toml": "x", "shares/Music.toml": "x", "network.toml": "b", "themes.toml": "t"})
	got := strings.Join(s.differences(d.Config), "|")
	if got != "1 user would be missing: ben|1 share with settings more than now: Music|Other settings: Network" {
		t.Error(got)
	}
}

// Sign-ins are on the stick, but never in a backup of the settings.
func TestBackupWithoutSessions(t *testing.T) {
	s, _ := confServer(t, map[string]string{"users.toml": "x", access.SessionsFile: `[{"Hash":"h"}]`})
	b, _, err := s.plainConfig()
	if err != nil || !strings.Contains(string(b), "users.toml") || strings.Contains(string(b), access.SessionsFile) {
		t.Error("the sessions are in the backup", err)
	}
}
