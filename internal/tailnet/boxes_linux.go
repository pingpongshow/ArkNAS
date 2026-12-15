package tailnet

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// BoxLinux is the running system. Each program is a service of its own that systemd makes for
// the time being, so it goes on if our own one is started anew.
type BoxLinux struct {
	Dir    string // for what they keep, such as /etc/arknas/tailscale-containers
	Run    string // for what they have while they run, such as /run/arknas/tailscale-containers
	Loaded func() bool

	mu   sync.Mutex
	stop map[string]context.CancelFunc
	last map[string]string
}

const boxUnit = "arknas-tailscale-"

func boxService(app string) string { return boxUnit + app + ".service" } // names of containers are fine there

func (l *BoxLinux) Here() bool { return l.Loaded() }

func (l *BoxLinux) Start(w Wish) error {
	if err := l.Stop(w.App); err != nil {
		return err
	}
	keep, has := filepath.Join(l.Dir, w.App), filepath.Join(l.Run, w.App)
	if err := errors.Join(os.MkdirAll(keep, 0o700), os.MkdirAll(has, 0o700)); err != nil {
		return err
	}
	const program = "/run/arknas/extra/tailscale/usr/sbin/tailscaled"
	a := []string{"--quiet", "--collect", "--unit=" + boxService(w.App), "--description=ArkNAS: Tailscale for the container " + w.App, "--service-type=notify"}
	for _, p := range []string{
		"NetworkNamespacePath=" + w.Space,
		"BindReadOnlyPaths=" + w.Names + ":/etc/resolv.conf",
		"EnvironmentFile=-/run/arknas/proxy.env", "Environment=TS_NO_LOGS_NO_SUPPORT=true",
		"Restart=on-failure", "RestartSec=5", "StartLimitIntervalSec=0", "UMask=0077",
		"CapabilityBoundingSet=CAP_NET_ADMIN CAP_NET_RAW CAP_NET_BIND_SERVICE CAP_DAC_READ_SEARCH",
		"ProtectSystem=strict", "ReadWritePaths=" + keep + " " + has + " /run/xtables.lock", "ProtectHome=yes", "PrivateTmp=yes",
		"NoNewPrivileges=yes", "RestrictSUIDSGID=yes", "MemoryDenyWriteExecute=yes",
	} {
		a = append(a, "--property="+p)
	}
	a = append(a, program, "--state="+filepath.Join(keep, "state"), "--statedir="+has, "--socket="+l.sock(w.App), "--port=0", "--tun=tailscale0")
	if _, err := run(40*time.Second, "systemd-run", a...); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(has, "space"), []byte(w.Space), 0o600)
}

func (l *BoxLinux) sock(app string) string { return filepath.Join(l.Run, app, "tailscaled.sock") }

func (l *BoxLinux) Stop(app string) error {
	l.end(app)
	os.Remove(filepath.Join(l.Run, app, "space"))
	if exec.Command("systemctl", "is-active", "--quiet", boxService(app)).Run() != nil {
		exec.Command("systemctl", "reset-failed", boxService(app)).Run()
	}
	out, err := exec.Command("systemctl", "stop", boxService(app)).CombinedOutput()
	if err != nil && !strings.Contains(string(out), "not loaded") {
		return fmt.Errorf("systemctl: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

func (l *BoxLinux) Running() (map[string]string, error) {
	out, err := run(10*time.Second, "systemctl", "list-units", "--plain", "--no-legend", "--full", "--state=active,activating", boxUnit+"*.service")
	if err != nil {
		return nil, err
	}
	on := map[string]string{}
	for x := range strings.Lines(string(out)) {
		f := strings.Fields(x)
		if len(f) == 0 {
			continue
		}
		app := strings.TrimSuffix(strings.TrimPrefix(f[0], boxUnit), ".service")
		b, _ := os.ReadFile(filepath.Join(l.Run, app, "space"))
		on[app] = string(b)
	}
	return on, nil
}

func (l *BoxLinux) Status(app string) ([]byte, error) {
	return run(5*time.Second, "tailscale", "--socket="+l.sock(app), "status", "--json")
}

func (l *BoxLinux) Tell(app string, args []string) error {
	_, err := run(20*time.Second, "tailscale", append([]string{"--socket=" + l.sock(app)}, args...)...)
	return err
}

func (l *BoxLinux) end(app string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.stop[app] != nil {
		l.stop[app]()
		delete(l.stop, app)
	}
}

// Up goes on in the background until somebody has signed in.
func (l *BoxLinux) Up(app string, args []string) error {
	l.end(app)
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.stop == nil {
		l.stop, l.last = map[string]context.CancelFunc{}, map[string]string{}
	}
	if why := l.last[app]; why != "" {
		delete(l.last, app)
		return errors.New(why)
	}
	ctx, stop := context.WithCancel(context.Background())
	l.stop[app] = stop
	c := exec.CommandContext(ctx, "tailscale", append([]string{"--socket=" + l.sock(app)}, args...)...)
	c.WaitDelay = time.Second
	go func() {
		if out, err := c.CombinedOutput(); err != nil && ctx.Err() == nil {
			l.mu.Lock()
			l.last[app] = strings.Join(strings.Fields(string(out)), " ")
			l.mu.Unlock()
		}
	}()
	return nil
}

func (l *BoxLinux) Known() (out []string) {
	ds, _ := os.ReadDir(l.Dir)
	for _, d := range ds {
		if d.IsDir() {
			out = append(out, d.Name())
		}
	}
	return out
}

// Forget signs it out too, if its program still runs. Otherwise its owner removes it in the
// list of their devices.
func (l *BoxLinux) Forget(app string) error {
	if err := l.Stop(app); err != nil {
		return err
	}
	return errors.Join(os.RemoveAll(filepath.Join(l.Dir, app)), os.RemoveAll(filepath.Join(l.Run, app)))
}

func (l *BoxLinux) State() string {
	h := sha256.New()
	for _, app := range l.Known() {
		b, _ := os.ReadFile(filepath.Join(l.Dir, app, "state"))
		fmt.Fprintf(h, "%s %d\n%s", app, len(b), b)
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}
