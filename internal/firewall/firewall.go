// Package firewall decides which computers may reach the server itself. What containers
// offer is another matter: their owner has chosen each port of theirs, so anybody whom the
// router lets through may use those.
package firewall

import (
	"cmp"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
)

// Port is one that the owner opens for a program of their own.
type Port struct {
	Port     int    `toml:"port" json:"port"`
	To       int    `toml:"to,omitempty" json:"to,omitempty"` // the last one, for several
	Protocol string `toml:"protocol" json:"protocol"`         // "tcp" or "udp"
	What     string `toml:"what,omitempty" json:"what,omitempty"`
}

// Settings are what people choose.
type Settings struct {
	Off      bool     `toml:"off" json:"off"`
	Everyone bool     `toml:"everyone" json:"everyone"`                     // computers from the internet too, if the router lets them through
	Networks []string `toml:"networks,omitempty" json:"networks,omitempty"` // others that count as the home's
	Ports    []Port   `toml:"port,omitempty" json:"ports,omitempty"`
}

// Service is something that the server offers.
type Service struct {
	What  string   `json:"what"`
	Ports []string `json:"ports"` // such as "tcp 445"
	All   bool     `json:"all"`   // everybody reaches it, not only the home
}

// own are the server's. A port at which nothing listens is as good as closed, so it doesn't
// matter here whether a service is on.
func own(w World, s Settings) []Service {
	out := []Service{
		{"The server's pages", []string{"tcp 80", "tcp 443"}, false},
		{"Command line (SSH)", []string{"tcp " + strconv.Itoa(cmp.Or(w.SSH, 22))}, false},
		{"Shares for Windows and Mac (SMB)", []string{"tcp 139", "tcp 445"}, false},
		{"Shares for Linux (NFS)", []string{"tcp 111", "udp 111", "tcp 2049", "tcp 20048-20050", "udp 20048-20050"}, false},
		{"Being found in the network", []string{"udp 5353", "tcp 5355", "udp 5355", "udp 3702", "tcp 5357"}, false},
		{"Battery backup for other computers", []string{"tcp 3493"}, false},
	}
	if w.Home > 0 {
		out = append(out, Service{"The home page", []string{"tcp " + strconv.Itoa(w.Home)}, false})
	}
	if w.Logs > 0 {
		p := strconv.Itoa(w.Logs)
		out = append(out, Service{"Logs of other devices", []string{"udp " + p, "tcp " + p}, false})
	}
	if w.VPN > 0 {
		out = append(out, Service{"VPN", []string{"udp " + strconv.Itoa(w.VPN)}, true})
	}
	if w.Tailscale {
		out = append(out, Service{"Tailscale", []string{"udp " + strconv.Itoa(cmp.Or(w.Tail.Port, 41641))}, true})
		if w.Tail.Relay > 0 {
			out = append(out, Service{"Relay for your devices (Tailscale)", []string{"udp " + strconv.Itoa(w.Tail.Relay)}, true})
		}
	}
	if len(w.Screens) > 0 {
		v := Service{"Screens of virtual machines (VNC)", nil, false}
		for _, p := range w.Screens {
			v.Ports = append(v.Ports, "tcp "+strconv.Itoa(p))
		}
		out = append(out, v)
	}
	for _, p := range s.Ports {
		w := p.What
		if w == "" {
			w = "Opened by you"
		}
		out = append(out, Service{w, []string{p.String()}, false})
	}
	return out
}

func (p Port) String() string {
	if p.To > p.Port {
		return fmt.Sprintf("%s %d-%d", p.Protocol, p.Port, p.To)
	}
	return fmt.Sprintf("%s %d", p.Protocol, p.Port)
}

// home are networks that the internet can't come from.
var home = []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "169.254.0.0/16", "fe80::/10", "fc00::/7"}

// World is what the rules depend on, besides the settings.
type World struct {
	Logs      int            // the port for logs of other devices, or 0
	Near      []netip.Prefix // networks that the server's cards are in
	VPN       int            // its port, or 0
	Tailscale bool           // it's switched on
	Tail      Tail           // how it's set
	Home      int            // the home page's port, or 0
	SSH       int            // its port, or 0 for the usual one
	Screens   []int          // ports of virtual machines' screens
	Groups    []string       // of programs whose ports are open to everybody, such as "docker.slice"
}

// Tail is what the settings of Tailscale say about this server's ports.
type Tail struct {
	Port   int      // its own, or 0 for the usual one
	Relay  int      // where it helps other devices to connect, or 0
	Closed []string // "pages", "shares" and "ssh" can't be reached by it
}

// closed are the rules for what other devices mustn't reach by Tailscale.
func (w World) closed() (out []string) {
	if !w.Tailscale {
		return nil
	}
	ports := map[string][]string{"pages": {"80", "443"}, "ssh": {strconv.Itoa(cmp.Or(w.SSH, 22))}, "shares": {"111", "139", "445", "2049", "20048-20050"}}
	if w.Home > 0 {
		ports["pages"] = append(ports["pages"], strconv.Itoa(w.Home))
	}
	for _, c := range w.Tail.Closed {
		for _, kind := range []string{"tcp", "udp"} {
			if len(ports[c]) > 0 && (kind == "tcp" || c == "shares") {
				out = append(out, fmt.Sprintf(`iifname "tailscale0" %s dport { %s } reject`, kind, strings.Join(ports[c], ", ")))
			}
		}
	}
	return out
}

// Valid checks settings, and makes them tidy.
func (s *Settings) Valid() error {
	if len(s.Networks) > 100 || len(s.Ports) > 100 {
		return fmt.Errorf("that's too many")
	}
	for i, n := range s.Networks {
		n = strings.TrimSpace(n)
		p, err := netip.ParsePrefix(n)
		if a, e := netip.ParseAddr(n); e == nil && a.Zone() == "" {
			a = a.Unmap()
			p, err = netip.PrefixFrom(a, a.BitLen()), nil
		}
		if err != nil || p.Addr().Is4In6() {
			return fmt.Errorf("%q is no network. Write it like 198.51.100.0/24", n)
		}
		if p.Bits() == 0 {
			return fmt.Errorf("%s is the whole internet. If you want that, let everybody in", n)
		}
		s.Networks[i] = p.Masked().String()
	}
	slices.Sort(s.Networks)
	s.Networks = slices.Compact(s.Networks)
	for i := range s.Ports {
		p := &s.Ports[i]
		if p.To == p.Port {
			p.To = 0
		}
		if p.Port < 1 || p.Port > 65535 || p.To != 0 && (p.To < p.Port || p.To > 65535) {
			return fmt.Errorf("a port is a number from 1 to 65535")
		}
		if p.Protocol != "tcp" && p.Protocol != "udp" {
			return fmt.Errorf("choose tcp or udp")
		}
		if p.What = strings.TrimSpace(p.What); len(p.What) > 100 {
			return fmt.Errorf("the description is too long")
		}
	}
	return nil
}

func (s Settings) nets(w World) (out []netip.Prefix) {
	for _, n := range home {
		out = append(out, netip.MustParsePrefix(n))
	}
	if w.Tailscale { // its devices have these addresses
		out = append(out, netip.MustParsePrefix("100.64.0.0/10"))
	}
	for _, n := range s.Networks {
		if p, err := netip.ParsePrefix(n); err == nil {
			out = append(out, p)
		}
	}
	for _, p := range w.Near { // some homes have addresses of the internet
		if p.Bits() > 0 {
			out = append(out, p.Masked())
		}
	}
	return out
}

// Lets says whether a computer may reach the server's pages.
func (s Settings) Lets(a netip.Addr, w World) bool {
	a = a.Unmap().WithZone("")
	return s.Off || s.Everyone || a.IsLoopback() || slices.ContainsFunc(s.nets(w), func(p netip.Prefix) bool { return p.Contains(a) })
}

// Rules are for nft. They replace the old ones in one step, so there's no moment without any.
func (s Settings) Rules(w World) string {
	clear := "add table inet arknas_firewall\ndelete table inet arknas_firewall\n"
	if s.Off {
		l := w.closed()
		if len(l) == 0 {
			return clear
		}
		return clear + "table inet arknas_firewall {\n\tchain input {\n\t\ttype filter hook input priority filter; policy accept;\n\t\tct state established,related accept\n\t\t" + strings.Join(l, "\n\t\t") + "\n\t}\n}\n"
	}
	var four, six []string
	for _, p := range s.nets(w) {
		if p.Addr().Is4() {
			four = append(four, p.String())
		} else {
			six = append(six, p.String())
		}
	}
	slices.Sort(four)
	slices.Sort(six)
	b := &strings.Builder{}
	line := func(f string, a ...any) { fmt.Fprintf(b, "\t\t"+f+"\n", a...) }
	b.WriteString(clear + "table inet arknas_firewall {\n")
	fmt.Fprintf(b, "\tset home4 {\n\t\ttype ipv4_addr; flags interval; auto-merge;\n\t\telements = { %s }\n\t}\n", strings.Join(slices.Compact(four), ", "))
	fmt.Fprintf(b, "\tset home6 {\n\t\ttype ipv6_addr; flags interval; auto-merge;\n\t\telements = { %s }\n\t}\n", strings.Join(slices.Compact(six), ", "))
	b.WriteString("\tchain input {\n\t\ttype filter hook input priority filter; policy drop;\n")
	line(`iifname "lo" accept`)
	line("ct state established,related accept")
	line("ct state invalid drop")
	for _, l := range w.closed() {
		line("%s", l)
	}
	line("meta l4proto { icmp, ipv6-icmp, igmp } accept")
	// Answers of the router, which may come before the server has an address.
	line("udp sport 67 udp dport 68 accept")
	line("ip6 saddr fe80::/10 udp sport 547 udp dport 546 accept")
	// Virtual machines get their addresses and names from the server.
	line(`iifname "virbr*" udp dport { 53, 67 } accept`)
	line(`iifname "virbr*" tcp dport 53 accept`)
	// Containers that use the server's own network, and those that Docker passes on itself.
	for _, g := range w.Groups {
		line("socket cgroupv2 level %d %q accept", strings.Count(g, "/")+1, g)
	}
	ports := map[string][]string{}
	for _, x := range own(w, s) {
		for _, p := range x.Ports {
			kind, n, _ := strings.Cut(p, " ")
			if x.All {
				line("%s dport %s accept", kind, n)
			} else if !slices.Contains(ports[kind], n) {
				ports[kind] = append(ports[kind], n)
			}
		}
	}
	for _, kind := range []string{"tcp", "udp"} {
		to := strings.Join(ports[kind], ", ")
		if s.Everyone {
			line("%s dport { %s } accept", kind, to)
			continue
		}
		line("%s dport { %s } ip saddr @home4 accept", kind, to)
		line("%s dport { %s } ip6 saddr @home6 accept", kind, to)
	}
	// Who uses a closed port from home is told at once, instead of waiting.
	line("ip saddr @home4 reject")
	line("ip6 saddr @home6 reject")
	b.WriteString("\t}\n}\n")
	return b.String()
}

// Reserved are the ports of the server's own services, "tcp 80": "The server's pages". Those
// that are switched off count too, and their usual ports as well as those that are set, so
// that a program never takes a port that the server could need later.
func Reserved(w World) map[string]string {
	w.Tailscale = true
	w.Home, w.Logs, w.VPN = cmp.Or(w.Home, 8800), cmp.Or(w.Logs, 514), cmp.Or(w.VPN, 51820)
	for p := 5900; p <= 5999; p++ {
		w.Screens = append(w.Screens, p)
	}
	out := map[string]string{}
	put := func(l []Service) {
		for _, s := range l {
			for _, k := range s.Ports {
				proto, ports, _ := strings.Cut(k, " ")
				a, b, ok := strings.Cut(ports, "-")
				from, _ := strconv.Atoi(a)
				to := from
				if ok {
					to, _ = strconv.Atoi(b)
				}
				for p := from; p > 0 && p <= to && p < 65536; p++ {
					if k := proto + " " + strconv.Itoa(p); out[k] == "" {
						out[k] = s.What
					}
				}
			}
		}
	}
	put(own(w, Settings{}))
	// The usual ports, if others are set.
	put(own(World{SSH: 22, Home: 8800, Logs: 514, VPN: 51820, Tailscale: true}, Settings{}))
	for _, p := range []int{137, 138} {
		out["udp "+strconv.Itoa(p)] = "Shares for Windows and Mac (SMB)"
	}
	return out
}

// Reserved says which ports the server keeps for itself, with its settings now.
func (m *Manager) Reserved() map[string]string {
	var w World
	if m.VPN != nil {
		w.VPN = m.VPN()
	}
	if m.Home != nil {
		w.Home = m.Home()
	}
	if m.SSH != nil {
		w.SSH = m.SSH()
	}
	if m.Logs != nil {
		w.Logs = m.Logs()
	}
	if m.Tailscale != nil {
		_, w.Tail = m.Tailscale()
	}
	return Reserved(w)
}
