package backup

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Keys and passwords are in files that only root can read, in a folder for each destination.

func (m *Manager) secret(place, name string) string {
	b, _ := os.ReadFile(filepath.Join(m.Secrets, place, name))
	return string(b)
}

func (m *Manager) setSecret(place, name, value string) error {
	dir := filepath.Join(m.Secrets, place)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f := filepath.Join(dir, name)
	if err := errors.Join(os.WriteFile(f+".new", []byte(value), 0o600), os.Rename(f+".new", f)); err != nil {
		return err
	}
	return m.Persist()
}

func (m *Manager) hasSecret(place string) bool {
	es, _ := os.ReadDir(filepath.Join(m.Secrets, place))
	return len(es) > 0
}

// newKey makes one that can be typed: eight groups without letters that look alike.
func newKey() string {
	const of = "abcdefghjkmnpqrstuvwxyz23456789"
	var out []string
	for range 8 {
		b := make([]byte, 0, 4)
		for len(b) < 4 {
			var r [1]byte
			rand.Read(r[:])
			if int(r[0]) < 256/len(of)*len(of) { // each letter is as likely as the others
				b = append(b, of[int(r[0])%len(of)])
			}
		}
		out = append(out, string(b))
	}
	return strings.Join(out, "-")
}

const drives = "drives" // the folder with the keys of drives

func driveFile(serial string) string { return fmt.Sprintf("%x", serial) }

func (m *Manager) driveKey(serial string) string { return m.secret(drives, driveFile(serial)) }

// Prepared is what came of preparing a drive. The key is shown once, so that it can be saved.
type Prepared struct {
	Drive Drive  `json:"drive"`
	Key   string `json:"key,omitempty"`
}

// Prepare erases a drive for backups.
func (m *Manager) Prepare(serial, model, label string, encrypt bool) (*Prepared, error) {
	ds, err := m.Host.Plugged()
	if err != nil {
		return nil, err
	}
	out := &Prepared{}
	for _, d := range ds {
		if d.Serial == serial {
			out.Drive = Drive{Serial: serial, Name: label, Bytes: d.Bytes, Locked: encrypt}
		}
	}
	if out.Drive.Serial == "" {
		return nil, errors.New("this drive isn't connected")
	}
	m.mu.Lock()
	busy := m.using[serial] > 0
	for _, p := range m.set.Places {
		for _, d := range p.Drives {
			if d.Serial == serial {
				busy = true
			}
		}
	}
	m.mu.Unlock()
	if busy {
		return nil, errors.New("this drive is already part of a destination. Remove it there first")
	}
	old := m.driveKey(serial)
	if encrypt {
		// The key is safe before anything is locked with it.
		out.Key = newKey()
		if err := m.setSecret(drives, driveFile(serial), out.Key); err != nil {
			return nil, err
		}
	}
	if err := m.Host.Prepare(serial, model, label, out.Key); err != nil {
		if old != "" {
			return nil, errors.Join(err, m.setSecret(drives, driveFile(serial), old))
		}
		return nil, err
	}
	if !encrypt {
		os.Remove(filepath.Join(m.Secrets, drives, driveFile(serial)))
	}
	return out, nil
}

// Key shows the key of a destination again, so that it can be saved somewhere else.
func (m *Manager) Key(place string) (map[string]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.set.place(place)
	if p == nil {
		return nil, errors.New("this destination isn't there any more")
	}
	out := map[string]string{}
	for _, d := range p.Drives {
		if k := m.driveKey(d.Serial); k != "" {
			out[d.Name] = k
		}
	}
	if k := m.secret(p.ID, "key"); k != "" {
		out[p.Name] = k
	}
	if len(out) == 0 {
		return nil, errors.New("this destination isn't encrypted")
	}
	return out, nil
}

// GiveKey is for an encrypted drive that another server, or this one before, has prepared.
func (m *Manager) GiveKey(serial, key string) error {
	key = strings.TrimSpace(key)
	if key == "" {
		return errors.New("type the key of the drive")
	}
	was := m.driveKey(serial)
	dir, mine, err := m.Host.Open(serial, key)
	if err != nil {
		return err
	}
	_ = dir
	if mine {
		m.Host.Close(serial)
	}
	if was == key {
		return nil
	}
	return m.setSecret(drives, driveFile(serial), key)
}
