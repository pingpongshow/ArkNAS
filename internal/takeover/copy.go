// Package takeover reads what an Unraid system has set up: its boot stick, and the images in
// which it keeps its containers and machines. It changes nothing there. Everything is read
// from a copy, or through a mount that can't write.
package takeover

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// What is copied from a stick's config folder. Licence keys, SSH keys, certificates, VPN keys
// and the passwords of Unraid's own pages stay where they are.
var wanted = []string{
	"*.cfg", "super.dat", "passwd", "smbpasswd", "go", "stop", "smb-extra.conf",
	"shares/*.cfg", "pools/*.cfg", "modprobe.d/*.conf", "wireguard/*.cfg",
	"plugins/*.plg", "plugins/dynamix/users/*.png",
	"plugins/dockerMan/templates-user/*.xml", "plugins/dynamix/dynamix.cfg", "plugins/dynamix/mover.cron",
	"plugins/dynamix.apcupsd/dynamix.apcupsd.cfg",
	"plugins/compose.manager/projects/*/*", "plugins/user.scripts/schedule.json", "plugins/user.scripts/customSchedule.cron",
	"plugins/user.scripts/scripts/*/*",
	"plugins/unraid.backup/config.json", "plugins/unraid.backup/state.json", "plugins/*/sanoid.conf",
}

// These are only looked for.
var noted = []string{"wireguard/*.conf", "ssl/certs/*.pem", "ssh/root/authorized_keys", "shadow"}

const (
	mostFile  = 4 << 20
	mostAll   = 64 << 20
	mostFiles = 5000
)

// Root finds the folder with Unraid's settings in a stick or a copy of one.
func Root(dir string) (string, error) {
	for _, d := range []string{filepath.Join(dir, "config"), dir} {
		for _, f := range []string{"super.dat", "ident.cfg", "disk.cfg"} {
			if _, err := os.Stat(filepath.Join(d, f)); err == nil {
				return d, nil
			}
		}
	}
	return "", errors.New("there are no settings of an Unraid system")
}

// Copy takes the settings that are needed. What is left out, although it was wanted, is in
// the answer. Links aren't followed.
func Copy(from, to string) (left []string, err error) {
	src, err := Root(from)
	if err != nil {
		return nil, err
	}
	dst := filepath.Join(to, "config")
	if err := os.MkdirAll(dst, 0o700); err != nil {
		return nil, err
	}
	for _, f := range []string{"changes.txt"} { // it names the version
		take(filepath.Join(src, "..", f), filepath.Join(to, f), mostFile)
	}
	var sum int64
	n := 0
	for _, w := range wanted {
		fs, _ := filepath.Glob(filepath.Join(src, w))
		for _, f := range fs {
			rel, _ := filepath.Rel(src, f)
			if strings.HasPrefix(path.Base(rel), "._") || path.Base(rel) == ".DS_Store" { // left by a Mac
				continue
			}
			s, err := os.Lstat(f)
			if err != nil || s.IsDir() {
				continue
			}
			if strings.HasSuffix(rel, ".plg") { // only its name counts
				if err := put(filepath.Join(dst, rel), nil); err != nil {
					return left, err
				}
				continue
			}
			if n++; s.Size() > mostFile || sum+s.Size() > mostAll || n > mostFiles || !s.Mode().IsRegular() {
				left = append(left, rel)
				continue
			}
			sum += s.Size()
			if err := take(f, filepath.Join(dst, rel), mostFile); err != nil {
				return left, fmt.Errorf("%s can't be read: %w", rel, err)
			}
		}
	}
	for _, w := range noted {
		fs, _ := filepath.Glob(filepath.Join(src, w))
		for _, f := range fs {
			rel, _ := filepath.Rel(src, f)
			if s, err := os.Lstat(f); err == nil && s.Size() > 0 {
				if err := put(filepath.Join(dst, rel), nil); err != nil {
					return left, err
				}
			}
		}
	}
	return left, nil
}

// Tunnel is a VPN that Unraid had. It holds keys, so it's only read when somebody wants to
// take it over, and kept nowhere.
type Tunnel struct {
	File, Settings string
	Theirs         []string // what its devices were given
}

// VPN reads Unraid's first tunnel from a stick or a copy of one.
func VPN(from string) (t Tunnel, err error) {
	src, err := Root(from)
	if err != nil {
		return t, err
	}
	b, err := read(filepath.Join(src, "wireguard", "wg0.conf"), 1<<20)
	if err != nil {
		return t, fmt.Errorf("the VPN can't be read: %w", err)
	}
	t.File = string(b)
	b, _ = read(filepath.Join(src, "wireguard", "wg0.cfg"), 1<<20)
	t.Settings = string(b)
	fs, _ := filepath.Glob(filepath.Join(src, "wireguard", "peers", "*.conf"))
	for _, f := range fs[:min(len(fs), 1000)] {
		if b, err := read(f, 1<<16); err == nil {
			t.Theirs = append(t.Theirs, string(b))
		}
	}
	return t, nil
}

func put(to string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		return err
	}
	return os.WriteFile(to, b, 0o600)
}

func take(from, to string, most int64) error {
	b, err := read(from, most)
	if err != nil {
		return err
	}
	return put(to, b)
}

// read reads a file that isn't too large, and nothing that isn't a file.
func read(file string, most int64) ([]byte, error) {
	s, err := os.Lstat(file)
	if err != nil {
		return nil, err
	}
	if !s.Mode().IsRegular() {
		return nil, &fs.PathError{Op: "read", Path: file, Err: errors.New("it isn't a file")}
	}
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, most+1))
	if err == nil && int64(len(b)) > most {
		err = &fs.PathError{Op: "read", Path: file, Err: errors.New("it's too large")}
	}
	return b, err
}
