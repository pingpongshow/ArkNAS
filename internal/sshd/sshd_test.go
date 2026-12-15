package sshd

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

type host struct {
	on         bool
	conf, root string
	busy       int
}

func (h *host) Use(on bool, conf string) error { h.on, h.conf = on, conf; return nil }
func (h *host) Running() bool                  { return h.on }
func (h *host) Hash(p string) (string, error)  { return "$" + p, nil }
func (h *host) Root(s string) error            { h.root = s; return nil }
func (h *host) Free(p int) error {
	if p == h.busy {
		return errors.New("busy")
	}
	return nil
}

func key(t *testing.T, name string) string {
	p, _, _ := ed25519.GenerateKey(rand.Reader)
	k, err := ssh.NewPublicKey(p)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k))) + " " + name
}

func TestManager(t *testing.T) {
	d := t.TempDir()
	h, bad := &host{busy: 81}, error(nil)
	begin := func() *Manager {
		m := &Manager{File: d + "/ssh.toml", Dir: d + "/ssh", Host: h, Persist: func() error { return bad }, Taken: func(p int) string { return map[int]string{443: "the pages"}[p] }}
		if err := m.Load(); err != nil {
			t.Fatal(err)
		}
		return m
	}
	m := begin()
	fails := func(err error, part string) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), part) {
			t.Errorf("%v instead of %q", err, part)
		}
	}
	// A new server has no SSH, and nobody can switch it on by mistake without a way in.
	if on, err := m.Start(d + "/none"); on || err != nil || h.root != "" {
		t.Error(on, err)
	}
	fails(m.Set(Settings{On: true, Port: 22}, ""), "nobody could get in")
	fails(m.Set(Settings{On: true, Port: 22, Password: true}, ""), "set a password")
	fails(m.Set(Settings{On: true, Port: 22, Password: true}, "short"), "10 characters")
	fails(m.Set(Settings{On: true, Port: 22, Password: true}, "with a\nroot:line"), "10 characters")
	a, b := key(t, "laptop"), key(t, "phone")
	fails(m.Add("-----BEGIN OPENSSH PRIVATE KEY-----\nabc"), "private half")
	fails(m.Add("ssh-ed25519 nonsense"), "one public key")
	fails(m.Add(a+"\n"+b), "one public key")
	fails(m.Add(`command="x" `+a), "leave out")
	r, _ := rsa.GenerateKey(rand.Reader, 1024)
	if r != nil {
		k, _ := ssh.NewPublicKey(&r.PublicKey)
		fails(m.Add(string(ssh.MarshalAuthorizedKey(k))), "too short")
	}
	if err := m.Add(a); err != nil {
		t.Fatal(err)
	}
	fails(m.Add(a+" again"), "already")
	fails(m.Set(Settings{On: true, Port: 443}, ""), "belongs to the pages")
	fails(m.Set(Settings{On: true, Port: 81}, ""), "busy")
	fails(m.Set(Settings{On: true, Port: 0}, ""), "65535")
	if err := m.Set(Settings{On: true, Port: 2222}, ""); err != nil || !h.on || !strings.Contains(h.conf, "Port 2222\nPasswordAuthentication no\nPermitRootLogin prohibit-password") {
		t.Error(err, h)
	}
	fails(m.Remove(m.View().Keys[0].Print), "only way")
	// With a password, which can be left as it is later.
	for _, p := range []string{"a good password", ""} {
		if err := m.Set(Settings{On: true, Port: 2222, Password: true}, p); err != nil || h.root != "$a good password" || !strings.Contains(h.conf, "PasswordAuthentication yes\nPermitRootLogin yes") {
			t.Error(err, h)
		}
	}
	if err := m.Remove(m.View().Keys[0].Print); err != nil {
		t.Error(err)
	}
	if m = begin(); !m.View().Password || m.Port() != 2222 {
		t.Error("it isn't kept")
	}
	// What can't be saved isn't used.
	bad = errors.New("full")
	fails(m.Set(Settings{Port: 22}, ""), "full")
	if bad = nil; begin().Port() != 2222 || begin().hash() != "$a good password" {
		t.Error("changed in spite of it")
	}
	m.Add(a)
	if err := m.Set(Settings{Port: 2222}, ""); err != nil || h.on || h.root != "" || m.hash() != "" {
		t.Error(err, h)
	}

	// A key on the stick opens it again, but only once.
	f := filepath.Join(d, "stick")
	os.WriteFile(f, []byte("# mine\r\n"+b+"\r\n"+a+"\n"), 0o600)
	m = begin()
	if on, err := m.Start(f); !on || err != nil || len(m.View().Keys) != 2 || m.Port() != 2222 {
		t.Error(on, err, m.View())
	}
	m = begin()
	for _, k := range m.View().Keys {
		if k.Name == "phone" {
			if err := m.Remove(k.Print); err != nil {
				t.Error(err)
			}
		}
	}
	m.Set(Settings{Port: 2222}, "")
	m = begin()
	if on, err := m.Start(f); on || err != nil || len(m.View().Keys) != 1 {
		t.Error("a removed key is back", err)
	}
	os.WriteFile(f, []byte("nothing useful"), 0o600)
	if _, err := m.Start(f); err == nil {
		t.Error("a file without keys")
	}
}

// Servers from before these settings go on as they were.
func TestBefore(t *testing.T) {
	d := t.TempDir()
	os.Mkdir(d+"/ssh", 0o700)
	os.WriteFile(d+"/ssh/authorized_keys", []byte(key(t, "x")+"\n"), 0o600)
	m := &Manager{File: d + "/ssh.toml", Dir: d + "/ssh", Host: &host{}}
	if m.Load() != nil || m.Port() != 22 {
		t.Error(m.s)
	}
	os.WriteFile(d+"/ssh.toml", []byte("port = \"x\""), 0o600)
	if m.Load() == nil || m.Port() != 22 {
		t.Error("damaged settings")
	}
}
