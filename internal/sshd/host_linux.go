package sshd

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// Linux is the real computer.
type Linux struct {
	Conf string // "/run/arknas/ssh/sshd.conf", which /etc/ssh/sshd_config.d/arknas.conf names
	Busy bool   // the server is starting, so nothing is waited for
}

func run(in string, args ...string) error {
	c := exec.Command(args[0], args[1:]...)
	c.Stdin = strings.NewReader(in)
	if b, err := c.CombinedOutput(); err != nil {
		return fmt.Errorf("%s: %w: %s", args[0], err, strings.TrimSpace(string(b)))
	}
	return nil
}

func (l Linux) Use(on bool, conf string) error {
	old, _ := os.ReadFile(l.Conf)
	if err := os.MkdirAll(filepath.Dir(l.Conf), 0o755); err != nil {
		return err
	}
	if err := put(l.Conf, conf); err != nil {
		return err
	}
	switch {
	case l.Busy && on:
		return run("", "systemctl", "--no-block", "start", "ssh.service")
	case l.Busy:
		return nil
	case !on: // connections that are open go on
		return run("", "systemctl", "stop", "ssh.service")
	case l.Running() && string(old) == conf:
		return nil
	}
	if err := run("", "systemctl", "restart", "ssh.service"); err != nil {
		return errors.New("SSH doesn't start. The server's log says why")
	}
	return nil
}

func (Linux) Running() bool { return run("", "systemctl", "-q", "is-active", "ssh.service") == nil }

func (Linux) Free(port int) error {
	c, err := net.Listen("tcp", ":"+strconv.Itoa(port))
	if err != nil {
		return errors.New("another program uses it")
	}
	return c.Close()
}

func shadow() string {
	b, _ := os.ReadFile("/etc/shadow")
	for l := range strings.Lines(string(b)) {
		if f := strings.Split(l, ":"); f[0] == "root" && len(f) > 1 {
			return f[1]
		}
	}
	return ""
}

// Hash lets the system make it in its own way.
func (Linux) Hash(password string) (string, error) {
	if err := run("root:"+password+"\n", "chpasswd"); err != nil {
		return "", err
	}
	h := shadow()
	if !strings.HasPrefix(h, "$") {
		return "", errors.New("the system doesn't take this password")
	}
	return h, nil
}

func (Linux) Root(hash string) error {
	if hash == "" {
		hash = "*"
	}
	if strings.ContainsAny(hash, ":\n") {
		return errors.New("the stored password is damaged. Set it once more")
	}
	if shadow() == hash {
		return nil
	}
	return run("root:"+hash+"\n", "chpasswd", "-e")
}
