package terminal

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

type shell struct {
	*os.File
	unit string
	once sync.Once
}

// Shell opens root's shell on the server. The system's own manager starts it, as for somebody
// who sits at the server: nothing of our service's limits or environment goes along, and it
// goes on if our service restarts. What tmux or nohup keep also goes on after its end.
func Shell(id string, cols, rows int) (Line, error) {
	m, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("there is no terminal left: %w", err)
	}
	f := os.NewFile(uintptr(m), "terminal") // reading from it can be ended by closing it
	fail := func(err error) (Line, error) { f.Close(); return nil, err }
	if err := unix.IoctlSetPointerInt(m, unix.TIOCSPTLCK, 0); err != nil {
		return fail(err)
	}
	n, err := unix.IoctlGetInt(m, unix.TIOCGPTN)
	if err != nil {
		return fail(err)
	}
	tty := fmt.Sprintf("/dev/pts/%d", n)
	// Until the shell has it, somebody must have this end open.
	t, err := os.OpenFile(tty, os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		return fail(err)
	}
	defer t.Close()
	s := &shell{File: f, unit: "arknas-terminal-" + id}
	if err := s.Size(cols, rows); err != nil {
		return fail(err)
	}
	a := []string{"--quiet", "--collect", "--unit=" + s.unit, "--description=ArkNAS: terminal", "--service-type=exec"}
	for _, p := range []string{"User=root", "WorkingDirectory=~", "StandardInput=tty-force", "StandardOutput=tty", "StandardError=tty", "TTYPath=" + tty, "TTYVHangup=yes", "KillMode=process", "SendSIGHUP=yes", "TimeoutStopSec=3", "IgnoreSIGPIPE=no", "EnvironmentFile=-/run/arknas/proxy.env", "Environment=TERM=xterm-256color COLORTERM=truecolor"} {
		a = append(a, "--property="+p)
	}
	c := exec.Command("systemd-run", append(a, "/bin/bash", "-l")...)
	if b, err := c.CombinedOutput(); err != nil {
		return fail(errors.New("the shell doesn't start: " + strings.TrimSpace(string(b))))
	}
	// systemd-run clears the size when it prepares the terminal.
	s.Size(cols, rows)
	return s, nil
}

func (s *shell) Size(cols, rows int) error {
	c, err := s.SyscallConn()
	if err != nil {
		return err
	}
	var e error
	err = c.Control(func(fd uintptr) {
		e = unix.IoctlSetWinsize(int(fd), unix.TIOCSWINSZ, &unix.Winsize{Col: uint16(cols), Row: uint16(rows)})
	})
	return errors.Join(err, e)
}

func (s *shell) Close() error {
	s.once.Do(func() {
		s.File.Close() // programs in front get a hangup
		go func() {
			time.Sleep(300 * time.Millisecond)
			exec.Command("systemctl", "stop", s.unit+".service").Run()
		}()
	})
	return nil
}

func (s *shell) Why() string { return "" }
