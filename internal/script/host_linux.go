package script

import (
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// Systemd runs scripts as services of their own.
type Systemd struct{}

func run(a ...string) error {
	out, err := exec.Command(a[0], a[1:]...).CombinedOutput()
	if s := strings.TrimSpace(string(out)); err != nil && s != "" {
		return errors.New(s[:min(len(s), 300)])
	}
	return err
}

func (Systemd) Start(id, file, result string) error {
	if !goodID.MatchString(id) {
		return errNone
	}
	os.Remove(result + ".run")
	return run("systemd-run", "--quiet", "--collect", "--no-ask-password", "--unit="+Unit(id), "--description=A script of the owner", "--service-type=exec",
		"-p", "KillMode=control-group", "-p", "TimeoutStopSec=15", "-p", "WorkingDirectory=/root", "-p", "OOMPolicy=continue", "-p", "OOMScoreAdjust=300",
		"-p", "EnvironmentFile=-/run/arknas/proxy.env", "--setenv=HOME=/root", "--setenv=PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "--setenv=LANG=C.UTF-8", "--setenv=PYTHONUNBUFFERED=1",
		// A code other than 0 is the script's business and no fault of the server.
		// Which run it is, so that its log is told apart from that of the run before.
		"/bin/sh", "-c", `echo "$INVOCATION_ID" > "$2.run"; "$1"; echo $? > "$2"`, "script", file, result)
}

func (Systemd) Running(id string) bool {
	out, _ := exec.Command("systemctl", "is-active", Unit(id)).Output()
	s := strings.TrimSpace(string(out))
	return s == "active" || s == "activating" || s == "deactivating" || s == "reloading"
}

func (Systemd) Stop(id string) error { return run("systemctl", "stop", Unit(id)) }

func (Systemd) Log(id, result string, since time.Time, max int) []byte {
	n, _ := os.ReadFile(result + ".run")
	which := strings.TrimSpace(string(n))
	if which == "" {
		return nil // it hasn't begun yet
	}
	exec.Command("journalctl", "--sync").Run() // also what it said last
	b, _ := exec.Command("journalctl", "-b", "-q", "--no-pager", "-o", "cat", "-n", "5000", "--since=@"+strconv.FormatInt(since.Unix(), 10), "_SYSTEMD_UNIT="+Unit(id), "_SYSTEMD_INVOCATION_ID="+which).Output()
	if len(b) > max {
		b = b[len(b)-max:]
		if i := strings.IndexByte(string(b), '\n'); i >= 0 {
			b = b[i+1:]
		}
	}
	return b
}
