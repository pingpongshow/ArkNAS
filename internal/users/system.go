package users

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// System writes the people into the system's own lists, so that files show their names and
// Samba can act for them. Nobody can sign in that way.
type System struct{ Etc string } // "/etc"

// Logins chooses the name each person has in the system. A name such as "backup" belongs to
// the system already, and then the person gets another one there.
func Logins(as []Account, taken map[string]bool) []Account {
	out := append([]Account{}, as...)
	mine := map[string]bool{}
	for _, a := range as {
		mine[a.Name] = true
	}
	for i := range out {
		out[i].Login = out[i].Name
		for taken[out[i].Login] || out[i].Login != out[i].Name && mine[out[i].Login] {
			out[i].Login = "u-" + out[i].Login
		}
	}
	return out
}

// ours reports whether a line of passwd is one that this program wrote.
func ours(f []string) bool {
	n, err := strconv.Atoi(f[2])
	return err == nil && (n == Guest || n >= First && n <= Last)
}

// Taken are the names of the system's own accounts.
func (s System) Taken() (map[string]bool, error) {
	b, err := os.ReadFile(filepath.Join(s.Etc, "passwd"))
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Split(l, ":"); len(f) >= 7 && !ours(f) {
			out[f[0]] = true
		}
	}
	return out, nil
}

// Write replaces our lines in the list, and leaves all others.
func (s System) Write(as []Account) error {
	file := filepath.Join(s.Etc, "passwd")
	old, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	var b strings.Builder
	for _, l := range strings.Split(strings.TrimRight(string(old), "\n"), "\n") {
		if f := strings.Split(l, ":"); len(f) >= 7 && ours(f) {
			continue
		}
		b.WriteString(l + "\n")
	}
	// The star means that no password ever fits.
	line := func(login string, n int, comment string) {
		fmt.Fprintf(&b, "%s:*:%d:%d:%s:/nonexistent:/usr/sbin/nologin\n", login, n, Group, comment)
	}
	line(Nobody, Guest, "Files of nobody in particular")
	for _, a := range as {
		line(a.Login, a.Number, a.Comment)
	}
	if b.String() == string(old) {
		return nil
	}
	tmp := file + ".arknas"
	if err := os.WriteFile(tmp, []byte(b.String()), 0o644); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o644); err != nil { // whatever the mask was
		return err
	}
	return os.Rename(tmp, file)
}
