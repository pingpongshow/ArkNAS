package vm

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"

	"github.com/BurntSushi/toml"
)

// systemPool is the pool of the system folder, or "" if it isn't known.
func (m *Manager) systemPool() string {
	if m.System == nil {
		return ""
	}
	p, ok := strings.CutPrefix(m.System(), mntDir+"/")
	if !ok {
		return ""
	}
	if p, ok = strings.CutSuffix(p, "/system"); !ok || p == "user" || !pools.MatchString(p) {
		return ""
	}
	return p
}

func isDir(p string) bool {
	st, err := os.Lstat(p)
	return err == nil && st.IsDir()
}

// toSystem takes the machines' firmware settings to the system folder, when it's on another
// pool or they are where an earlier version kept them. That waits until no machine runs, and
// no state of one is kept to go on later, because those name the files.
func (m *Manager) toSystem(s Service, up bool) (Service, bool, error) {
	to := m.systemPool()
	if to == "" || s.Pool == "" {
		return s, up, nil
	}
	dst, src := Home(to), ""
	if !isDir(dst) {
		for _, d := range []string{OldHome(s.Pool), Home(s.Pool), OldHome(to)} {
			if d != dst && isDir(d) {
				src = d
				break
			}
		}
	}
	if src != "" {
		if why := m.unmovable(src, up); why != "" {
			m.mu.Lock()
			told := m.stayed == why
			m.stayed = why
			m.mu.Unlock()
			if !told {
				m.say("the machines' firmware settings go to the system folder on " + to + " " + why)
			}
			return s, up, nil // they stay where they are for now
		}
		if ok, _ := m.ready(src); !ok {
			return s, up, nil
		}
		if ok, _ := m.ready(mntDir + "/" + to); !ok {
			return s, up, nil
		}
		if up {
			if err := m.down(); err != nil {
				return s, up, err
			}
			up = false
		}
		if err := m.carry(src, dst); err != nil {
			m.say("the machines' firmware settings can't be moved to the system folder: " + err.Error())
			return s, up, nil
		}
		m.say("the machines' firmware settings are now in the system folder on " + to)
	}
	if s.Pool != to {
		if up { // libvirt knows the security chips at the old place
			if err := m.down(); err != nil {
				return s, up, err
			}
			up = false
		}
		s.Pool = to
		b, err := toml.Marshal(s)
		if err == nil {
			err = m.store(m.file(), b)
		}
		if err != nil {
			return s, up, err
		}
		m.mu.Lock()
		m.set = s
		m.mu.Unlock()
	}
	return s, up, nil
}

// unmovable says why the files can't be moved now, or "".
func (m *Manager) unmovable(src string, up bool) string {
	if l, _ := filepath.Glob(filepath.Join(src, "save", "*.state")); len(l) > 0 {
		return "once the machines that were saved at the last shutdown run again and are switched off"
	}
	if !up {
		return ""
	}
	ds, err := m.Engine.List()
	if err != nil {
		return "once libvirt answers"
	}
	for _, d := range ds {
		if d.State != "stopped" {
			return "once no machine runs"
		}
	}
	return ""
}

// diskCopy is a copy of a disk in a snapshot. It stays with the disk, where its path names it.
var diskCopy = regexp.MustCompile(`^disk[0-9]+\.img$`)

// carry copies the folder, except copies of disks, names the new place in the machines'
// descriptions and snapshots, and then deletes what it copied. libvirt must not run.
func (m *Manager) carry(src, dst string) error {
	part := dst + ".part"
	os.RemoveAll(part)
	var took []string
	err := filepath.WalkDir(src, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		to := filepath.Join(part, rel)
		if !e.IsDir() && diskCopy.MatchString(e.Name()) {
			return nil
		}
		st, err := os.Lstat(p)
		if err != nil {
			return err
		}
		switch {
		case e.IsDir():
			if err := os.MkdirAll(to, 0o700); err != nil {
				return err
			}
		case st.Mode()&fs.ModeSymlink != 0:
			l, err := os.Readlink(p)
			if err == nil {
				err = os.Symlink(l, to)
			}
			if err != nil {
				return err
			}
		case st.Mode().IsRegular():
			b, err := os.ReadFile(p)
			if err == nil {
				err = os.WriteFile(to, b, 0o600)
			}
			if err != nil {
				return err
			}
		default:
			return nil // nothing else belongs there
		}
		if sys, ok := st.Sys().(*syscall.Stat_t); ok {
			os.Lchown(to, int(sys.Uid), int(sys.Gid))
		}
		if st.Mode()&fs.ModeSymlink == 0 {
			if err := os.Chmod(to, st.Mode().Perm()); err != nil {
				return err
			}
			os.Chtimes(to, st.ModTime(), st.ModTime())
		}
		if !e.IsDir() {
			took = append(took, p)
		}
		return nil
	})
	if err == nil {
		err = os.MkdirAll(filepath.Dir(dst), 0o755)
	}
	if err == nil {
		err = os.Rename(part, dst)
	}
	if err != nil {
		os.RemoveAll(part)
		return err
	}
	was, now := []byte(src+"/"), []byte(dst+"/")
	snaps, _ := filepath.Glob(filepath.Join(dst, "snapshots", "*", "*", "snapshot.json"))
	var bad []error
	for _, f := range snaps {
		if b, err := os.ReadFile(f); err == nil && bytes.Contains(b, was) {
			bad = append(bad, os.WriteFile(f, bytes.ReplaceAll(b, was, now), 0o600))
		}
	}
	m.mu.Lock()
	texts := map[string]string{}
	for id, t := range m.all {
		if strings.Contains(t, string(was)) {
			texts[id] = strings.ReplaceAll(t, string(was), string(now))
		}
	}
	m.mu.Unlock()
	for id, t := range texts {
		if err := m.store(m.textFile(id), []byte(t)); err != nil {
			bad = append(bad, err)
			continue
		}
		m.mu.Lock()
		m.all[id] = t
		m.mu.Unlock()
	}
	m.mu.Lock()
	m.again = true
	m.mu.Unlock()
	if err := errors.Join(bad...); err != nil {
		return err // the old files stay, in case
	}
	for _, f := range took {
		os.Remove(f)
	}
	var dirs []string
	filepath.WalkDir(src, func(p string, e fs.DirEntry, err error) error {
		if err == nil && e.IsDir() {
			dirs = append(dirs, p)
		}
		return nil
	})
	for _, d := range slices.Backward(dirs) {
		os.Remove(d) // only if it's empty: copies of disks stay
	}
	return nil
}
