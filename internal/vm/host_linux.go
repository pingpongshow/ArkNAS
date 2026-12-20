package vm

import (
	"cmp"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"arrayinspect/internal/api"
	"arrayinspect/internal/guard"
	"arrayinspect/internal/mnt"
)

// Linux is the running system.
type Linux struct {
	Storage *api.Client
	Libvirt *Libvirt
}

const unit = "arknas-vms.service"

func run(name string, args ...string) (string, error) {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		s := strings.TrimSpace(string(out))
		if s == "" {
			s = err.Error()
		}
		return "", fmt.Errorf("%s: %s", name, s)
	}
	return string(out), nil
}

// Ready asks the storage service.
func (l *Linux) Ready(path string) (bool, string) {
	var p api.Place
	if err := l.Storage.Do("GET", "/place?path="+url.QueryEscape(path), nil, &p); err != nil {
		return false, err.Error()
	}
	if p.Ready && p.Real != filepath.Clean(path) { // what is there could have been put there by another container
		return false, "a part of this path is a link. Use " + p.Real
	}
	return p.Ready, p.Why
}

func (l *Linux) Running() bool {
	return exec.Command("systemctl", "is-active", "--quiet", unit).Run() == nil
}

const (
	tpm    = "/var/lib/libvirt/swtpm"
	leases = "/var/lib/libvirt/dnsmasq"
)

// carry copies the lists of addresses that machines were given. A hibernated machine goes on
// with its address, so after a restart it has to be known, and no other may get it.
func carry(from, to string) {
	fs, _ := filepath.Glob(from + "/*.status")
	if len(fs) == 0 {
		return
	}
	for _, f := range fs {
		b, err := os.ReadFile(f)
		if err == nil && len(b) < 1<<20 {
			err = os.WriteFile(filepath.Join(to, filepath.Base(f)), b, 0o644)
		}
		if err != nil {
			log.Printf("the addresses of machines aren't kept: %v", err)
		}
	}
}

// Leases puts the list of addresses on the pool, before libvirt ends.
func (l *Linux) Leases() {
	if at, err := os.Readlink(tpm); err == nil {
		carry(leases, filepath.Dir(at)+"/leases")
	}
}

// Up starts libvirt. The settings of the machines' firmware and their security chips are on
// the pool, because everything else of the system is gone after a restart.
func (l *Linux) Up(s Service) error {
	if _, err := os.Stat("/dev/kvm"); err != nil {
		return errors.New("this server's processor can't run virtual machines, or that is switched off in its BIOS (Intel VT-x, AMD-V)")
	}
	home := HomeOf(s.Pool)
	if err := os.MkdirAll(filepath.Dir(home), 0o755); err != nil {
		return err
	}
	for _, d := range []string{home, home + "/nvram", home + "/tpm", home + "/leases"} {
		if err := os.Mkdir(d, 0o711); err != nil && !os.IsExist(err) {
			return err
		}
	}
	if at, _ := os.Readlink(tpm); at != home+"/tpm" {
		if err := os.RemoveAll(tpm); err != nil {
			return err
		}
		if err := os.Symlink(home+"/tpm", tpm); err != nil {
			return err
		}
	}
	if !l.Running() {
		os.MkdirAll(leases, 0o755)
		carry(home+"/leases", leases)
	}
	run("systemctl", "reset-failed", unit)
	if _, err := run("systemctl", "start", unit); err != nil {
		return err
	}
	return l.Libvirt.Net()
}

// Down ends all machines, and then libvirt.
func (l *Linux) Down() error {
	_, err := run("systemctl", "stop", unit)
	return err
}

// MakeDisk makes an empty virtual disk. It needs room only when the machine writes to it.
func (l *Linux) MakeDisk(file, format string, gb int) error {
	dir, err := mnt.MakeFolder("/mnt", filepath.Dir(file))
	if err != nil {
		return err
	}
	defer dir.Close()
	f, err := mnt.MakeFile(dir, filepath.Base(file), 0o660)
	if os.IsExist(err) {
		return fmt.Errorf("%s is there already. Leave the size empty to use it as it is", file)
	} else if err != nil {
		return err
	}
	defer f.Close()
	if format == "qcow2" {
		c := exec.Command("qemu-img", "create", "-q", "-f", "qcow2", "-o", "lazy_refcounts=on", "/proc/self/fd/3", fmt.Sprintf("%dG", gb))
		c.ExtraFiles = []*os.File{f}
		if out, e := c.CombinedOutput(); e != nil {
			err = fmt.Errorf("the disk can't be made: %s", cmp.Or(strings.TrimSpace(string(out)), e.Error()))
		}
	} else {
		err = f.Truncate(int64(gb) * gib)
	}
	if err != nil {
		os.Remove(file)
	}
	return err
}

// Give is only asked for a drive that isn't the server's.
func (l *Linux) Give(dev string) error {
	at, err := filepath.EvalSymlinks(dev)
	if err != nil {
		return err
	}
	name := filepath.Base(at)
	if _, err := os.Stat("/sys/class/block/" + name); err != nil || filepath.Dir(at) != "/dev" {
		return fmt.Errorf("%s isn't a drive", dev)
	}
	if d := Whole("/sys", name); d != name {
		return guard.UnlockPart(d, name)
	}
	return guard.Unlock(name)
}

func (l *Linux) Hardware() (out []string) {
	b, _ := exec.Command("qemu-system-x86_64", "-machine", "help").Output()
	for _, x := range strings.Split(string(b), "\n") {
		if f := strings.Fields(x); len(f) > 0 && strings.HasPrefix(f[0], "pc") {
			out = append(out, f[0])
		}
	}
	return out
}

// Noted reads from there.
func (l *Linux) Noted(file string) ([]byte, error) { return os.ReadFile(file) }

// Note writes below the folder that only the system uses. Libvirt gives the files to whom
// they belong when the machine starts.
func (l *Linux) Note(dir, name string, what func([]byte) ([]byte, error), template string) error {
	var t []byte
	if template != "" {
		var err error
		if t, err = os.ReadFile(template); err != nil {
			return err
		}
	}
	b, err := what(t)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o711); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".new-")
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err = errors.Join(err, f.Sync(), f.Close()); err == nil {
		err = os.Rename(f.Name(), filepath.Join(dir, name))
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}
