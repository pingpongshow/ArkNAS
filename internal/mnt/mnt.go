// Package mnt tells what is mounted, and who uses it.
package mnt

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Table returns what is mounted where.
func Table() map[string]string {
	b, _ := os.ReadFile("/proc/self/mounts")
	m := map[string]string{}
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) > 1 {
			m[f[1]] = f[0]
		}
	}
	return m
}

// Where says at which place a filesystem is mounted, or "". If there are several, it's the
// newest one.
func Where(source string) (at string) {
	b, _ := os.ReadFile("/proc/self/mounts")
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) > 1 && Plain(f[0]) == source {
			at = Plain(f[1])
		}
	}
	return at
}

// Plain reads the spelling of names in the table.
func Plain(s string) string {
	return strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`).Replace(s)
}

// ReadOnly reports whether what is mounted at a place can't be written. A filesystem
// does that to itself after an error.
func ReadOnly(dir string) (ro bool) {
	b, _ := os.ReadFile("/proc/self/mounts")
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) > 3 && f[1] == dir {
			ro = slices.Contains(strings.Split(f[3], ","), "ro")
		}
	}
	return ro
}

// Users lists the programs that have something open below a folder, and other
// filesystems mounted there.
func Users(dir string) (out []string) {
	under := func(p string) bool { return p == dir || strings.HasPrefix(p, dir+"/") }
	t := Table()
	own := t[dir] + "/" // the datasets of a ZFS pool belong to it
	for at, from := range t {
		if at != dir && under(at) && (strings.HasPrefix(own, "/") || !strings.HasPrefix(strings.Replace(from, "@", "/", 1), own)) {
			out = append(out, "the filesystem at "+at)
		}
	}
	procs, _ := filepath.Glob("/proc/[0-9]*")
	for _, p := range procs {
		links, _ := filepath.Glob(p + "/fd/*")
		for _, l := range append(links, p+"/cwd", p+"/root", p+"/exe") {
			if t, err := os.Readlink(l); err == nil && under(t) {
				name, _ := os.ReadFile(p + "/comm")
				if user := filepath.Join(filepath.Dir(dir), "user"); strings.TrimSpace(string(name)) == "mergerfs" && dir != user {
					// Someone uses it through the shares.
					if who := Users(user); len(who) > 0 {
						out = append(out, who...)
						break
					}
				}
				out = append(out, fmt.Sprintf("%s (process %s)", strings.TrimSpace(string(name)), filepath.Base(p)))
				break
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// Holder returns where the filesystem that a path is on is mounted, and the path without
// links. The first is "" if the path is only a place in the folder dir itself.
func Holder(dir, path string) (at, real string) {
	real = resolve(path)
	for a := range Table() {
		if strings.HasPrefix(a, dir+"/") && (real == a || strings.HasPrefix(real, a+"/")) && len(a) > len(at) {
			at = a
		}
	}
	return at, real
}

// resolve follows links as far as the path exists.
func resolve(path string) string {
	path = filepath.Clean(path)
	rest := ""
	for p := path; ; {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			return filepath.Join(r, rest)
		}
		d := filepath.Dir(p)
		if d == p {
			return path
		}
		rest, p = filepath.Join(filepath.Base(p), rest), d
	}
}

// Types returns the filesystem of each place: what kind it is, and where it comes from. Where
// several are mounted at one place, it's the newest one.
func Types() map[string][2]string {
	b, _ := os.ReadFile("/proc/self/mounts")
	m := map[string][2]string{}
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) > 2 {
			m[Plain(f[1])] = [2]string{f[2], Plain(f[0])}
		}
	}
	return m
}
