package network

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

func number(f string) uint64 { n, _ := strconv.ParseUint(word(f), 10, 64); return n }

// State is what the kernel says about a device.
func (Linux) State(device string) State {
	d := "/sys/class/net/" + device
	s := State{Addresses: []string{}, Received: number(d + "/statistics/rx_bytes"), Sent: number(d + "/statistics/tx_bytes")}
	i, err := net.InterfaceByName(device)
	if err != nil {
		return s
	}
	s.Up, s.MTU = word(d+"/carrier") == "1", i.MTU
	as, _ := i.Addrs()
	for _, a := range as {
		if n, ok := a.(*net.IPNet); ok && !n.IP.IsLinkLocalUnicast() {
			s.Addresses = append(s.Addresses, n.String())
		}
	}
	return s
}

// Details asks the card and its driver.
func (Linux) Details(c Card) Details {
	d := "/sys/class/net/" + c.Name
	n := func(s string) uint64 { return number(d + "/statistics/" + s) }
	x := Details{MAC: c.MAC, Name: c.Name, Driver: c.Model, Mbit: c.Mbit, MTU: int(number(d + "/mtu")), BadIn: n("rx_errors"), BadOut: n("tx_errors"), LostIn: n("rx_dropped") + n("rx_missed_errors"), LostOut: n("tx_dropped")}
	if s := word(d + "/duplex"); s == "full" || s == "half" {
		x.Duplex = s
	}
	if at, err := filepath.EvalSymlinks(d + "/device"); err == nil {
		out, _ := exec.Command("lspci", "-s", filepath.Base(at), "-mm").Output()
		if f := strings.Split(string(out), `"`); len(f) > 5 {
			x.Maker, x.Product = f[3], f[5]
		} else { // one at USB
			x.Maker, x.Product = word(filepath.Dir(at)+"/manufacturer"), word(filepath.Dir(at)+"/product")
		}
	}
	out, _ := exec.Command("ethtool", "-i", c.Name).Output()
	for l := range strings.Lines(string(out)) {
		if v, ok := strings.CutPrefix(strings.TrimSpace(l), "firmware-version: "); ok && v != "N/A" {
			x.Firmware = v
		}
	}
	out, _ = exec.Command("ethtool", c.Name).Output()
	x.abilities(string(out))
	return x
}

// Routes is the kernel's table, with those of the VPN's and Tailscale's own tables.
func (Linux) Routes() []byte {
	var out []string
	for _, six := range []string{"-4", "-6"} {
		b, _ := exec.Command("ip", six, "-json", "route", "show", "table", "all").Output()
		if s := strings.TrimSpace(string(b)); len(s) > 2 && s[0] == '[' {
			out = append(out, strings.TrimSpace(s[1:len(s)-1]))
		}
	}
	out = slices.DeleteFunc(out, func(s string) bool { return s == "" })
	return []byte("[" + strings.Join(out, ",") + "]")
}

// Servers are the name servers that are asked now.
func (Linux) Servers() []string {
	out := []string{}
	b, _ := os.ReadFile("/run/systemd/resolve/resolv.conf")
	for l := range strings.Lines(string(b)) {
		if f := strings.Fields(l); len(f) > 1 && f[0] == "nameserver" && !slices.Contains(out, f[1]) {
			out = append(out, f[1])
		}
	}
	return out
}

// Ask tries a name server. One that answers that there is no such name works.
func (Linux) Ask(server, name string) Asked {
	a, err := netip.ParseAddr(server)
	if err != nil {
		return Asked{Server: server, Why: "this isn't an address"}
	}
	r := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, kind, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, kind, netip.AddrPortFrom(a, 53).String())
	}}
	ctx, done := context.WithTimeout(context.Background(), 5*time.Second)
	defer done()
	began := time.Now()
	_, err = r.LookupHost(ctx, strings.TrimSuffix(name, ".")+".")
	x := Asked{Server: server, Works: true, Millis: max(1, int(time.Since(began).Milliseconds()))}
	var no *net.DNSError
	if err != nil && (!errors.As(err, &no) || !no.IsNotFound) {
		x = Asked{Server: server, Why: "it doesn't answer"}
		if no != nil && !no.IsTimeout && strings.Contains(no.Err, "refused") {
			x.Why = "there is no name server at this address"
		} else if no != nil && !no.IsTimeout {
			x.Why = "it answers, but couldn't look up the name: " + no.Err
		}
	}
	return x
}

func (Linux) Answer(rules string) error {
	c := exec.Command("nft", "-f", "-")
	c.Stdin = strings.NewReader(rules)
	if out, err := c.CombinedOutput(); err != nil {
		return errors.New("nft: " + strings.TrimSpace(string(out)+" "+err.Error()))
	}
	return nil
}

// Open removes the limits, for somebody at the server's own screen.
func Open() error { return Linux{}.Answer(clearRules) }
