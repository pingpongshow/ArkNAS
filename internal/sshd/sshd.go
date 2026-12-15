// Package sshd looks after the server's command line for other computers (SSH). It's off
// until somebody switches it on, or puts a public key on the boot stick, and it doesn't let
// anybody in with a password unless one was set for just this.
package sshd

import (
	"bytes"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode"

	"github.com/BurntSushi/toml"
	"golang.org/x/crypto/ssh"
)

// Settings are what people choose.
type Settings struct {
	On   bool `toml:"on" json:"on"`
	Port int  `toml:"port" json:"port"`
	// Password lets people in with one, and not only with a key.
	Password bool `toml:"password" json:"password"`
}

// Key is a public one. Whoever has its other half gets in.
type Key struct {
	Name  string `json:"name"`
	Kind  string `json:"kind"`  // such as "ssh-ed25519"
	Print string `json:"print"` // its fingerprint
}

// View is everything about it.
type View struct {
	Settings
	Keys []Key `json:"keys"`
	// Print is the fingerprint of the server's own key. Programs show it on the first visit.
	Print   string `json:"print,omitempty"`
	Running bool   `json:"running"`
	Why     string `json:"why,omitempty"`
}

// Host is the computer.
type Host interface {
	// Use makes SSH follow the settings. conf is for its program.
	Use(on bool, conf string) error
	Running() bool
	// Hash is how the system stores a password for root, and Root gives it one, or none.
	Hash(password string) (string, error)
	Root(hash string) error
	Free(port int) error
}

// Manager keeps the settings.
type Manager struct {
	File    string // "/etc/arknas/ssh.toml"
	Dir     string // "/etc/arknas/ssh", with the keys
	Host    Host
	Persist func() error
	// Taken says who else has a port, or nothing. It may be nil.
	Taken func(port int) string
	Log   func(string)

	mu  sync.Mutex
	s   Settings
	why string
}

func (m *Manager) keysFile() string { return filepath.Join(m.Dir, "authorized_keys") }
func (m *Manager) hashFile() string { return filepath.Join(m.Dir, "password") }

// parse reads a line of a file with keys.
func parse(line string) (k Key, ok bool) {
	p, name, _, _, err := ssh.ParseAuthorizedKey([]byte(line))
	if err != nil {
		return k, false
	}
	return Key{strings.TrimSpace(name), p.Type(), ssh.FingerprintSHA256(p)}, true
}

func (m *Manager) lines() []string {
	b, _ := os.ReadFile(m.keysFile())
	var out []string
	for l := range strings.Lines(string(b)) {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

func (m *Manager) keys() []Key {
	out := []Key{}
	for _, l := range m.lines() {
		if k, ok := parse(l); ok {
			out = append(out, k)
		}
	}
	return out
}

func (m *Manager) hash() string {
	b, _ := os.ReadFile(m.hashFile())
	return strings.TrimSpace(string(b))
}

// Load reads the settings. A server from before there were any uses SSH if it has a key.
func (m *Manager) Load() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.s = Settings{Port: 22, On: len(m.keys()) > 0}
	s := m.s
	_, err := toml.DecodeFile(m.File, &s)
	if err == nil {
		err = s.valid()
	}
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		m.why = "its settings can't be read, so the usual ones apply"
		return fmt.Errorf("the settings of SSH can't be used: %w", err)
	}
	s.Password = s.Password && m.hash() != ""
	m.s = s
	return nil
}

func (s Settings) valid() error {
	if s.Port < 1 || s.Port > 65535 {
		return errors.New("a port is a number from 1 to 65535")
	}
	return nil
}

// Conf is for OpenSSH's program. It's read before anything else, and the first word counts.
func (s Settings) Conf() string {
	pass, root := "no", "prohibit-password"
	if s.Password {
		pass, root = "yes", "yes"
	}
	return fmt.Sprintf("Port %d\nPasswordAuthentication %s\nPermitRootLogin %s\n", s.Port, pass, root)
}

// Start puts everything into effect when the server starts. file is the one with keys on the
// boot stick, or nothing. Whoever puts another one there has the stick in their hands, so its
// keys are added, and SSH is switched on. Each file counts once, or a key that was removed
// on the pages would come back at the next start.
func (m *Manager) Start(file string) (on bool, err error) {
	b, _ := os.ReadFile(file)
	sum := sha256.Sum256(b)
	mark, seen := hex.EncodeToString(sum[:]), filepath.Join(m.Dir, "taken")
	old, _ := os.ReadFile(seen)
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(bytes.TrimSpace(b)) > 0 && strings.TrimSpace(string(old)) != mark {
		l, n := m.lines(), 0
		for x := range strings.Lines(string(b)) {
			x = strings.TrimSpace(x)
			k, ok := parse(x)
			if !ok {
				continue
			}
			n++
			if !slices.ContainsFunc(m.keys(), func(h Key) bool { return h.Print == k.Print }) {
				l = append(l, x)
			}
		}
		if n == 0 {
			err = errors.New("the file authorized_keys on the boot stick has no public key")
		} else {
			s := m.s
			s.On = true
			err = errors.Join(m.save(s), put(m.keysFile(), strings.Join(l, "\n")+"\n"), put(seen, mark+"\n"))
			m.s.On = true
		}
	}
	return m.s.On, errors.Join(err, m.use())
}

func (m *Manager) save(s Settings) error {
	b, err := toml.Marshal(s)
	if err != nil {
		return err
	}
	return put(m.File, string(b))
}

func put(file, text string) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	os.Remove(file + ".new")
	if err := os.WriteFile(file+".new", []byte(text), 0o600); err != nil {
		return err
	}
	return os.Rename(file+".new", file)
}

func (m *Manager) use() error {
	h := ""
	if m.s.Password {
		h = m.hash()
	}
	err := m.Host.Root(h)
	if err == nil {
		err = m.Host.Use(m.s.On, m.s.Conf())
	}
	m.why = ""
	if err != nil {
		m.why = err.Error()
	}
	return err
}

// View describes it.
func (m *Manager) View() View {
	m.mu.Lock()
	defer m.mu.Unlock()
	v := View{Settings: m.s, Keys: m.keys(), Why: m.why, Running: m.Host.Running()}
	if b, err := os.ReadFile(filepath.Join(m.Dir, "ssh_host_ed25519_key.pub")); err == nil {
		k, _ := parse(string(b))
		v.Print = k.Print
	}
	return v
}

// Port is where it listens, or 0.
func (m *Manager) Port() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.s.On {
		return 0
	}
	return m.s.Port
}

// Password reports whether one is enough.
func (m *Manager) Password() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.s.Password
}

// Set changes the settings. password is a new one for root, or nothing if it stays.
func (m *Manager) Set(s Settings, password string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := s.valid(); err != nil {
		return err
	}
	if s.On && (s.Port != m.s.Port || !m.s.On) {
		if m.Taken != nil {
			if t := m.Taken(s.Port); t != "" {
				return fmt.Errorf("port %d belongs to %s", s.Port, t)
			}
		}
		if err := m.Host.Free(s.Port); err != nil && !(s.Port == m.s.Port && m.Host.Running()) {
			return fmt.Errorf("port %d can't be used: %w", s.Port, err)
		}
	}
	old := m.hash()
	h := old
	switch {
	case !s.Password:
		h = ""
	case password != "":
		if len(password) < 10 || len(password) > 500 || strings.ContainsFunc(password, unicode.IsControl) {
			return errors.New("a password has at least 10 characters")
		}
		var err error
		if h, err = m.Host.Hash(password); err != nil {
			return err
		}
	case h == "":
		return errors.New("set a password for this")
	}
	if s.On && !s.Password && len(m.keys()) == 0 {
		return errors.New("nobody could get in. Add a public key first, or allow a password")
	}
	before := m.s
	write := func(s Settings, h string) error {
		if h == "" {
			os.Remove(m.hashFile())
		} else if err := put(m.hashFile(), h+"\n"); err != nil {
			return err
		}
		if err := m.save(s); err != nil {
			return err
		}
		return m.Persist()
	}
	if err := write(s, h); err != nil {
		write(before, old)
		return err
	}
	m.s = s
	return m.use()
}

// Add lets somebody in with a key.
func (m *Manager) Add(line string) error {
	line = strings.TrimSpace(line)
	if strings.Contains(line, "PRIVATE KEY") {
		return errors.New("that's the private half of a key. Never give it to anybody, and make a new one now. The public half is in the file whose name ends with .pub")
	}
	p, name, opts, rest, err := ssh.ParseAuthorizedKey([]byte(line))
	if err != nil || len(bytes.TrimSpace(rest)) > 0 || strings.ContainsAny(line, "\r\n") {
		return errors.New("that isn't one public key. It's a single line that begins like ssh-ed25519 AAAA")
	}
	if len(opts) > 0 {
		return errors.New("leave out what stands before the key")
	}
	if strings.ContainsFunc(name, unicode.IsControl) || len(name) > 200 {
		return errors.New("the name behind the key is too long")
	}
	switch c, _ := p.(ssh.CryptoPublicKey); {
	case strings.Contains(p.Type(), "-cert-") || p.Type() == "ssh-dss":
		return fmt.Errorf("keys of the kind %s can't be used here. Make one with: ssh-keygen -t ed25519", p.Type())
	case c != nil:
		if k, ok := c.CryptoPublicKey().(*rsa.PublicKey); ok && k.N.BitLen() < 2048 {
			return errors.New("this key is too short to be safe. Make a new one with: ssh-keygen -t ed25519")
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if slices.ContainsFunc(m.keys(), func(k Key) bool { return k.Print == ssh.FingerprintSHA256(p) }) {
		return errors.New("this key is already there")
	}
	l := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(p)))
	if name != "" {
		l += " " + name
	}
	return m.write(append(m.lines(), l))
}

// Remove doesn't let somebody in any more.
func (m *Manager) Remove(print string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	l := m.lines()
	rest := slices.DeleteFunc(slices.Clone(l), func(x string) bool { k, ok := parse(x); return ok && k.Print == print })
	if len(rest) == len(l) {
		return errors.New("there is no such key")
	}
	if m.s.On && !m.s.Password && !slices.ContainsFunc(rest, func(x string) bool { _, ok := parse(x); return ok }) {
		return errors.New("this is the only way to get in. Switch SSH off first, or add another key")
	}
	return m.write(rest)
}

// write needs no restart: the file is read whenever somebody signs in.
func (m *Manager) write(l []string) error {
	old, had := os.ReadFile(m.keysFile())
	text := ""
	if len(l) > 0 {
		text = strings.Join(l, "\n") + "\n"
	}
	if err := put(m.keysFile(), text); err != nil {
		return err
	}
	err := m.Persist()
	if err != nil && had == nil {
		put(m.keysFile(), string(old))
	}
	return err
}
