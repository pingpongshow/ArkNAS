package tailnet

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const unit = "arknas-tailscale.service"

// Linux is the running system.
type Linux struct {
	Dir  string // for what it keeps, such as /etc/arknas/tailscale
	Run  string // for what it has while it runs, such as /run/arknas/tailscale
	Sock string
	// Loaded says whether its package can be used, and Ready why a folder on a share can't.
	Loaded func() bool
	Ready  func(path string) string

	mu   sync.Mutex
	stop context.CancelFunc // of the last "up", which may wait for somebody to sign in
	last string             // what went wrong with it
}

func run(d time.Duration, name string, args ...string) ([]byte, error) {
	ctx, done := context.WithTimeout(context.Background(), d)
	defer done()
	c := exec.CommandContext(ctx, name, args...)
	c.WaitDelay = time.Second
	out, err := c.Output()
	if err != nil {
		why := err.Error()
		var x *exec.ExitError
		if errors.As(err, &x) && len(x.Stderr) > 0 {
			why = strings.TrimSpace(string(x.Stderr))
		}
		return out, fmt.Errorf("%s: %s", name, why)
	}
	return out, nil
}

func (l *Linux) cli(args ...string) []string { return append([]string{"--socket=" + l.Sock}, args...) }

// Here says whether the package is installed.
func (l *Linux) Here() bool { return l.Loaded() }

const needsFile, dropIn = "needs", "/run/systemd/system/" + unit + ".d/needs.conf"

// confined is what its program can do, as far as these settings need more than usual.
func confined(n Needs) string {
	s := "[Service]\nEnvironment=PORT=" + strconv.Itoa(n.Port) + "\n"
	if n.SSH { // who signs in gets a shell with all rights, so nothing can be kept from it
		return s + "CapabilityBoundingSet=~\nNoNewPrivileges=no\nProtectSystem=no\nProtectHome=no\nPrivateTmp=no\nRestrictSUIDSGID=no\nMemoryDenyWriteExecute=no\n"
	}
	if n.Files {
		s += "ReadWritePaths=/mnt\n"
	}
	return s
}

// Start begins it. What was in its folder for files is gone, because a link to a share that
// isn't there would keep it from taking any.
func (l *Linux) Start(n Needs) error {
	if err := os.MkdirAll(l.Dir, 0o700); err != nil {
		return err
	}
	if err := errors.Join(os.RemoveAll(filepath.Join(l.Run, "files")), os.MkdirAll(filepath.Dir(dropIn), 0o755), os.WriteFile(dropIn, []byte(confined(n)), 0o644)); err != nil {
		return err
	}
	if _, err := run(20*time.Second, "systemctl", "daemon-reload"); err != nil {
		return err
	}
	run(10*time.Second, "systemctl", "reset-failed", unit)
	if _, err := run(40*time.Second, "systemctl", "start", unit); err != nil {
		return err
	}
	b, _ := json.Marshal(n)
	return os.WriteFile(filepath.Join(l.Run, needsFile), b, 0o600)
}

// Stop ends it.
func (l *Linux) Stop() error {
	l.end()
	os.Remove(filepath.Join(l.Run, needsFile))
	_, err := run(40*time.Second, "systemctl", "stop", unit)
	return err
}

// Running also says with which needs it was started.
func (l *Linux) Running() (on bool, n Needs) {
	b, _ := os.ReadFile(filepath.Join(l.Run, needsFile))
	json.Unmarshal(b, &n)
	return exec.Command("systemctl", "is-active", "--quiet", unit).Run() == nil, n
}

// Lock asks whether new devices have to be signed.
func (l *Linux) Lock() ([]byte, error) {
	return run(5*time.Second, "tailscale", l.cli("lock", "status", "--json")...)
}

// Tell gives an order, and waits for its end.
func (l *Linux) Tell(args []string) error {
	_, err := run(20*time.Second, "tailscale", l.cli(args...)...)
	return err
}

// Ping tries to reach a device, and goes on for a while until there is a direct way.
func (l *Linux) Ping(ip string) string {
	out, _ := run(25*time.Second, "tailscale", l.cli("ping", "--c=5", "--timeout=3s", ip)...)
	return string(out)
}

// Forget deletes who this server is.
func (l *Linux) Forget() error {
	return errors.Join(os.RemoveAll(l.Dir), os.RemoveAll(filepath.Join(l.Run, "files")), os.RemoveAll(filepath.Dir(dropIn)))
}

func (l *Linux) Status() ([]byte, error) {
	return run(5*time.Second, "tailscale", l.cli("status", "--json")...)
}

func (l *Linux) end() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.stop != nil {
		l.stop()
		l.stop = nil
	}
}

// Up goes on in the background until somebody has signed in.
func (l *Linux) Up(args []string) error {
	l.end()
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.last != "" {
		err := errors.New(l.last)
		l.last = ""
		return err
	}
	ctx, stop := context.WithCancel(context.Background())
	l.stop = stop
	c := exec.CommandContext(ctx, "tailscale", l.cli(args...)...)
	c.WaitDelay = time.Second
	go func() {
		out, err := c.CombinedOutput()
		if err != nil && ctx.Err() == nil {
			l.mu.Lock()
			l.last = strings.Join(strings.Fields(string(out)), " ")
			l.mu.Unlock()
		}
	}()
	return nil
}

func (l *Linux) SignOut() error {
	l.end()
	_, err := run(30*time.Second, "tailscale", l.cli("logout")...)
	return err
}

// Home are the networks of the server's own cards, without those of containers and machines.
func (*Linux) Home() (out []netip.Prefix) {
	is, _ := net.Interfaces()
	for _, i := range is {
		if i.Flags&net.FlagUp == 0 || i.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 {
			continue
		}
		inner := false
		for _, p := range []string{"docker", "virbr", "br-", "veth", "vnet", "wg0", Link} {
			inner = inner || strings.HasPrefix(i.Name, p)
		}
		as, _ := i.Addrs()
		for _, a := range as {
			if p, err := netip.ParsePrefix(a.String()); err == nil && !inner && !p.Addr().IsLinkLocalUnicast() {
				out = append(out, p.Masked())
			}
		}
	}
	return out
}

func (l *Linux) State() string {
	b, err := os.ReadFile(filepath.Join(l.Dir, "state"))
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

func (*Linux) Forward(six bool) error {
	for _, f := range []string{"/proc/sys/net/ipv4/ip_forward", "/proc/sys/net/ipv6/conf/all/forwarding"}[:map[bool]int{false: 1, true: 2}[six]] {
		b, err := os.ReadFile(f)
		if os.IsNotExist(err) || strings.TrimSpace(string(b)) == "1" {
			continue // IPv6 can be off altogether
		}
		if err := os.WriteFile(f, []byte("1"), 0o644); err != nil {
			return err
		}
	}
	return nil
}
