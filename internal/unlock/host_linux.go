package unlock

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/BurntSushi/toml"

	"arrayinspect/internal/disk"
	"arrayinspect/internal/guard"
	"arrayinspect/internal/stick"
)

// Linux is the real computer.
type Linux struct {
	File    string // unlock.toml, on the boot stick
	Run     string // a folder in memory
	Persist func() error
}

func (l *Linux) Load() (f File, err error) {
	b, err := os.ReadFile(l.File)
	if os.IsNotExist(err) {
		return f, nil
	}
	if err != nil {
		return f, err
	}
	_, err = toml.Decode(string(b), &f)
	return f, err
}

func (l *Linux) Store(f File) error {
	var b bytes.Buffer
	if err := toml.NewEncoder(&b).Encode(f); err != nil {
		return err
	}
	old, before := os.ReadFile(l.File)
	if err := os.WriteFile(l.File+".new", b.Bytes(), 0o600); err != nil {
		return err
	}
	if err := os.Rename(l.File+".new", l.File); err != nil {
		return err
	}
	err := l.Persist()
	if err != nil { // what is used now and what is there after a restart have to be the same
		if before == nil {
			os.WriteFile(l.File, old, 0o600)
		} else {
			os.Remove(l.File)
		}
		return fmt.Errorf("it can't be saved on the boot stick: %w", err)
	}
	return nil
}

// volume reads a FAT filesystem's number and label.
func volume(node string) (number, name string) {
	f, err := os.Open("/dev/" + node)
	if err != nil {
		return "", ""
	}
	defer f.Close()
	b := make([]byte, 512)
	if _, err := f.ReadAt(b, 0); err != nil || b[510] != 0x55 || b[511] != 0xaa {
		return "", ""
	}
	at := 0
	switch {
	case string(b[82:87]) == "FAT32":
		at = 67
	case string(b[54:58]) == "FAT1":
		at = 39
	default:
		return "", ""
	}
	n := binary.LittleEndian.Uint32(b[at:])
	return fmt.Sprintf("%04X-%04X", n>>16, n&0xffff), strings.TrimSpace(string(b[at+4 : at+15]))
}

// Sticks lists the FAT filesystems on USB drives.
func (l *Linux) Sticks() (out []Stick, err error) {
	ds, err := disk.Scan("/sys")
	if err != nil {
		return nil, err
	}
	for _, d := range ds {
		if d.Transport != "usb" {
			continue
		}
		ours := stick.IsOurs(d.Name, "")
		ps, _ := filepath.Glob("/sys/block/" + d.Name + "/" + d.Name + "*/partition")
		nodes := []string{}
		for _, p := range ps {
			nodes = append(nodes, filepath.Base(filepath.Dir(p)))
		}
		slices.Sort(nodes)
		if len(nodes) == 0 {
			nodes = []string{d.Name}
		}
		some := false
		for _, n := range nodes {
			num, name := volume(n)
			if num == "" {
				continue
			}
			s := Stick{Serial: d.Serial, Model: d.Model, Volume: num, Label: name, Node: n}
			switch {
			case ours:
				s.Refuse = "this server starts from it. Whoever took it away would have the key too"
			case strings.EqualFold(name, "UNRAID"):
				s.Refuse = "that is an Unraid stick"
			}
			out, some = append(out, s), true
			if ours {
				break
			}
		}
		if !some {
			out = append(out, Stick{Serial: d.Serial, Model: d.Model, Refuse: "it has no FAT filesystem. Format it as FAT32 on another computer first"})
		}
	}
	return out, nil
}

func (l *Linux) find(volume string) (s Stick, err error) {
	ss, err := l.Sticks()
	if err != nil {
		return s, err
	}
	n := 0
	for _, x := range ss {
		if x.Volume == volume && x.Refuse == "" {
			s = x
			n++
		}
	}
	switch n {
	case 0:
		return s, ErrAway
	case 1:
		return s, nil
	}
	return s, errors.New("several sticks with the same number are plugged in")
}

func (l *Linux) Present(volume string) bool {
	_, err := l.find(volume)
	return err == nil
}

const (
	folder  = "arknas-key"
	noLinks = 256 // MS_NOSYMFOLLOW
)

// with mounts a stick where nobody else looks, for a moment.
func (l *Linux) with(volume string, write bool, f func(dir string) error) (err error) {
	s, err := l.find(volume)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(l.Run, 0o700); err != nil {
		return err
	}
	dir, err := os.MkdirTemp(l.Run, "stick-")
	if err != nil {
		return err
	}
	defer os.Remove(dir)
	flags := uintptr(syscall.MS_NOSUID | syscall.MS_NODEV | syscall.MS_NOEXEC | noLinks)
	if !write {
		flags |= syscall.MS_RDONLY
	} else {
		d := s.Node
		if p, err := filepath.EvalSymlinks("/sys/class/block/" + s.Node); err == nil {
			if _, err := os.Stat(p + "/partition"); err == nil {
				d = filepath.Base(filepath.Dir(p))
			}
		}
		if err := guard.UnlockPart(d, s.Node); err != nil {
			return err
		}
		defer guard.LockNew(d)
	}
	if err := syscall.Mount("/dev/"+s.Node, dir, "vfat", flags, "umask=077"); err != nil {
		return fmt.Errorf("the stick can't be used: %w", err)
	}
	defer func() {
		for range 20 {
			e := syscall.Unmount(dir, 0)
			if e == nil {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		err = errors.Join(err, errors.New("the stick is still in use"))
	}()
	return f(dir)
}

func (l *Linux) Read(u USB) (out []byte, err error) {
	err = l.with(u.Volume, false, func(dir string) error {
		f, err := os.Open(filepath.Join(dir, folder, u.File+".key"))
		if os.IsNotExist(err) {
			return errors.New("the file with the key isn't there any more")
		}
		if err != nil {
			return err
		}
		defer f.Close()
		b := make([]byte, 33)
		n, _ := f.Read(b)
		if n != 32 {
			return errors.New("the file with the key is damaged")
		}
		out = b[:32]
		return nil
	})
	return out, err
}

func (l *Linux) Write(volume, file string, secret []byte) error {
	return l.with(volume, true, func(dir string) error {
		if err := os.MkdirAll(filepath.Join(dir, folder), 0o700); err != nil {
			return err
		}
		f, err := os.OpenFile(filepath.Join(dir, folder, file+".key"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		_, err = f.Write(secret)
		return errors.Join(err, f.Sync(), f.Close())
	})
}

func (l *Linux) Erase(u USB) error {
	return l.with(u.Volume, true, func(dir string) error {
		at := filepath.Join(dir, folder, u.File+".key")
		f, err := os.OpenFile(at, os.O_WRONLY, 0)
		if err != nil {
			return err
		}
		_, err = f.Write(make([]byte, 32))
		err = errors.Join(err, f.Sync(), f.Close(), os.Remove(at))
		os.Remove(filepath.Join(dir, folder)) // only if it's empty
		return err
	})
}

// run starts a program that may wait for the network.
func run(in []byte, a ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, a[0], a[1:]...)
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.Cancel = func() error { return syscall.Kill(-c.Process.Pid, syscall.SIGKILL) }
	c.WaitDelay = time.Second
	c.Dir = "/"
	var out, bad bytes.Buffer
	c.Stdin, c.Stdout, c.Stderr = bytes.NewReader(in), &out, &bad
	err := c.Run()
	if ctx.Err() != nil {
		return nil, errors.New("it doesn't answer")
	}
	if err != nil {
		text := strings.TrimSpace(bad.String())
		return nil, fmt.Errorf("%w: %s", err, text[:min(len(text), 300)])
	}
	return out.Bytes(), nil
}

// away makes sure that the helper isn't this server itself.
func away(at string) error {
	u, err := url.Parse(at)
	if err != nil {
		return err
	}
	ips, err := net.LookupIP(u.Hostname())
	if err != nil {
		return errors.New("its name can't be found")
	}
	mine, err := net.InterfaceAddrs()
	if err != nil {
		return err
	}
	for _, ip := range ips {
		if ip.IsLoopback() || ip.IsUnspecified() || slices.ContainsFunc(mine, func(a net.Addr) bool { n, ok := a.(*net.IPNet); return ok && n.IP.Equal(ip) }) {
			return errors.New("that is this server itself. Whoever took it away would have the key too")
		}
	}
	return nil
}

// Print is the fingerprint that "tang-show-keys" shows on the helper.
func (l *Linux) Print(at string) (string, error) {
	if err := away(at); err != nil {
		return "", err
	}
	adv, err := run(nil, "curl", "-sSf", "--max-time", "10", "--max-filesize", "100000", "--proto", "=http,https", at+"/adv")
	if err != nil {
		return "", err
	}
	keys, err := run(adv, "jose", "fmt", "-j-", "-g", "payload", "-y", "-o-")
	if err != nil {
		return "", errors.New("its answer isn't that of a Tang server")
	}
	if keys, err = run(keys, "jose", "jwk", "use", "-i-", "-r", "-u", "verify", "-o-"); err != nil {
		return "", errors.New("it has no key for signing")
	}
	b, err := run(keys, "jose", "jwk", "thp", "-a", "S256", "-i-")
	if f := strings.Fields(string(b)); err == nil && len(f) > 0 {
		return f[0], nil
	}
	return "", errors.New("it has no key for signing")
}

func (l *Linux) Wrap(at, print string, secret []byte) (string, error) {
	c, err := json.Marshal(map[string]string{"url": at, "thp": print})
	if err != nil {
		return "", err
	}
	b, err := run(secret, "clevis", "encrypt", "tang", string(c))
	return strings.TrimSpace(string(b)), err
}

func (l *Linux) Unwrap(token string) ([]byte, error) {
	b, err := run([]byte(token), "clevis", "decrypt")
	if err != nil {
		return nil, fmt.Errorf("%w (%v)", ErrAway, err)
	}
	return b, nil
}
