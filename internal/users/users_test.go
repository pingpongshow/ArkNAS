package users

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func set(m *Manager, name, comment, password string) error {
	return m.Set(name, Change{Comment: &comment, Password: password})
}

func TestLeast(t *testing.T) {
	m := &Manager{Dir: t.TempDir()}
	must(t, m.Load())
	if m.Least() != 8 || m.SetLeast(3) == nil || m.SetLeast(65) == nil {
		t.Fatal(m.Least())
	}
	must(t, m.SetLeast(12))
	if m.Set("anna", Change{Role: "admin", Password: "eleven char"}) == nil {
		t.Error("11 characters are taken")
	}
	must(t, m.Set("anna", Change{Role: "admin", Password: "twelve chars"}))
	n := &Manager{Dir: m.Dir}
	must(t, n.Load())
	if n.Least() != 12 {
		t.Error("not kept", n.Least())
	}
	must(t, n.SetLeast(8))
	if b, _ := os.ReadFile(filepath.Join(m.Dir, "users.toml")); strings.Contains(string(b), "least_password") {
		t.Error("the usual number is written down", string(b))
	}
}

func TestRoles(t *testing.T) {
	m := &Manager{Dir: t.TempDir()}
	must(t, m.Load())
	yes := true
	set := func(name string, c Change) bool { return m.Set(name, c) == nil }
	if set("anna", Change{Role: "admin"}) || set("anna", Change{Role: "admin", Password: "7 chars"}) || set("anna", Change{Role: "king", Password: "long enough"}) {
		t.Error("an administrator without a good password")
	}
	if !set("anna", Change{Role: "admin", Password: "long enough"}) {
		t.Fatal()
	}
	u, s1, _ := m.Person("anna")
	if u != (User{"anna", 1000, "", "admin", true, false}) || m.Accounts()[0].Hash != "" {
		t.Error("the hash for Windows is kept although nobody asked for it: ", u)
	}
	if set("anna", Change{Role: "viewer"}) || m.Remove("anna") == nil || set("anna", Change{Shares: &yes}) {
		t.Error("the last administrator can go, or an impossible wish is accepted")
	}
	if !set("anna", Change{Shares: &yes, Password: "long enough"}) || !set("anna", Change{Password: "another one"}) || m.Accounts()[0].Hash != NT("another one") {
		t.Error("shares")
	}
	if _, s2, _ := m.Person("anna"); s1 == s2 {
		t.Error("the stamp stays")
	}
	if !set("ben", Change{Password: "x"}) || m.Accounts()[1].Hash == "" || set("ben", Change{Role: "admin"}) || !set("ben", Change{Role: "admin", Password: "long enough"}) || !set("anna", Change{Role: "share"}) {
		t.Error("ben")
	}
	n := &Manager{Dir: m.Dir}
	must(t, n.Load())
	if l := n.List(); l[0].Role != "share" || l[1].Role != "admin" || !n.Check("ben", "long enough") {
		t.Error(l)
	}
}

func TestPeople(t *testing.T) {
	dir := t.TempDir()
	var fail error
	m := &Manager{Dir: dir, Persist: func() error { return fail }}
	must(t, m.Load())
	if NT("password") != "8846F7EAEE8FB117AD06BDD830B7586C" { // a well-known example
		t.Error(NT("password"))
	}
	must(t, set(m, "anna", "Anna", "secret ü"))
	must(t, set(m, "ben", "", ""))
	if !m.Check("anna", "secret ü") || m.Check("anna", "secret") || m.Check("ben", "") || m.Check("carl", "") {
		t.Error("passwords")
	}
	must(t, set(m, "anna", "Anna B.", "")) // the password stays
	fail = errors.New("the stick is full")
	if set(m, "carl", "", "x") == nil || m.Has("carl") || m.Remove("anna") == nil || !m.Check("anna", "secret ü") {
		t.Error("a change that wasn't saved is there")
	}
	fail = nil
	must(t, m.Remove("ben"))
	must(t, set(m, "dora", "", "x"))
	for _, n := range []string{"root", "Anna", "a b", "", "nobody", "shared", "x:y", "-x", strings.Repeat("a", 33)} {
		if set(m, n, "", "x") == nil {
			t.Errorf("%q is accepted", n)
		}
	}
	m = &Manager{Dir: dir}
	must(t, m.Load())
	if l := m.List(); len(l) != 2 || l[0] != (User{"anna", 1000, "Anna B.", "share", true, true}) || l[1] != (User{"dora", 1002, "", "share", true, true}) || !m.Check("anna", "secret ü") {
		t.Error(l) // and nobody gets the number of someone who left
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "users.toml")); strings.Contains(string(b), "argon") || strings.Contains(string(b), NT("x")) {
		t.Error("hashes are in the wrong file")
	}
	if s, _ := os.Stat(filepath.Join(dir, "passwords.toml")); s.Mode().Perm() != 0o600 {
		t.Error(s.Mode())
	}
}

func TestFromUnraid(t *testing.T) {
	dir := t.TempDir()
	put := func(n, s string) { must(t, os.WriteFile(filepath.Join(dir, n), []byte(s), 0o600)) }
	if _, err := FromUnraid(dir); err == nil {
		t.Error("no users, and no mistake")
	}
	h := NT("old password")
	put("passwd", "root:x:0:0:Console:/root:/bin/bash\nnobody:x:99:100:nobody:/:/bin/false\nanna:x:1000:100:Anna:/:/bin/false\nBen:x:1001:100::/:/bin/false\ncarl:x:1002:100:,,,:/:/bin/false\ndora:x:1003:100:a:/:/bin/false\n")
	put("smbpasswd", "root:0:X:"+h+":[U          ]:LCT-5F:\nanna:1000:XXXX:"+strings.ToLower(h)+":[U          ]:LCT-5F000000:\ncarl:1002:XXXX:"+h+":[DU         ]:LCT-5F000000:\n")
	o, err := FromUnraid(dir)
	must(t, err)
	if len(o.Users) != 3 || o.Users[0] != (User{"anna", 1000, "Anna", "share", true, true}) || o.Users[1].Password || o.Users[1].Comment != "" || len(o.Notes) != 3 || !strings.HasPrefix(o.Notes[0], "Ben: left out") {
		t.Errorf("%+v", o)
	}
	m := &Manager{Dir: t.TempDir()}
	must(t, m.Load())
	for _, n := range []string{"x0", "x1", "x2", "dora"} {
		must(t, set(m, n, "", "x"))
	}
	must(t, m.Remove("x0"))
	notes, err := m.Import(o)
	must(t, err)
	if len(notes) != 2 || !strings.HasPrefix(notes[0], "carl: left out") || !strings.HasPrefix(notes[1], "dora: is a user") || !m.Check("anna", "old password") || m.next != 1004 {
		t.Error(notes, m.next)
	}
}

func TestSystem(t *testing.T) {
	s := System{t.TempDir()}
	f := filepath.Join(s.Etc, "passwd")
	old := "root:x:0:0:root:/root:/bin/bash\nbackup:x:34:34:backup:/var/backups:/usr/sbin/nologin\nnobody:x:65534:65534:nobody:/nonexistent:/usr/sbin/nologin\n"
	must(t, os.WriteFile(f, []byte(old), 0o644))
	as := []Account{{User: User{Name: "backup", Number: 1000}}, {User: User{Name: "anna", Number: 1001, Comment: "Anna"}}, {User: User{Name: "u-backup", Number: 1002}}}
	for range 2 {
		taken, err := s.Taken()
		must(t, err)
		l := Logins(as, taken)
		if got := []string{l[0].Login, l[1].Login, l[2].Login}; !slices.Equal(got, []string{"u-u-backup", "anna", "u-backup"}) {
			t.Error(got)
		}
		must(t, s.Write(l))
		b, _ := os.ReadFile(f)
		if string(b) != old+"shared:*:99:100:Files of nobody in particular:/nonexistent:/usr/sbin/nologin\nu-u-backup:*:1000:100::/nonexistent:/usr/sbin/nologin\nanna:*:1001:100:Anna:/nonexistent:/usr/sbin/nologin\nu-backup:*:1002:100::/nonexistent:/usr/sbin/nologin\n" {
			t.Error(string(b))
		}
	}
}
