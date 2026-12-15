package lan

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Services runs Samba, NFS and what makes the server show up on other computers.
type Services struct {
	Run string // a folder in memory for our files
	Etc string // "/etc"

	mu    sync.Mutex
	done  bool  // prev is what the services have
	prev  Files // what they were last given
	dev   uint64
	at    string // where all shares are
	notes []string

	joined bool // domain is what Samba has
	domain Domain
}

const (
	smbUnit = "arknas-smb.service"
	nfsUnit = "nfs-server.service"
	macUnit = "avahi-daemon.service"
	winUnit = "arknas-wsd.service"
)

func run(name string, a ...string) (string, error) {
	ctx, stop := context.WithTimeout(context.Background(), time.Minute)
	defer stop()
	var b bytes.Buffer
	c := exec.CommandContext(ctx, name, a...)
	c.Env = append(os.Environ(), "LC_ALL=C")
	c.Stdout, c.Stderr = &b, &b
	err := c.Run()
	out := strings.TrimSpace(b.String())
	if err != nil {
		err = fmt.Errorf("%s: %w: %s", filepath.Base(name), err, out[max(0, len(out)-400):])
	}
	return out, err
}

// replace writes a file in one step, so that a service never reads half of it.
func replace(file, text string, mode os.FileMode) error {
	tmp := file + ".new"
	os.Remove(tmp)
	if err := os.WriteFile(tmp, []byte(text), mode); err != nil {
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		return err
	}
	return os.Rename(tmp, file)
}

func (s *Services) file(name string) string { return filepath.Join(s.Run, name) }

// Apply gives the services what they should have. It does nothing if they have it already.
func (s *Services) Apply(w Want) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	w.Run = s.Run
	f := Make(w)
	var st syscall.Stat_t
	syscall.Stat(w.At, &st) // another number means that all shares were mounted anew
	if s.done && same(s.prev, f) && (f.Exports == "" || s.dev == uint64(st.Dev)) {
		return nil
	}
	if err := os.MkdirAll(s.file("samba"), 0o755); err != nil {
		return err
	}
	if err := s.follow(w); err != nil {
		return err
	}
	notes := f.Notes
	err := errors.Join(s.smb(w, f, &notes), s.nfs(w, f, uint64(st.Dev)), s.announce(w, f))
	s.notes = notes
	if err != nil {
		s.done = false // everything is tried again
		return err
	}
	s.prev, s.dev, s.at, s.done = f, uint64(st.Dev), w.At, true
	return nil
}

func same(a, b Files) bool {
	return a.SMB == b.SMB && a.Names == b.Names && a.Passwords == b.Passwords && a.Exports == b.Exports && a.Server == b.Server && a.Announce == b.Announce && slices.Equal(a.Notes, b.Notes)
}

// Notes says which shares can't be offered, and why.
func (s *Services) Notes() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.notes)
}

func (s *Services) smb(w Want, f Files, notes *[]string) error {
	if f.SMB == "" {
		if s.done && s.prev.SMB == "" {
			return nil
		}
		_, err := run("systemctl", "stop", smbUnit, adUnit)
		os.Remove(s.file("smb.conf"))
		os.Remove(s.file("smbpasswd"))
		return err
	}
	if s.done && s.prev.SMB == f.SMB && s.prev.Names == f.Names && s.prev.Passwords == f.Passwords {
		return nil
	}
	conf := s.file("smb.conf")
	was, _ := os.ReadFile(conf)
	if err := errors.Join(replace(s.file("names"), f.Names, 0o644), replace(s.file("smbpasswd"), f.Passwords, 0o600)); err != nil {
		return err
	}
	// Samba's own check comes first, because with a wrong file nobody could connect any more.
	try := conf + ".try"
	defer os.Remove(try)
	if err := replace(try, f.SMB, 0o644); err != nil {
		return err
	}
	out, err := run("testparm", "-s", try)
	if w.Extra != "" && (err != nil || strings.Contains(out, "Unknown parameter") || strings.Contains(out, "Ignoring ")) {
		*notes = append(*notes, "the extra settings for Samba have a mistake, so they aren't used: "+complaint(out))
		w.Extra = ""
		f.SMB = Make(w).SMB
		if err := replace(try, f.SMB, 0o644); err != nil {
			return err
		}
		_, err = run("testparm", "-s", try)
	}
	if err != nil {
		return err
	}
	if err := os.Rename(try, conf); err != nil {
		return err
	}
	if _, err := run("systemctl", "is-active", "--quiet", smbUnit); err != nil {
		if _, err := run("net", "-s", conf, "setlocalsid", SID(w.Seed)); err != nil {
			return err
		}
		if w.Domain.Short != "" {
			if _, err := run("systemctl", "start", adUnit); err != nil {
				return err
			}
			wait()
		}
		_, err := run("systemctl", "start", smbUnit)
		return err
	}
	if _, err := run("smbcontrol", "-s", conf, "smbd", "reload-config"); err != nil {
		return err
	}
	// Those who are connected already keep what they were allowed, unless they're sent away.
	// Their computers connect again by themselves, if they still may.
	var bad []error
	for _, n := range Altered(string(was), f.SMB) {
		_, err := run("smbcontrol", "-s", conf, "smbd", "close-share", n)
		bad = append(bad, err)
	}
	return errors.Join(bad...)
}

// complaint is the first line of testparm's answer that says what is wrong.
func complaint(out string) string {
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, "Unknown parameter") || strings.Contains(l, "Ignoring") || strings.Contains(strings.ToLower(l), "error") {
			return l
		}
	}
	return "testparm refuses them"
}

func (s *Services) nfs(w Want, f Files, dev uint64) error {
	if s.done && s.prev.Exports == f.Exports && s.prev.Server == f.Server && (f.Exports == "" || s.dev == dev) {
		return nil
	}
	if err := replace(filepath.Join(s.Etc, "exports"), f.Exports, 0o644); err != nil {
		return err
	}
	if f.Exports == "" {
		_, err := run("systemctl", "stop", nfsUnit)
		return err
	}
	dir := filepath.Join(s.Etc, "nfs.conf.d")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	conf := filepath.Join(dir, "arknas.conf")
	was, _ := os.ReadFile(conf)
	if err := replace(conf, f.Server, 0o644); err != nil {
		return err
	}
	if _, err := run("systemctl", "is-active", "--quiet", nfsUnit); err != nil {
		// The firewall has to know the port of the old version's locks. It has none yet.
		run("modprobe", "lockd")
		for _, f := range []string{"nlm_tcpport", "nlm_udpport"} {
			os.WriteFile("/proc/sys/fs/nfs/"+f, []byte("20050"), 0o644)
		}
		_, err := run("systemctl", "start", nfsUnit)
		return err
	}
	switch restart, threads := serves(string(was), f.Server); {
	case restart: // the kernel doesn't change the versions while it serves
		_, err := run("systemctl", "restart", nfsUnit)
		return err
	case threads != "":
		if err := os.WriteFile("/proc/fs/nfsd/threads", []byte(threads+"\n"), 0o644); err != nil {
			return err
		}
	}
	_, err := run("exportfs", "-ra")
	return err
}

func (s *Services) announce(w Want, f Files) error {
	if s.done && s.prev.Announce == f.Announce {
		return nil
	}
	file := filepath.Join(s.Etc, "avahi", "services", "arknas.service")
	if f.Announce == "" {
		os.Remove(file)
		_, err := run("systemctl", "stop", macUnit, winUnit)
		return err
	}
	if err := replace(file, f.Announce, 0o644); err != nil {
		return err
	}
	if err := replace(s.file("wsd"), "NAME="+netbios(w.Host)+"\nGROUP="+strings.ToUpper(w.SMB.Workgroup)+"\n", 0o644); err != nil {
		return err
	}
	_, err := run("systemctl", "start", macUnit, winUnit)
	return err
}

// Leave closes what other computers have open in shares on a disk or pool, so that it can
// be unmounted. Windows and Macs often keep files open that nobody uses any more.
func (s *Services) Leave(dir string) {
	s.mu.Lock()
	f, w := s.prev, s.at
	s.mu.Unlock()
	if f.SMB != "" {
		for _, x := range section.FindAllStringSubmatch(f.SMB, -1) {
			if _, err := os.Lstat(filepath.Join(dir, x[1])); err == nil && x[1] != "global" {
				run("smbcontrol", "-s", s.file("smb.conf"), "smbd", "close-share", x[1])
			} else if strings.Contains(f.SMB, "["+x[1]+"]\n\tpath = "+dir+"\n") { // the whole disk or pool is offered
				run("smbcontrol", "-s", s.file("smb.conf"), "smbd", "close-share", x[1])
			}
		}
		time.Sleep(300 * time.Millisecond) // they do it at their next chance
	}
	if f.Exports != "" {
		run("exportfs", "-f") // the kernel also keeps files open for a while
		if holds("/proc", w, dir) {
			// Clients on every share lose the files they have open, because the kernel can only do
			// it for all at once. They see an error for these files and can open them again.
			if err := os.WriteFile("/proc/fs/nfsd/unlock_filesystem", []byte(w+"\n"), 0o200); err != nil {
				log.Print("NFS doesn't let go of files: ", err)
			}
			run("exportfs", "-f")
		}
	}
}

// Drop ends the use of one share by Windows and Macs.
func (s *Services) Drop(name string) {
	s.mu.Lock()
	on := strings.Contains(s.prev.SMB, "["+name+"]\n")
	s.mu.Unlock()
	if on {
		run("smbcontrol", "-s", s.file("smb.conf"), "smbd", "close-share", name)
		time.Sleep(300 * time.Millisecond)
	}
}

var stateName = regexp.MustCompile(`filename: "([^"]*)"`)

// holds says whether NFS clients have files open in shares (all at) that are in dir.
// proc is "/proc".
func holds(proc, at, dir string) bool {
	all, _ := filepath.Glob(filepath.Join(proc, "fs/nfsd/clients/*/states"))
	for _, f := range all {
		b, _ := os.ReadFile(f)
		for _, x := range stateName.FindAllStringSubmatch(string(b), -1) {
			if _, err := os.Lstat(filepath.Join(dir, octal.ReplaceAllStringFunc(x[1], func(s string) string {
				n, _ := strconv.ParseUint(s[1:], 8, 8)
				return string([]byte{byte(n)})
			}))); err == nil {
				return true
			}
		}
	}
	// NFS 3 only tells the kernel about locks, and not which file it is.
	var st syscall.Stat_t
	if syscall.Stat(at, &st) != nil {
		return false
	}
	b, _ := os.ReadFile(filepath.Join(proc, "locks"))
	major, minor := st.Dev>>8&0xfff, st.Dev&0xff|st.Dev>>12&0xfff00
	return strings.Contains(string(b), fmt.Sprintf(" %02x:%02x:", major, minor))
}

var octal = regexp.MustCompile(`\\[0-3][0-7]{2}`)
