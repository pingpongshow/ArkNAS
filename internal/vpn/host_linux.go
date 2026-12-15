package vpn

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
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

// Linux is the running system.
type Linux struct{ Run string } // a folder that only root can read

func run(in string, name string, args ...string) (string, error) {
	c := exec.Command(name, args...)
	if in != "" {
		c.Stdin = strings.NewReader(in)
	}
	var bad bytes.Buffer
	c.Stderr = &bad
	out, err := c.Output()
	if err != nil {
		return "", fmt.Errorf("%s: %s", name, strings.TrimSpace(bad.String()+" "+err.Error()))
	}
	return string(out), nil
}

// ip runs the program ip with words that are separated by spaces.
func ip(six bool, f string, a ...any) (string, error) {
	return run("", "ip", append([]string{map[bool]string{false: "-4", true: "-6"}[six]}, strings.Fields(fmt.Sprintf(f, a...))...)...)
}

var ourCard = regexp.MustCompile(`^wg[0-9]$`)

func there() (out []string) {
	is, _ := net.Interfaces()
	for _, i := range is {
		if ourCard.MatchString(i.Name) {
			out = append(out, i.Name)
		}
	}
	return out
}

func (l Linux) Up(c Config, near, home []netip.Prefix) (map[string]string, error) {
	why, cards := map[string]string{}, c.Cards()
	var bad []error
	// The rules come first, so that nothing goes through before they are there.
	if len(cards) > 0 || len(c.Tunnels) > 0 {
		if _, err := run(c.Rules(near, home), "nft", "-f", "-"); err != nil {
			return why, err
		}
	}
	if err := l.ways(c); err != nil {
		return why, err
	}
	for _, x := range cards {
		if err := l.card(x, why); err != nil {
			bad = append(bad, err)
		}
	}
	for _, n := range there() {
		if !slices.ContainsFunc(cards, func(x Card) bool { return x.Link == n }) {
			_, err := run("", "ip", "link", "delete", n)
			bad = append(bad, err)
		}
	}
	if len(cards) == 0 && len(c.Tunnels) == 0 {
		if _, err := run("", "nft", "list", "table", "inet", "arknas_vpn"); err == nil {
			_, err := run("", "nft", "delete", "table", "inet", "arknas_vpn")
			bad = append(bad, err)
		}
		docker(false)
		return why, errors.Join(bad...)
	}
	four, six := c.Forwards()
	if four {
		bad = append(bad, sys("net/ipv4/ip_forward", "1"))
	}
	if six {
		bad = append(bad, sys("net/ipv6/conf/all/forwarding", "1"))
	}
	for _, t := range c.Tunnels {
		if t.Whole && t.On { // so that marked answers of the other side aren't taken for forged ones
			bad = append(bad, sys("net/ipv4/conf/all/src_valid_mark", "1"))
		}
	}
	return why, errors.Join(append(bad, docker(true))...)
}

func sys(name, value string) error {
	f := "/proc/sys/" + name
	if b, _ := os.ReadFile(f); strings.TrimSpace(string(b)) == value {
		return nil
	}
	return os.WriteFile(f, []byte(value), 0o644)
}

// card makes one of them, or changes it. Connections go on.
func (l Linux) card(x Card, why map[string]string) error {
	if !slices.Contains(there(), x.Link) {
		if _, err := run("", "ip", "link", "add", x.Link, "type", "wireguard"); err != nil {
			return err
		}
	}
	conf := x.Conf
	for _, name := range x.Names {
		if to, err := l.find(name); err != nil {
			why[x.Link] = "the other side (" + name + ") can't be found now: " + err.Error()
			conf = strings.Replace(conf, "Endpoint = "+name+"\n", "", 1)
		} else {
			conf = strings.Replace(conf, "Endpoint = "+name+"\n", "Endpoint = "+to+"\n", 1)
		}
	}
	f := filepath.Join(l.Run, x.Link+".conf")
	if err := os.WriteFile(f, []byte(conf), 0o600); err != nil {
		return err
	}
	defer os.Remove(f)
	if _, err := run("", "wg", "syncconf", x.Link, f); err != nil {
		return err
	}
	have := map[string]bool{}
	if n, err := net.InterfaceByName(x.Link); err == nil {
		as, _ := n.Addrs()
		for _, a := range as {
			if p, err := netip.ParsePrefix(a.String()); err == nil && !p.Addr().IsLinkLocalUnicast() {
				have[p.String()] = true
			}
		}
	}
	same := len(have) == len(x.Addresses)
	for _, a := range x.Addresses {
		p, err := netip.ParsePrefix(a)
		same = same && err == nil && have[p.String()]
	}
	if !same {
		if _, err := run("", "ip", "address", "flush", "dev", x.Link); err != nil {
			return err
		}
		for _, a := range x.Addresses {
			if _, err := run("", "ip", "address", "add", a, "dev", x.Link); err != nil {
				return err
			}
		}
	}
	if _, err := run("", "ip", "link", "set", x.Link, "mtu", strconv.Itoa(x.MTU), "up"); err != nil {
		return err
	}
	// 77 is our own sign on routes, so that old ones are found.
	for _, six := range []bool{false, true} {
		var want []string
		for _, r := range x.Routes {
			if p, err := netip.ParsePrefix(r); err == nil && p.Addr().Is6() == six {
				want = append(want, p.String())
			}
		}
		out, _ := ip(six, "route show dev %s proto 77 table main", x.Link)
		for _, line := range strings.Split(out, "\n") {
			if f := strings.Fields(line); len(f) > 0 && !slices.ContainsFunc(want, func(w string) bool {
				return w == f[0] || strings.TrimSuffix(strings.TrimSuffix(w, "/32"), "/128") == f[0]
			}) {
				ip(six, "route del %s dev %s proto 77 table main", f[0], x.Link)
			}
		}
		for _, w := range want {
			if _, err := ip(six, "route replace %s dev %s proto 77 table main", w, x.Link); err != nil {
				return err
			}
		}
	}
	if x.Table != 0 {
		if _, err := ip(false, "route replace default dev %s table %d", x.Link, x.Table); err != nil {
			return err
		}
		if strings.Contains(x.Conf, "::/0") {
			if _, err := ip(true, "route replace default dev %s table %d metric 10", x.Link, x.Table); err != nil {
				why[x.Link] = "IPv6 doesn't go through it: " + err.Error()
			}
		}
	}
	if len(x.DNS) > 0 {
		_, err1 := run("", "resolvectl", append([]string{"dns", x.Link}, x.DNS...)...)
		_, err2 := run("", "resolvectl", "domain", x.Link, "~.")
		return errors.Join(err1, err2)
	}
	run("", "resolvectl", "revert", x.Link)
	return nil
}

// ways puts the rules and the tables of providers in place. It's no work if they are.
func (l Linux) ways(c Config) error {
	tables := c.Tables()
	for _, t := range tables {
		for _, six := range []bool{false, true} {
			if _, err := ip(six, "route replace unreachable default metric 4000000 table %d", t); err != nil {
				return err
			}
		}
	}
	for _, six := range []bool{false, true} {
		want := map[string]bool{}
		for _, w := range c.Ways() {
			if w.Six == six {
				want[fmt.Sprintf("%d: %s", w.Priority, w.Match)] = true
			}
		}
		out, err := ip(six, "rule show")
		if err != nil {
			return err
		}
		for _, line := range strings.Split(out, "\n") {
			line = strings.Join(strings.Fields(line), " ")
			n, _, _ := strings.Cut(line, ":")
			p, _ := strconv.Atoi(n)
			if p < firstWay || p >= 5200 && p < wholeWay || p > lastWay {
				continue
			}
			if want[line] {
				delete(want, line)
			} else if _, err := ip(six, "rule del priority %d", p); err != nil {
				return err
			}
		}
		for w := range want {
			n, match, _ := strings.Cut(w, ": ")
			if _, err := ip(six, "rule add priority %s %s", n, match); err != nil {
				return err
			}
		}
	}
	for i := 1; i <= mostTunnels; i++ {
		if t := 5100 + i; !slices.Contains(tables, t) {
			ip(false, "route flush table %d", t)
			ip(true, "route flush table %d", t)
		}
	}
	return nil
}

// Docker drops what isn't for its containers. Our own rules have judged these before.
func docker(on bool) error {
	for _, program := range []string{"iptables", "ip6tables"} {
		if _, err := run("", program, "-n", "-L", "DOCKER-USER"); err != nil {
			continue // Docker doesn't run
		}
		for _, r := range [][]string{{"-i", "wg+", "-j", "ACCEPT"}, {"-o", "wg+", "-j", "ACCEPT"}} {
			_, missing := run("", program, append([]string{"-C", "DOCKER-USER"}, r...)...)
			what := "-I"
			if !on {
				what = "-D"
			}
			if on == (missing != nil) {
				if _, err := run("", program, append([]string{what, "DOCKER-USER"}, r...)...); err != nil && on {
					return err
				}
			}
		}
	}
	return nil
}

func (l Linux) Hold(c Config) error { return errors.Join(l.ways(c), docker(true)) }

func (Linux) Dump(link string) (string, error) { return run("", "wg", "show", link, "dump") }

func nets(skip ...string) (out []netip.Prefix) {
	is, _ := net.Interfaces()
	for _, i := range is {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagLoopback != 0 || slices.ContainsFunc(skip, func(s string) bool { return strings.HasPrefix(i.Name, s) }) {
			continue
		}
		as, _ := i.Addrs()
		for _, a := range as {
			if p, err := netip.ParsePrefix(a.String()); err == nil && !p.Addr().IsLinkLocalUnicast() && !slices.Contains(out, p.Masked()) {
				out = append(out, p.Masked())
			}
		}
	}
	slices.SortFunc(out, func(a, b netip.Prefix) int { return strings.Compare(a.String(), b.String()) })
	return out
}

func (Linux) Near() []netip.Prefix { return nets("wg") }
func (Linux) Home() []netip.Prefix {
	return nets("wg", "docker", "virbr", "br-", "veth", "vnet", "tailscale")
}

// servers are the home's own name servers. Those of a provider aren't among them, because its
// name has to be found while the tunnel doesn't work.
func servers() (out []string) {
	b, _ := os.ReadFile("/run/systemd/resolve/resolv.conf")
	theirs := ""
	for _, n := range there() {
		s, _ := run("", "resolvectl", "dns", n)
		theirs += s
	}
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) == 2 && f[0] == "nameserver" {
			if a, err := netip.ParseAddr(f[1]); err == nil && !a.IsLoopback() && !slices.Contains(strings.Fields(theirs), f[1]) {
				out = append(out, f[1])
			}
		}
	}
	return out
}

func (Linux) DNS() string {
	for _, s := range servers() {
		if a, err := netip.ParseAddr(s); err == nil && a.Is4() {
			return s
		}
	}
	return ""
}

// past is for connections that never go through a tunnel.
var past = net.Dialer{Timeout: 3 * time.Second, Control: func(_, _ string, c syscall.RawConn) (err error) {
	n, _ := strconv.ParseInt(mark, 0, 32)
	if e := c.Control(func(fd uintptr) { err = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_MARK, int(n)) }); e != nil {
		return e
	}
	return err
}}

func (Linux) Find(ctx context.Context, name string) ([]string, error) {
	ctx, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	list := servers()
	if len(list) == 0 {
		return nil, errors.New("there is no name server")
	}
	next := 0
	r := net.Resolver{PreferGo: true, Dial: func(ctx context.Context, kind, _ string) (net.Conn, error) {
		next++
		return past.DialContext(ctx, kind, net.JoinHostPort(list[(next-1)%len(list)], "53"))
	}}
	return r.LookupHost(ctx, strings.TrimSuffix(name, ".")+".")
}

// found keeps the last good answers, for when no name server answers.
var found sync.Map

// find turns a name with a port into an address with it. IPv4 is preferred, because more homes have it.
func (l Linux) find(to string) (string, error) {
	host, port, err := net.SplitHostPort(to)
	if err != nil {
		return "", err
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return to, nil
	}
	as, err := l.Find(context.Background(), host)
	if err != nil || len(as) == 0 {
		if was, ok := found.Load(to); ok {
			return was.(string), nil
		}
		return "", errors.Join(err, map[bool]error{true: errors.New("the name leads nowhere")}[err == nil])
	}
	best := as[0]
	if i := slices.IndexFunc(as, func(s string) bool { return !strings.Contains(s, ":") }); i >= 0 {
		best = as[i]
	}
	best = net.JoinHostPort(best, port)
	found.Store(to, best)
	return best, nil
}

func (l Linux) Call(x Card) error {
	var bad []error
	for key, name := range x.Names {
		to, err := l.find(name)
		if err == nil {
			_, err = run("", "wg", "set", x.Link, "peer", key, "endpoint", to)
		}
		bad = append(bad, err)
	}
	return errors.Join(bad...)
}

// Outside asks how the home looks from the internet.
func (l Linux) Outside(ctx context.Context) (four, six string, err error) {
	ctx, stop := context.WithTimeout(ctx, 12*time.Second)
	defer stop()
	ask := func(kind string) (string, error) {
		last := errors.New("nobody on the internet answered")
		for _, h := range Helpers {
			host, port, _ := net.SplitHostPort(h)
			as, err := l.Find(ctx, host)
			if err != nil {
				last = err
				continue
			}
			for _, a := range as {
				if strings.Contains(a, ":") != (kind == "udp6") {
					continue
				}
				c, err := past.DialContext(ctx, kind, net.JoinHostPort(a, port))
				if err != nil {
					last = err
					break
				}
				q, b := stunAsk(), make([]byte, 1500)
				for range 2 {
					c.SetDeadline(time.Now().Add(time.Second))
					if _, err = c.Write(q); err != nil {
						last = err
						break
					}
					if n, err := c.Read(b); err == nil {
						if at, ok := stunAnswer(q, b[:n]); ok {
							c.Close()
							return at.Unmap().String(), nil
						}
					}
				}
				c.Close()
				break
			}
		}
		return "", last
	}
	four, err = ask("udp4")
	if six, _ = ask("udp6"); six != "" {
		err = nil
	}
	return four, six, err
}
