package plugin

import (
	"strings"
	"testing"
)

const usual = `schema = 1
id = "x"
name = "X"
version = "1"
author = "A"
about = "B"
image = "a/b:1"
`

func TestParse(t *testing.T) {
	ok := func(more string) Manifest {
		t.Helper()
		x, err := Parse(usual + more)
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	plain, grave := ok("").Wants()
	if plain[0] != "It needs nothing" || grave != nil {
		t.Error(plain, grave)
	}
	_, grave = ok("[needs]\napi = [\"docker:change\", \"storage:read\"]\nhost = \"it loads a driver\"").Wants()
	if len(grave) != 2 || !strings.Contains(grave[0], "full control") {
		t.Error(grave)
	}
	for _, bad := range []string{"later = 1", "page = 80", "[needs]\napi = [\"users:change\"]", "[needs]\napi = [\"all:change\"]", "[needs]\nsecret = true",
		"[[needs.folders]]\ninside = \"/run/arknas\"\nwhy = \"because\"", "[[needs.folders]]\ninside = \"/a/../b\"\nwhy = \"because\"", "[[needs.folders]]\ninside = \"/a\"\nwhy = \"\"",
		"[[needs.devices]]\npath = \"/dev/../etc\"\nwhy = \"because\"", "[[settings]]\nkey = \"ARKNAS_API\"\ntitle = \"x\"", "[[settings]]\nkey = \"lower\"\ntitle = \"x\"",
		"[[settings]]\nkey = \"N\"\ntitle = \"x\"\nkind = \"number\"\nusual = \"many\"", "home = \"http://a\"", "memory_mb = 1"} {
		if _, err := Parse(usual + bad); err == nil {
			t.Error("taken:", bad)
		}
	}
	// What a newer version may do without being asked about.
	old := ok("[needs]\nkeep = true")
	for more, want := range map[string]bool{"": false, "[needs]\nkeep = true": false, "[needs]\nkeep = true\nnetwork = true": true, "[needs]\napi = [\"system:read\"]": true} {
		if ok(more).more(old) != want {
			t.Error(more, !want)
		}
	}
	n := old
	n.Image = "a/b:2"
	if n.more(old) {
		t.Error("another version of its image")
	}
	if n.Image = "evil/b:2"; !n.more(old) {
		t.Error("another image")
	}
	if repository("host:5000/a/b:1@sha256:00") != "host:5000/a/b" || repository("host:5000/a") != "host:5000/a" {
		t.Error("repository")
	}
}
