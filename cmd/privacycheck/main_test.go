package main

import "testing"

// The samples are joined at run time so that this file passes the check itself.
func TestRules(t *testing.T) {
	for name, s := range map[string]string{
		"address": "ssh root@" + "192.168" + ".1.20",
		"email":   "someone" + "@" + "example.com",
		"mac":     "aa:bb:cc" + ":dd:ee:ff",
		"wwn":     "0x5000c500" + "a1b2c3d4",
		"stick":   "0781-5583" + "-8355-0123456789AB",
		"hash":    "$6$" + "abcdefgh$abcdefghijklmnopqrstuvwxyz",
		"home":    "/Users/" + "someone/file",
		"token":   "ghp_" + "abcdefghijklmnopqrstuvwxyz0123456789",
		"listed":  "my Tower" + "Name is here",
	} {
		c := &checker{terms: [][]byte{[]byte("towername")}}
		c.scan("sample", []byte(s))
		if c.hits == 0 {
			t.Errorf("%s was not found", name)
		}
	}
	c := &checker{}
	c.scan("sample", []byte("Version 2.9.40 of the driver, 4096 bytes, 2026-12-12"))
	if c.hits != 0 {
		t.Error("ordinary text was flagged")
	}
	for f, want := range map[string]bool{"a/super.dat": true, "config/shadow": true, "private/x.txt": true, "Pro.key": true, "internal/superblock/superblock.go": false} {
		if banned.MatchString(f) != want {
			t.Errorf("%s: banned = %v", f, !want)
		}
	}
}

func TestPlanningMaterial(t *testing.T) {
	for f, want := range map[string]bool{
		"PLAN.md": true, "docs/plan-old.md": true, "docs/planning/a.txt": true, "reference/x.txt": true,
		"a/screenshots/b.txt": true, "README.md": false, "internal/plane.go": false, "usr/share/preferences": false,
	} {
		if planning.MatchString(f) != want {
			t.Errorf("%s: planning = %v", f, !want)
		}
	}
	for f, want := range map[string]bool{"x/Main.pdf": true, "a.PNG": true, "a.go": false} {
		if media.MatchString(f) != want {
			t.Errorf("%s: media = %v", f, !want)
		}
	}
	c := &checker{}
	c.scan("notes.md", []byte("title\n<!-- INTERNAL-PLANNING-"+"DO-NOT-PUBLISH -->\n"))
	if c.hits != 1 {
		t.Error("a renamed copy of the plan was not noticed")
	}
}

func TestAddressesMatchWhole(t *testing.T) {
	for text, want := range map[string]int{"a 192.0.2.20 b": -1, "192.0.2.20 192.0.2.2": 11, "x192.0.2.2.": 1, "1192.0.2.2": -1} {
		if got := find([]byte(text), []byte("192.0.2.2")); got != want {
			t.Errorf("%q: found at %d, want %d", text, got, want)
		}
	}
}

func TestAllowedInHistory(t *testing.T) {
	c := &checker{allow: map[string]bool{"box" + "@example.org": true}}
	at := "@example.org" // put together here, so that this file has no address of its own
	c.scan("(Git history)", []byte("+box"+at+" -box"+at))
	if c.hits != 0 {
		t.Errorf("an allowed address in a diff line was found %d times", c.hits)
	}
	c.scan("(Git history)", []byte("+other"+at))
	if c.hits != 1 {
		t.Errorf("found %d, want 1", c.hits)
	}
}
