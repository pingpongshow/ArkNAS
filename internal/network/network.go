// Package network sets up the server's connections through systemd-networkd. A change is
// undone by itself if nobody confirms it soon, because a wrong one can cut off the very
// person who made it.
package network

import (
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Config is the whole network. Without one, every card asks the router for an address.
type Config struct {
	Links  []Link   `toml:"link" json:"links"`
	DNS    []string `toml:"dns,omitempty" json:"dns"` // instead of those that the router names
	Search []string `toml:"search,omitempty" json:"search"`
	Routes []Route  `toml:"route" json:"routes"`
	// Says are the owner's own words for connections, by the ID of their place.
	Says map[string]string `toml:"descriptions,omitempty" json:"descriptions,omitempty"`
	// Answers limits where the server's services can be reached.
	Answers Answers `toml:"answers,omitempty" json:"answers"`
}

// Link is a connection: one card, or several that work as one.
type Link struct {
	Cards  []string `toml:"cards" json:"cards"`                   // their hardware addresses, which never change
	Bond   string   `toml:"bond,omitempty" json:"bond,omitempty"` // how several work together, such as "active-backup"
	Bridge bool     `toml:"bridge" json:"bridge"`                 // virtual machines and containers can join it
	MTU    int      `toml:"mtu,omitempty" json:"mtu,omitempty"`   // size of the largest packet. 0 for the usual one
	WiFi   *WiFi    `toml:"wifi,omitempty" json:"wifi,omitempty"` // for a wireless card
	At     Address  `toml:"address" json:"address"`
	VLANs  []VLAN   `toml:"vlan" json:"vlans"`
}

// VLAN is a network that shares the cable with others, and has a number.
type VLAN struct {
	ID     int     `toml:"id" json:"id"`
	Bridge bool    `toml:"bridge" json:"bridge"`
	At     Address `toml:"address" json:"address"`
}

// Address is how the server is reached there.
type Address struct {
	Mode4    string `toml:"ipv4" json:"ipv4"`                                     // "dhcp" (the router says), "static" or "none"
	IP4      string `toml:"ipv4_address,omitempty" json:"ipv4_address,omitempty"` // such as "192.168.1.5/24"
	Gateway4 string `toml:"ipv4_gateway,omitempty" json:"ipv4_gateway,omitempty"`
	Mode6    string `toml:"ipv6" json:"ipv6"` // "auto", "static" or "none"
	IP6      string `toml:"ipv6_address,omitempty" json:"ipv6_address,omitempty"`
	Gateway6 string `toml:"ipv6_gateway,omitempty" json:"ipv6_gateway,omitempty"`
}

// Route is another way to some addresses.
type Route struct {
	To  string `toml:"to" json:"to"`   // such as "10.8.0.0/24"
	Via string `toml:"via" json:"via"` // an address that a connection reaches
	// Metric decides between two ways to the same addresses: the smaller one is used.
	Metric int `toml:"metric,omitempty" json:"metric,omitempty"`
}

// Bonds are the ways in which cards work together, with networkd's names.
var Bonds = []string{"active-backup", "802.3ad", "balance-rr", "balance-xor", "balance-tlb", "balance-alb", "broadcast"}

var (
	mac    = regexp.MustCompile(`^([0-9a-f]{2}:){5}[0-9a-f]{2}$`)
	place  = regexp.MustCompile(`^([0-9a-f]{2}:){5}[0-9a-f]{2}(\.[0-9]{1,4})?$`)
	domain = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9.-]{0,251}[a-zA-Z0-9])?$`)
)

func (a Address) valid(where string) error {
	one := func(mode, ip, gw string, six bool) error {
		if mode != "static" {
			if ip != "" || gw != "" {
				return fmt.Errorf("%s: an address is only given if you choose it yourself", where)
			}
			return nil
		}
		p, err := netip.ParsePrefix(ip)
		if err != nil || p.Addr().Is4() == six || p.Addr().IsUnspecified() || p.Addr().IsLoopback() || p.Addr().IsMulticast() || p.Bits() == 0 {
			return fmt.Errorf("%s: %q isn't an address with the size of its network, such as 192.168.1.5/24", where, ip)
		}
		if !six && p.Bits() < 31 && (p.Addr() == p.Masked().Addr() || p.Addr() == last(p)) {
			return fmt.Errorf("%s: %s is the address of the whole network and not of one computer", where, p.Addr())
		}
		if gw == "" {
			return nil
		}
		g, err := netip.ParseAddr(gw)
		if err != nil || g.Is4() == six || g.Zone() != "" {
			return fmt.Errorf("%s: %q isn't a router's address", where, gw)
		}
		if g == p.Addr() {
			return fmt.Errorf("%s: the router can't have the same address as this server", where)
		}
		if !p.Contains(g) && !(six && g.IsLinkLocalUnicast()) {
			return fmt.Errorf("%s: the router %s isn't in the network of %s, so the server couldn't reach it", where, g, p)
		}
		return nil
	}
	if !slices.Contains([]string{"dhcp", "static", "none"}, a.Mode4) || !slices.Contains([]string{"auto", "static", "none"}, a.Mode6) {
		return fmt.Errorf("%s: say how it gets its address", where)
	}
	return errors.Join(one(a.Mode4, a.IP4, a.Gateway4, false), one(a.Mode6, a.IP6, a.Gateway6, true))
}

func last(p netip.Prefix) netip.Addr {
	b := p.Masked().Addr().As4()
	for i := p.Bits(); i < 32; i++ {
		b[i/8] |= 0x80 >> (i % 8)
	}
	return netip.AddrFrom4(b)
}

func (a Address) any() bool { return a.Mode4 != "none" || a.Mode6 != "none" }

// Valid says what is wrong. cards are the hardware addresses of those in the server, and air
// those that are wireless.
func (c Config) Valid(cards, air []string) error {
	if err := c.around(); err != nil {
		return err
	}
	if len(c.Links) == 0 {
		if len(c.Routes) > 0 {
			return errors.New("in automatic mode the router knows the ways. Set the connection up yourself before you add a way of your own")
		}
		return nil
	}
	used, reach, gates4, gates6 := map[string]bool{}, false, 0, 0
	var nets []netip.Prefix
	take := func(a Address, where string) error {
		if err := a.valid(where); err != nil {
			return err
		}
		reach = reach || a.any()
		if a.Gateway4 != "" {
			gates4++
		}
		if a.Gateway6 != "" {
			gates6++
		}
		for _, s := range []string{a.IP4, a.IP6} {
			if p, err := netip.ParsePrefix(s); err == nil {
				for _, o := range nets {
					if o.Overlaps(p) {
						return fmt.Errorf("%s: another connection is in the same network, %s. Then answers would take the wrong way", where, p.Masked())
					}
				}
				nets = append(nets, p.Masked())
			}
		}
		return nil
	}
	for i, l := range c.Links {
		where := fmt.Sprintf("connection %d", i+1)
		if len(l.Cards) == 0 {
			return fmt.Errorf("%s has no network card", where)
		}
		for _, m := range l.Cards {
			if !mac.MatchString(m) || !slices.Contains(cards, m) {
				return fmt.Errorf("%s: there is no network card %s in this server", where, m)
			}
			if used[m] {
				return fmt.Errorf("%s: the card %s is in it twice", where, m)
			}
			used[m] = true
		}
		if l.Bond != "" && !slices.Contains(Bonds, l.Bond) {
			return fmt.Errorf("%s: %q isn't a way for cards to work together", where, l.Bond)
		}
		if len(l.Cards) > 1 && l.Bond == "" {
			return fmt.Errorf("%s: say how its cards work together", where)
		}
		if l.MTU != 0 && (l.MTU < 1280 || l.MTU > 9216) {
			return fmt.Errorf("%s: packets can have from 1280 to 9216 bytes", where)
		}
		if err := l.checkAir(where, air); err != nil {
			return err
		}
		if err := take(l.At, where); err != nil {
			return err
		}
		ids := map[int]bool{}
		for _, v := range l.VLANs {
			if v.ID < 1 || v.ID > 4094 || ids[v.ID] {
				return fmt.Errorf("%s: a VLAN has a number from 1 to 4094, and each only once", where)
			}
			ids[v.ID] = true
			if err := take(v.At, fmt.Sprintf("VLAN %d", v.ID)); err != nil {
				return err
			}
		}
	}
	if !reach {
		return errors.New("no connection would have an address, so nobody could reach the server")
	}
	if gates4 > 1 || gates6 > 1 {
		return errors.New("only one connection can have a router, because there is one way to the internet. Use routes for other networks")
	}
	for _, r := range c.Routes {
		p, err := netip.ParsePrefix(r.To)
		v, err2 := netip.ParseAddr(r.Via)
		if err != nil || err2 != nil || p.Addr().Is4() != v.Is4() || p != p.Masked() {
			return fmt.Errorf("the way to %q by %q isn't possible. Give a network such as 10.8.0.0/24 and the address of a router", r.To, r.Via)
		}
		if r.Metric < 0 || r.Metric > 1<<20 {
			return fmt.Errorf("the order of the way to %s is a number from 0 to %d", r.To, 1<<20)
		}
		if len(nets) > 0 && !slices.ContainsFunc(nets, func(n netip.Prefix) bool { return n.Contains(v) }) && !slices.ContainsFunc(c.Links, func(l Link) bool { return l.At.Mode4 == "dhcp" }) {
			return fmt.Errorf("no connection reaches %s, which is in the way to %s", v, r.To)
		}
	}
	return nil
}

// around checks what is there in automatic mode too.
func (c Config) around() error {
	for _, d := range c.DNS {
		if a, err := netip.ParseAddr(d); err != nil || a.IsUnspecified() || a.Zone() != "" {
			return fmt.Errorf("%q isn't the address of a name server", d)
		}
	}
	for _, s := range c.Search {
		if !domain.MatchString(s) {
			return fmt.Errorf("%q isn't a domain", s)
		}
	}
	if len(c.DNS) > 8 || len(c.Search) > 8 {
		return errors.New("at most 8 name servers and 8 domains are possible")
	}
	for id, w := range c.Says {
		if !place.MatchString(id) || utf8.RuneCountInString(w) > 60 || strings.ContainsFunc(w, unicode.IsControl) {
			return errors.New("the description of a connection can have 60 letters in one line")
		}
	}
	for _, l := range [][]string{c.Answers.Pages, c.Answers.Shares, c.Answers.SSH} {
		for _, id := range l {
			if id != "vpn" && id != "tailscale" && !place.MatchString(id) {
				return fmt.Errorf("there is no connection %q at which the server could answer", id)
			}
		}
	}
	return nil
}

// auto is the file for cards that nobody set up, as in the system's own 80-arknas.network,
// with the owner's name servers. It's read before that one.
func (c Config) auto() string {
	s := "[Match]\nType=ether\nKind=!*\n\n[Network]\nDHCP=yes\n" + c.names()
	if len(c.DNS) > 0 {
		s += "\n[IPv6AcceptRA]\nUseDNS=no\n\n[DHCPv6]\nUseDNS=no\n"
	}
	s += "\n[DHCPv4]\nClientIdentifier=mac\n"
	if len(c.DNS) > 0 {
		s += "UseDNS=no\n"
	}
	return s
}

func (c Config) names() string {
	s := ""
	for _, d := range c.DNS {
		s += "DNS=" + d + "\n"
	}
	if len(c.Search) > 0 {
		s += "Domains=" + strings.Join(c.Search, " ") + "\n"
	}
	return s
}

// Files are what networkd reads, by their names. Cards that aren't in any connection keep
// what the system has for them.
func (c Config) Files() map[string]string {
	out := map[string]string{}
	if len(c.DNS)+len(c.Search) > 0 {
		out["70-arknas-auto.network"] = c.auto()
	}
	if len(c.Links) == 0 {
		return out
	}
	global := c.names()
	first := true // the one with the name servers
	address := func(a Address) string {
		s := "[Network]\n"
		switch {
		case a.Mode4 == "dhcp":
			s += "DHCP=ipv4\n"
		case a.Mode4 == "static":
			s += "Address=" + a.IP4 + "\n"
		}
		if a.Mode6 == "none" {
			s += "IPv6AcceptRA=no\nLinkLocalAddressing=no\n"
		} else {
			s += "LinkLocalAddressing=ipv6\nIPv6AcceptRA=" + map[bool]string{true: "yes", false: "no"}[a.Mode6 == "auto"] + "\n"
		}
		if a.Mode6 == "static" {
			s += "Address=" + a.IP6 + "\n"
		}
		if a.any() && first {
			s += global
			first = false
		}
		for _, g := range []string{a.Gateway4, a.Gateway6} {
			if g != "" {
				s += "\n[Route]\nGateway=" + g + "\n"
			}
		}
		for _, r := range c.Routes {
			v, _ := netip.ParseAddr(r.Via)
			for _, ip := range []string{a.IP4, a.IP6} {
				if p, err := netip.ParsePrefix(ip); err == nil && p.Contains(v) {
					s += "\n[Route]\nDestination=" + r.To + "\nGateway=" + r.Via + "\n" + r.order()
				}
			}
			if a.Mode4 == "dhcp" && v.Is4() && !c.static(v) { // it's only known later whether it's right
				s += "\n[Route]\nDestination=" + r.To + "\nGateway=" + r.Via + "\nGatewayOnLink=yes\n" + r.order()
			}
		}
		if len(c.DNS) > 0 && a.Mode6 == "auto" {
			s += "\n[IPv6AcceptRA]\nUseDNS=no\n\n[DHCPv6]\nUseDNS=no\n"
		}
		if a.Mode4 == "dhcp" {
			s += "\n[DHCPv4]\nClientIdentifier=mac\n"
			if len(c.DNS) > 0 {
				s += "UseDNS=no\n"
			}
		}
		return s
	}
	for i, l := range c.Links {
		n := strconv.Itoa(i)
		size := ""
		if l.MTU != 0 {
			size = "\n[Link]\nMTUBytes=" + strconv.Itoa(l.MTU) + "\n"
		}
		// What is on top of the card, or of all cards as one.
		ids := ""
		for _, v := range l.VLANs {
			ids += fmt.Sprintf("VLAN=lan%s.%d\n", n, v.ID)
		}
		top := func() string {
			if l.Bridge {
				// The bridge has the address of the card, so that the router knows it again.
				out["10-arknas-br"+n+".netdev"] = "[NetDev]\nName=br" + n + "\nKind=bridge\nMACAddress=" + l.Cards[0] + "\n\n[Bridge]\nSTP=no\nForwardDelaySec=0\n"
				out["20-arknas-br"+n+".network"] = "[Match]\nName=br" + n + "\n\n" + address(l.At) + "\n[Link]\nRequiredForOnline=no\n"
				return "[Network]\nBridge=br" + n + "\n" + ids + "LinkLocalAddressing=no\n"
			}
			a := address(l.At)
			return strings.Replace(a, "[Network]\n", "[Network]\n"+ids, 1)
		}()
		if l.WiFi != nil { // a cable comes first, if there is one too
			top = strings.ReplaceAll(strings.Replace(top, "[Network]\n", "[Network]\nIgnoreCarrierLoss=3s\n", 1), "\n[Route]\nGateway=", "\n[Route]\nMetric=2048\nGateway=")
			if l.At.Mode4 == "dhcp" {
				top += "RouteMetric=2048\n" // its last part is that of DHCP
			}
			if l.At.Mode6 == "auto" {
				top += "\n[IPv6AcceptRA]\nRouteMetric=2048\n"
			}
		}
		if l.Bond != "" {
			more := ""
			if l.Bond == "802.3ad" {
				more = "LACPTransmitRate=fast\nTransmitHashPolicy=layer3+4\n"
			}
			out["10-arknas-bond"+n+".netdev"] = "[NetDev]\nName=bond" + n + "\nKind=bond\nMACAddress=" + l.Cards[0] + "\n\n[Bond]\nMode=" + l.Bond + "\nMIIMonitorSec=100ms\n" + more
			out["20-arknas-bond"+n+".network"] = "[Match]\nName=bond" + n + "\n\n" + top + size
			for j, m := range l.Cards {
				out[fmt.Sprintf("30-arknas-card%d-%d.network", i, j)] = "[Match]\nPermanentMACAddress=" + m + "\nKind=!*\n\n[Network]\nBond=bond" + n + "\n" + size
			}
		} else {
			out["30-arknas-card"+n+".network"] = "[Match]\nPermanentMACAddress=" + l.Cards[0] + "\nKind=!*\n\n" + top + size
		}
		for _, v := range l.VLANs {
			id := strconv.Itoa(v.ID)
			name := "lan" + n + "." + id
			out["10-arknas-"+name+".netdev"] = "[NetDev]\nName=" + name + "\nKind=vlan\n\n[VLAN]\nId=" + id + "\n"
			if !v.Bridge {
				out["20-arknas-"+name+".network"] = "[Match]\nName=" + name + "\n\n" + address(v.At)
				continue
			}
			br := "br" + n + "." + id
			out["10-arknas-"+br+".netdev"] = "[NetDev]\nName=" + br + "\nKind=bridge\nMACAddress=" + l.Cards[0] + "\n\n[Bridge]\nSTP=no\nForwardDelaySec=0\n"
			out["20-arknas-"+name+".network"] = "[Match]\nName=" + name + "\n\n[Network]\nBridge=" + br + "\nLinkLocalAddressing=no\n"
			out["20-arknas-"+br+".network"] = "[Match]\nName=" + br + "\n\n" + address(v.At) + "\n[Link]\nRequiredForOnline=no\n"
		}
	}
	return out
}

func (r Route) order() string {
	if r.Metric == 0 {
		return ""
	}
	return "Metric=" + strconv.Itoa(r.Metric) + "\n"
}

// static says whether a connection with a fixed address reaches a.
func (c Config) static(a netip.Addr) bool {
	in := func(x Address) bool {
		for _, s := range []string{x.IP4, x.IP6} {
			if p, err := netip.ParsePrefix(s); err == nil && p.Contains(a) {
				return true
			}
		}
		return false
	}
	return slices.ContainsFunc(c.Links, func(l Link) bool {
		return in(l.At) || slices.ContainsFunc(l.VLANs, func(v VLAN) bool { return in(v.At) })
	})
}

// made are the connections that networkd makes from files, with what they're made of.
func made(files map[string]string) map[string]string {
	out := map[string]string{}
	for f, t := range files {
		if strings.HasSuffix(f, ".netdev") {
			_, n, _ := strings.Cut(t, "Name=")
			n, _, _ = strings.Cut(n, "\n")
			out[n] = t
		}
	}
	return out
}
