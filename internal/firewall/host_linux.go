package firewall

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
)

// Linux is the running system.
type Linux struct{}

func (Linux) Apply(rules string) error {
	c := exec.Command("nft", "-f", "-")
	c.Stdin = strings.NewReader(rules)
	if out, err := c.CombinedOutput(); err != nil {
		return errors.New("nft: " + strings.TrimSpace(string(out)+" "+err.Error()))
	}
	return nil
}

// Emergency is there after somebody at the server's own screen has switched the firewall off.
// It's gone with the next change of the settings, or with a restart.
const Emergency = "/run/arknas/firewall-off"

func (Linux) Paused() bool { _, err := os.Stat(Emergency); return err == nil }
func (Linux) Resume()      { os.Remove(Emergency) }

func (Linux) There() bool {
	return exec.Command("nft", "list", "table", "inet", "arknas_firewall").Run() == nil
}

// groups are of containers, and of Docker, which passes some connections on to them.
var groups = []string{"docker.slice", "system.slice/arknas-docker.service"}

func (Linux) World() (near []netip.Prefix, there []string, mark string) {
	for _, g := range groups {
		var st syscall.Stat_t
		if syscall.Stat("/sys/fs/cgroup/"+g, &st) == nil {
			there = append(there, g)
			mark += fmt.Sprintf("\n# %s %d", g, st.Ino)
		}
	}
	is, _ := net.Interfaces()
	for _, i := range is {
		if i.Flags&net.FlagUp == 0 || i.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 {
			continue
		}
		as, _ := i.Addrs()
		for _, a := range as {
			if p, err := netip.ParsePrefix(a.String()); err == nil && p.Bits() < p.Addr().BitLen() {
				near = append(near, p.Masked())
			}
		}
	}
	slices.SortFunc(near, func(a, b netip.Prefix) int { return strings.Compare(a.String(), b.String()) })
	return slices.Compact(near), there, mark
}

// Off removes the rules without the service, for somebody at the server's own screen.
func Off() error {
	if os.Geteuid() != 0 {
		return errors.New("only root can do this")
	}
	return errors.Join(Linux{}.Apply(Settings{Off: true}.Rules(World{})), os.WriteFile(Emergency, nil, 0o600))
}
