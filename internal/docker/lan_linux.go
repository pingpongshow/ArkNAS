package docker

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"arrayinspect/internal/mnt"
)

// Lans looks at the server's own connections, but not at those of containers and machines.
func (l *Linux) Lans() []Lan {
	var as []struct {
		Name  string `json:"ifname"`
		Infos []struct {
			Family  string
			Local   string
			Prefix  int `json:"prefixlen"`
			Scope   string
			Dynamic bool
		} `json:"addr_info"`
	}
	var rs []struct{ Dst, Gateway, Dev string }
	s, _ := run("ip", "-j", "-4", "addr", "show", "up")
	json.Unmarshal([]byte(s), &as)
	s, _ = run("ip", "-j", "-4", "route", "show", "default")
	json.Unmarshal([]byte(s), &rs)
	near := neighbours("/proc/net/arp")
	var out []Lan
	for _, a := range as {
		if a.Name == "lo" || slices.ContainsFunc([]string{"docker", "virbr", "br-", "veth", "wg", "tailscale", "vnet", "tun"}, func(p string) bool { return strings.HasPrefix(a.Name, p) }) {
			continue
		}
		for _, i := range a.Infos {
			if i.Family != "inet" || i.Scope != "global" {
				continue
			}
			x := Lan{Name: a.Name, Address: i.Local + "/" + strconv.Itoa(i.Prefix), Router: i.Dynamic, Near: []string{}}
			if _, err := os.Stat("/sys/class/net/" + a.Name + "/wireless"); err == nil {
				x.Air = true
			}
			for _, r := range rs {
				if r.Dev == a.Name && x.Gateway == "" {
					x.Gateway = r.Gateway
				}
			}
			x.Near = append(x.Near, near[a.Name]...)
			out = append(out, x)
			break
		}
	}
	return out
}

// neighbours are the devices that the kernel has heard of, by connection.
func neighbours(file string) map[string][]string {
	b, _ := os.ReadFile(file)
	out := map[string][]string{}
	for l := range strings.Lines(string(b)) {
		w := strings.Fields(l)
		if len(w) < 6 || net.ParseIP(w[0]) == nil || w[3] == "00:00:00:00:00:00" {
			continue
		}
		out[w[5]] = append(out[w[5]], w[0])
	}
	return out
}

// Our own connections begin with this. The rest of the system leaves such names alone, because
// Docker's own begin the same.
const wayName = "docker-way"

// ownAddress is the server's IPv4 address on a connection, or "".
func ownAddress(p *net.Interface) string {
	as, _ := p.Addrs()
	for _, a := range as {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && n.IP.IsGlobalUnicast() {
			return n.IP.String()
		}
	}
	return ""
}

// Reached looks whether the ways are there, up, and lead to each container from the server's
// present address.
func (l *Linux) Reached(ways []Way) bool {
	for _, w := range ways {
		p, err := net.InterfaceByName(w.Parent)
		if err != nil {
			return false
		}
		own := ownAddress(p)
		if own == "" {
			continue // nothing can be made yet
		}
		name := fmt.Sprint(wayName, p.Index)
		if i, err := net.InterfaceByName(name); err != nil || i.Flags&net.FlagUp == 0 {
			return false
		}
		var rs []struct{ Dst, Prefsrc string }
		s, err := run("ip", "-j", "-4", "route", "show", "dev", name)
		if err != nil || json.Unmarshal([]byte(s), &rs) != nil {
			return false
		}
		for _, a := range w.To {
			if a != own && !slices.ContainsFunc(rs, func(r struct{ Dst, Prefsrc string }) bool {
				return strings.TrimSuffix(r.Dst, "/32") == a && r.Prefsrc == own
			}) {
				return false
			}
		}
	}
	return true
}

// Reach gives the server a second connection of the same kind as that of the containers. Only
// what goes to them takes it.
func (l *Linux) Reach(ways []Way) error {
	var bad []error
	keep := map[string]bool{}
	for _, w := range ways {
		p, err := net.InterfaceByName(w.Parent)
		if err != nil {
			bad = append(bad, fmt.Errorf("the connection %s isn't there", w.Parent))
			continue
		}
		own := ownAddress(p)
		if own == "" {
			continue // the server itself has no address there (yet), so its other way is the right one
		}
		name := fmt.Sprint(wayName, p.Index)
		keep[name] = true
		kind := w.Driver
		if was, err := run("ip", "-d", "-o", "link", "show", name); err != nil || !strings.Contains(was, kind) {
			run("ip", "link", "delete", name)
			mode := "bridge"
			if kind == "ipvlan" {
				mode = "l2"
			}
			if _, err := run("ip", "link", "add", name, "link", w.Parent, "type", kind, "mode", mode); err != nil {
				bad = append(bad, err)
				continue
			}
		}
		// It only answers who is reached through it, so that other devices go on using the usual one.
		os.WriteFile("/proc/sys/net/ipv4/conf/"+name+"/arp_filter", []byte("1"), 0o644)
		os.WriteFile("/proc/sys/net/ipv6/conf/"+name+"/disable_ipv6", []byte("1"), 0o644)
		if kind == "ipvlan" { // this kind only takes what is for an address of its own
			run("ip", "addr", "replace", own+"/32", "dev", name, "noprefixroute")
		}
		if _, err := run("ip", "link", "set", name, "up"); err != nil {
			bad = append(bad, err)
			continue
		}
		var rs []struct{ Dst string }
		s, _ := run("ip", "-j", "-4", "route", "show", "dev", name)
		json.Unmarshal([]byte(s), &rs)
		for _, r := range rs {
			if !slices.Contains(w.To, strings.TrimSuffix(r.Dst, "/32")) {
				run("ip", "route", "delete", r.Dst, "dev", name)
			}
		}
		for _, a := range w.To {
			if _, err := netip.ParseAddr(a); err == nil && a != own {
				if _, err := run("ip", "route", "replace", a+"/32", "dev", name, "src", own); err != nil {
					bad = append(bad, err)
				}
			}
		}
	}
	is, _ := net.Interfaces()
	for _, i := range is {
		if strings.HasPrefix(i.Name, wayName) && !keep[i.Name] {
			if _, err := run("ip", "link", "delete", i.Name); err != nil {
				bad = append(bad, err)
			}
		}
	}
	return errors.Join(bad...)
}

// Files reads what is there of these.
func (l *Linux) Files(dir string, names []string) (map[string]string, error) {
	if !within(filepath.Clean(dir), "/mnt") {
		return nil, fmt.Errorf("%s isn't below /mnt", dir)
	}
	if ok, why := l.Ready(filepath.Clean(dir)); !ok {
		return nil, fmt.Errorf("%s can't be used: %s", dir, why)
	}
	out := map[string]string{}
	for _, n := range names {
		f, err := mnt.Straight(filepath.Join(dir, n))
		if errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return nil, err
		}
		i, err := f.Stat()
		if err == nil && !i.Mode().IsRegular() {
			err = fmt.Errorf("%s isn't a usual file", n)
		}
		var b []byte
		if err == nil { // what is held can't be exchanged any more
			var r *os.File
			if r, err = os.Open("/proc/self/fd/" + strconv.Itoa(int(f.Fd()))); err == nil {
				b, err = io.ReadAll(io.LimitReader(r, longest+1))
				r.Close()
			}
		}
		f.Close()
		if err != nil {
			return nil, err
		}
		if len(b) > longest {
			return nil, fmt.Errorf("%s is too long", n)
		}
		out[n] = string(b)
	}
	return out, nil
}
