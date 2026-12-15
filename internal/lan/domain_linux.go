package lan

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

const adUnit = "arknas-winbind.service"

// Of is the domain that belongs to the settings in a folder.
func Of(dir string) Domain {
	var d Domain
	if _, err := toml.DecodeFile(filepath.Join(dir, "domain.toml"), &d); err != nil || d.valid() != nil {
		return Domain{}
	}
	if _, err := os.Stat(filepath.Join(dir, "domain.tdb")); err != nil {
		return Domain{}
	}
	return d
}

func copied(from, to string) error {
	b, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	if err := errors.Join(os.WriteFile(to+".new", b, 0o600), os.Chmod(to+".new", 0o600)); err != nil {
		return err
	}
	return os.Rename(to+".new", to)
}

// follow takes a domain into use, or ends it. It's called before Samba starts.
func (s *Services) follow(w Want) error {
	if w.Domain == s.domain && s.joined {
		return nil
	}
	// Samba learns at its start whether it's in a domain.
	_, err := run("systemctl", "stop", smbUnit, adUnit)
	if err != nil {
		return err
	}
	os.RemoveAll(s.file("samba"))
	if err := os.MkdirAll(s.file("samba"), 0o755); err != nil {
		return err
	}
	s.prev.SMB, s.joined, s.domain = "", true, w.Domain
	if w.Domain.Short == "" {
		return nil
	}
	return copied(filepath.Join(w.Config, "domain.tdb"), s.file("samba/secrets.tdb"))
}

// Join makes the server a member of a domain. Only when that worked are the settings changed.
func (s *Services) Join(w Want, j Joining, persist func() error) error {
	if err := j.valid(); err != nil {
		return err
	}
	if w.Domain.Short != "" {
		return fmt.Errorf("the server is in the domain %s already", w.Domain.Realm)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	dir, err := os.MkdirTemp(s.Run, "join")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	if err := os.MkdirAll(dir+"/samba", 0o700); err != nil {
		return err
	}
	w.Run, w.Extra, w.Shares = dir, "", nil
	conf, pass := dir+"/smb.conf", dir+"/account"
	// The short name is only known to the domain.
	w.Domain = Domain{Realm: j.Realm, Short: "UNKNOWN"}
	if err := replace(conf, w.global(), 0o600); err != nil {
		return err
	}
	out, err := run("net", "-s", conf, "ads", "lookup", "-S", j.Realm)
	if shortName(out) == "" {
		out, err = run("net", "-s", conf, "ads", "workgroup")
	}
	if w.Domain.Short = shortName(out); w.Domain.Short == "" {
		if err == nil {
			err = errors.New(out)
		}
		return plain(out+"NT_STATUS_NO_LOGON_SERVERS", err)
	}
	if err := w.Domain.valid(); err != nil {
		return err
	}
	if err := errors.Join(replace(conf, w.global(), 0o600), replace(pass, j.secret(), 0o600)); err != nil {
		return err
	}
	a := []string{"-s", conf, "-A", pass, "ads", "join"}
	if j.Where != "" {
		a = append(a, "createcomputer="+j.Where)
	}
	if out, err := run("net", a...); err != nil && !strings.Contains(out, "Joined '") { // only its name may be missing in the domain's name server
		return plain(out, err)
	}
	out, err = run("net", "-s", conf, "getdomainsid")
	if _, l, ok := strings.Cut(out, "SID for domain "); ok { // the server's own one is there too
		w.Domain.SID = domainSID.FindString(l)
	}
	if w.Domain.SID == "" {
		err = fmt.Errorf("the domain's number isn't known: %w", errors.Join(err, errors.New(strings.TrimSpace(out))))
	} else {
		err = copied(dir+"/samba/secrets.tdb", filepath.Join(w.Config, "domain.tdb"))
	}
	b, e := toml.Marshal(w.Domain)
	err = errors.Join(err, e)
	if err == nil {
		err = replace(filepath.Join(w.Config, "domain.toml"), string(b), 0o600)
	}
	if err == nil {
		err = persist()
	}
	if err != nil {
		forget(w.Config)
		run("net", "-s", conf, "-A", pass, "ads", "leave")
	}
	return err
}

func forget(dir string) error {
	return errors.Join(gone(filepath.Join(dir, "domain.toml")), gone(filepath.Join(dir, "domain.tdb")))
}

func gone(f string) error {
	if err := os.Remove(f); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// Quit ends the membership.
func (s *Services) Quit(w Want, j Joining, persist func() error) error {
	if w.Domain.Short == "" {
		return nil
	}
	if !j.Forget {
		if err := j.account(); err != nil {
			return err
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		dir, err := os.MkdirTemp(s.Run, "leave")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		if err := os.MkdirAll(dir+"/samba", 0o700); err != nil {
			return err
		}
		w.Run, w.Extra, w.Shares = dir, "", nil
		if err := errors.Join(replace(dir+"/smb.conf", w.global(), 0o600), replace(dir+"/account", j.secret(), 0o600), copied(filepath.Join(w.Config, "domain.tdb"), dir+"/samba/secrets.tdb")); err != nil {
			return err
		}
		if out, err := run("net", "-s", dir+"/smb.conf", "-A", dir+"/account", "ads", "leave"); err != nil {
			return plain(out, err)
		}
	}
	return errors.Join(forget(w.Config), persist())
}

// Standing says whether the domain answers.
func (s *Services) Standing(d Domain) DomainView {
	v := DomainView{Domain: d}
	if d.Short == "" {
		return v
	}
	if _, err := run("systemctl", "is-active", "--quiet", adUnit); err != nil {
		v.Why = "it's used once there is a share for Windows computers"
		return v
	}
	out, err := run("wbinfo", "--ping-dc")
	if v.Works = err == nil; err != nil {
		v.Why = plain(out, err).Error()
	}
	return v
}

// Members lists who is in the domain.
func (s *Services) Members(d Domain) (DomainNames, error) {
	n := DomainNames{[]string{}, []string{}}
	if d.Short == "" {
		return n, nil
	}
	u, err := run("wbinfo", "-u")
	g, err2 := run("wbinfo", "-g")
	if err = errors.Join(err, err2); err != nil {
		return n, plain(u+g, err)
	}
	return DomainNames{d.listed(u, ""), d.listed(g, "@")}, nil
}

// wait gives winbind time to find the domain, because Samba refuses its people before.
func wait() {
	for range 40 {
		if _, err := run("wbinfo", "-p"); err == nil {
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
}
