package manage

import (
	"arrayinspect/internal/outgoing"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"arrayinspect/internal/users"
)

// A backup says who gets power over the server by it.
func TestHolds(t *testing.T) {
	dir := t.TempDir()
	if _, err := power(dir); err == nil {
		t.Error("nobody could sign in")
	}
	m := &users.Manager{Dir: dir}
	if err := m.Load(); err != nil {
		t.Fatal(err)
	}
	if err := m.Set("eve", users.Change{Role: users.Admin, Password: "long enough"}); err != nil {
		t.Fatal(err)
	}
	for f, s := range map[string]string{"ssh/authorized_keys": "ssh-ed25519 AAAA eve@x\n", "smb-extra.conf": "root preexec = x", "access.toml": "schema = 1\n[[token]]\nname = \"bot\"\n",
		"docker/apps/box.toml": "name = \"box\"\nimage = \"x\"\nnetwork = \"bridge\"\nrestart = \"never\"\nprivileged = true\noptions = \"--pid host\"\n", "docker/stacks/grp/compose.yaml": "services: {}"} {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, f)), 0o700)
		os.WriteFile(filepath.Join(dir, f), []byte(s), 0o600)
	}
	l, err := power(dir)
	if err != nil {
		t.Fatal(err)
	}
	all := strings.Join(l, "\n")
	for _, w := range []string{"eve", "bot", "eve@x", "Windows shares", "box: ", "grp"} {
		if !strings.Contains(all, w) {
			t.Errorf("%q is missing in\n%s", w, all)
		}
	}
}

func TestOutside(t *testing.T) {
	for _, a := range []string{"127.0.0.1:1", "192.168.1.1:80", "[::1]:1", "169.254.169.254:80", "100.64.0.1:80", "[fe80::1]:80"} {
		if _, err := (&Server{Outgoing: &outgoing.Manager{}}).outside().Get("http://" + a); err == nil || !strings.Contains(err.Error(), "on the internet") {
			t.Error(a, err)
		}
	}
}
