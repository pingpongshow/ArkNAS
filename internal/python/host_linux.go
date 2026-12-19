package python

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"arrayinspect/internal/mnt"
)

// Linux is the running system.
type Linux struct {
	// System is the folder where the server keeps what it adds to itself, made if it's missing.
	System func() (string, error)
}

func (Linux) Version() string {
	out, err := exec.Command("python3", "-I", "-c", "import platform; print(platform.python_version())").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// Pip is its version, which is in the name of its file.
func (Linux) Pip() string {
	l, _ := filepath.Glob("/usr/share/python-wheels/pip-*.whl")
	if len(l) == 0 {
		return ""
	}
	v, _, _ := strings.Cut(strings.TrimPrefix(filepath.Base(l[0]), "pip-"), "-")
	return v
}

// Tool is there if the system has the parts by which Python makes folders of its own.
func (Linux) Tool() bool {
	l, _ := filepath.Glob("/usr/share/python-wheels/pip-*.whl")
	return len(l) > 0
}

func (l Linux) Place() (string, error) {
	sys, err := l.System()
	if err != nil {
		return "", err
	}
	return sys + "/python", nil
}

// Pool looks where the files of a share really are.
func (l Linux) Pool(dir string) string {
	if p := strings.Split(dir, "/"); len(p) > 2 && p[1] == "mnt" && p[2] != "user" && p[2] != "user0" {
		return p[2]
	}
	fs, _ := filepath.Glob("/mnt/*" + strings.TrimPrefix(dir, "/mnt/user") + "/" + mark)
	for _, f := range fs {
		if n := strings.Split(f, "/")[2]; n != "user" && n != "user0" {
			return n
		}
	}
	return ""
}

// confined runs a program that can only write to one folder, because it works with files from
// the internet.
func confined(ctx context.Context, dir string, args ...string) ([]byte, error) {
	const unit = "arknas-python.service"
	a := append([]string{"--quiet", "--collect", "--wait", "--pipe", "--no-ask-password", "--unit=" + unit, "--description=Libraries for Python", "--service-type=exec",
		"-p", "ProtectSystem=strict", "-p", "ReadWritePaths=" + dir, "-p", "PrivateTmp=yes", "-p", "ProtectHome=yes", "-p", "NoNewPrivileges=yes", "-p", "CapabilityBoundingSet=CAP_DAC_OVERRIDE CAP_FOWNER CAP_CHOWN",
		"-p", "InaccessiblePaths=-/etc/arknas", "-p", "EnvironmentFile=-/run/arknas/proxy.env", "--setenv=LANG=C.UTF-8", "--setenv=HOME=/tmp", "--setenv=PATH=/usr/bin:/bin"}, args...)
	c := exec.CommandContext(ctx, "systemd-run", a...)
	c.Cancel = func() error {
		exec.Command("systemctl", "stop", unit).Run()
		return c.Process.Kill()
	}
	c.WaitDelay = 20 * time.Second
	var said strings.Builder
	c.Stderr = &said
	out, err := c.Output()
	if err != nil {
		return out, errors.New(reason(said.String()+"\n"+string(out), err))
	}
	return out, nil
}

func (Linux) Make(ctx context.Context, dir string, libraries []string, upgrade bool) error {
	f, err := mnt.MakeFolder("/mnt", filepath.Dir(dir))
	if err != nil {
		return err
	}
	defer f.Close()
	if err := os.Mkdir(dir, 0o755); err != nil && !os.IsExist(err) {
		return err
	}
	if st, err := os.Lstat(dir); err != nil || !st.IsDir() {
		return fmt.Errorf("%s is no folder", dir)
	}
	// Made anew unless it's only about newer versions, so nothing is left of what isn't wanted any more.
	if !upgrade {
		if _, err := confined(ctx, dir, "/usr/bin/python3", "-I", "-m", "venv", "--clear", dir); err != nil {
			return err
		}
	}
	// Only finished libraries are taken. Others would run a program of their own while they're
	// installed, and need a compiler.
	a := []string{filepath.Join(dir, "bin/python3"), "-I", "-m", "pip", "--disable-pip-version-check", "--no-input", "--no-cache-dir", "install", "--quiet", "--only-binary=:all:", "--root-user-action=ignore"}
	if upgrade {
		a = append(a, "--upgrade", "--upgrade-strategy=eager")
	}
	_, err = confined(ctx, dir, append(append(a, "--"), libraries...)...)
	return err
}

func (Linux) Newer(ctx context.Context, dir string) (map[string]string, error) {
	ctx, end := context.WithTimeout(ctx, 2*time.Minute)
	defer end()
	out, err := confined(ctx, dir, filepath.Join(dir, "bin/python3"), "-I", "-m", "pip", "--disable-pip-version-check", "--no-input", "--no-cache-dir", "list", "--outdated", "--format=json")
	if err != nil {
		return nil, err
	}
	var l []struct {
		Name   string `json:"name"`
		Latest string `json:"latest_version"`
	}
	if err := json.Unmarshal(out, &l); err != nil {
		return nil, errors.New("the answer about newer versions can't be read")
	}
	m := map[string]string{}
	for _, x := range l {
		m[plain(x.Name)] = x.Latest
	}
	return m, nil
}
