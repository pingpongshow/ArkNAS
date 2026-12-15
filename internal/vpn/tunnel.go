package vpn

import (
	"cmp"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Tunnel is a connection that somebody else made: to another home, or to a provider. This
// server has their file and calls them.
type Tunnel struct {
	ID   string `toml:"id"`   // a number from 1. Its card is called wg1 and so on
	Kind string `toml:"kind"` // "home" or "provider"
	Name string `toml:"name"`
	On   bool   `toml:"on"`

	Key       string   `toml:"key"`
	Addresses []string `toml:"addresses"` // the server's own in it
	DNS       []string `toml:"dns,omitempty"`
	MTU       int      `toml:"mtu,omitempty"`
	Public    string   `toml:"public"` // the other side's key
	Shared    string   `toml:"shared,omitempty"`
	Endpoint  string   `toml:"endpoint"`
	Allowed   []string `toml:"allowed"` // what is reached through it

	// What another home may reach here, as for devices.
	May string   `toml:"may,omitempty"`
	To  []string `toml:"to,omitempty"`

	// Of a provider: the addresses of the Docker network whose containers use it, that
	// network's name, and whether the whole server uses it.
	Subnet  string `toml:"subnet,omitempty"`
	Network string `toml:"network,omitempty"`
	Whole   bool   `toml:"whole,omitempty"`
}

func (t Tunnel) Link() string { return "wg" + t.ID }

// table is the number of the kernel's table of ways for a provider.
func (t Tunnel) table() int { n, _ := strconv.Atoi(t.ID); return 5100 + n }

func goodEndpoint(s string) bool {
	h, p, err := net.SplitHostPort(s)
	if err != nil {
		return false
	}
	n, err := strconv.Atoi(p)
	if _, e := netip.ParseAddr(h); e != nil && !goodHost.MatchString(h) {
		return false
	}
	return err == nil && n > 0 && n < 65536
}

// mostTunnels is enough, and keeps their numbers small.
const mostTunnels = 9

func (c Config) tunnels(near []netip.Prefix) error {
	if len(c.Tunnels) > mostTunnels {
		return fmt.Errorf("there can be %d further tunnels at most", mostTunnels)
	}
	seen, whole := map[string]bool{}, ""
	for _, t := range c.Tunnels {
		n, err := strconv.Atoi(t.ID)
		switch {
		case err != nil || n < 1 || n > mostTunnels || seen[t.ID]:
			return errors.New("the number of a tunnel can't be used")
		case !goodName.MatchString(t.Name):
			return fmt.Errorf("%q can't be a name. Use up to 40 letters, digits and spaces", t.Name)
		case seen["n "+strings.ToLower(t.Name)] || slices.ContainsFunc(c.Devices, func(d Device) bool { return strings.EqualFold(d.Name, t.Name) }):
			return fmt.Errorf("there is already something with the name %s", t.Name)
		case t.Kind != "home" && t.Kind != "provider":
			return errors.New("a tunnel goes to another home or to a provider")
		case !goodKey(t.Key) || !goodKey(t.Public) || t.Shared != "" && !goodKey(t.Shared):
			return fmt.Errorf("the keys of %s can't be used", t.Name)
		case !goodEndpoint(t.Endpoint):
			return fmt.Errorf("the file of %s doesn't say where the other side is", t.Name)
		case len(t.Addresses) == 0:
			return fmt.Errorf("the file of %s doesn't give this server an address", t.Name)
		case t.MTU != 0 && (t.MTU < 1280 || t.MTU > 9000):
			return errors.New("the largest packet (MTU) is a number from 1280 to 9000")
		}
		seen[t.ID], seen["n "+strings.ToLower(t.Name)] = true, true
		if _, err := prefixes(t.Addresses); err != nil {
			return err
		}
		for _, d := range t.DNS {
			if _, err := netip.ParseAddr(d); err != nil {
				return fmt.Errorf("%q isn't the address of a name server", d)
			}
		}
		if t.Kind == "provider" {
			p, err := netip.ParsePrefix(t.Subnet)
			if err != nil || !p.Addr().Is4() || !p.Addr().IsPrivate() || seen[t.Subnet] {
				return fmt.Errorf("the network for the containers of %s can't be used", t.Name)
			}
			if seen[t.Subnet] = true; t.Whole && whole != "" {
				return fmt.Errorf("the whole server can only use one provider, and that's %s now", whole)
			} else if t.Whole {
				whole = t.Name
			}
			continue
		}
		if !slices.Contains([]string{"server", "some", "network"}, t.May) || t.May == "some" && len(t.To) == 0 {
			return fmt.Errorf("choose what %s may reach", t.Name)
		}
		if _, err := prefixes(t.To); err != nil {
			return err
		}
		if len(t.Allowed) == 0 {
			return fmt.Errorf("the file of %s doesn't say what is reached there", t.Name)
		}
		if t.On {
			if err := c.apart(t.Name, t.Allowed, near, t.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

// listed splits a value with commas.
func listed(s string) (out []string) {
	for _, x := range strings.Split(s, ",") {
		if x = strings.TrimSpace(x); x != "" {
			out = append(out, x)
		}
	}
	return out
}

// Read makes a tunnel of a file of WireGuard that somebody else gave.
func Read(kind, name, file string) (t Tunnel, notes []string, err error) {
	t = Tunnel{Kind: kind, Name: strings.TrimSpace(name), On: true, May: "server"}
	peers := 0
	for _, x := range Sections(file) {
		v := x.Value
		switch x.Name {
		case "interface":
			t.Key = v["privatekey"]
			for _, a := range listed(v["address"]) {
				if !strings.Contains(a, "/") {
					if ip, err := netip.ParseAddr(a); err == nil {
						a = netip.PrefixFrom(ip, ip.BitLen()).String()
					}
				}
				t.Addresses = append(t.Addresses, a)
			}
			for _, d := range listed(v["dns"]) {
				if _, err := netip.ParseAddr(d); err == nil { // others are names to add to short ones
					t.DNS = append(t.DNS, d)
				}
			}
			t.MTU, _ = strconv.Atoi(v["mtu"])
			for _, k := range []string{"preup", "postup", "predown", "postdown"} {
				if v[k] != "" {
					notes = append(notes, "The commands in the file aren't carried out. ArkNAS does what is needed itself")
					break
				}
			}
		case "peer":
			peers++
			t.Public, t.Shared, t.Endpoint, t.Allowed = v["publickey"], v["presharedkey"], v["endpoint"], nil
			for _, a := range listed(v["allowedips"]) {
				if p, err := netip.ParsePrefix(a); err == nil {
					t.Allowed = append(t.Allowed, p.Masked().String())
				} else if ip, err := netip.ParseAddr(a); err == nil {
					t.Allowed = append(t.Allowed, netip.PrefixFrom(ip, ip.BitLen()).String())
				}
			}
		}
	}
	all := slices.Contains(t.Allowed, "0.0.0.0/0") || slices.Contains(t.Allowed, "0.0.0.0/1")
	switch {
	case t.Key == "" || peers == 0:
		return t, nil, errors.New("this isn't a file of WireGuard. It has a part [Interface] and a part [Peer]")
	case peers > 1:
		return t, nil, errors.New("this file is for several others at once. Ask for one that is only for this server")
	case !goodKey(t.Key):
		return t, nil, errors.New("the file has no key for this server. Whoever made it has to put it in")
	case kind == "home" && all:
		return t, nil, errors.New("this file sends everything to the other side. Bring it in as a provider, or ask for one that only leads to the other home")
	case kind == "provider":
		if t.May = ""; !all {
			notes = append(notes, "The file only leads to a part of the internet. Containers use it for everything all the same")
		}
		t.Allowed = []string{"0.0.0.0/0"}
		if slices.ContainsFunc(t.Addresses, func(a string) bool { return strings.Contains(a, ":") }) {
			t.Allowed = append(t.Allowed, "::/0")
		}
		if len(t.DNS) == 0 {
			notes = append(notes, "The file names no name server. Names are asked at 9.9.9.9 then, also through the tunnel")
		}
	}
	return t, notes, nil
}

// usualDNS is asked if a provider has no name server of its own.
const usualDNS = "9.9.9.9"

func (t Tunnel) dns() string {
	for _, d := range t.DNS {
		if a, err := netip.ParseAddr(d); err == nil && a.Is4() {
			return d
		}
	}
	return usualDNS
}

// Text is the tunnel as a file.
func (t Tunnel) Text() string {
	s := "[Interface]\nPrivateKey = " + t.Key + "\nAddress = " + strings.Join(t.Addresses, ", ") + "\n"
	if len(t.DNS) > 0 {
		s += "DNS = " + strings.Join(t.DNS, ", ") + "\n"
	}
	if t.MTU != 0 {
		s += "MTU = " + strconv.Itoa(t.MTU) + "\n"
	}
	return s + "\n" + t.peer()
}

func (t Tunnel) peer() string {
	s := "[Peer]\nPublicKey = " + t.Public + "\n"
	if t.Shared != "" {
		s += "PresharedKey = " + t.Shared + "\n"
	}
	return s + "AllowedIPs = " + strings.Join(t.Allowed, ", ") + "\nEndpoint = " + t.Endpoint + "\nPersistentKeepalive = 25\n"
}

// Card is a network card of WireGuard as it should be.
type Card struct {
	Link      string
	Conf      string // for the program wg
	Addresses []string
	MTU       int
	Routes    []string // networks that are reached by it
	Table     int      // where it's the way to everything, or 0
	DNS       []string // the server's own, if it uses this one for everything
	// Names are the other sides that are called by a name, which may lead elsewhere tomorrow:
	// their keys, and the name with the port.
	Names map[string]string
}

// hosts are addresses without the networks they're in. The file of somebody else mustn't say
// that a network of this home is on the other side.
func hosts(l []string) (out []string) {
	for _, s := range l {
		if p, err := netip.ParsePrefix(s); err == nil {
			out = append(out, netip.PrefixFrom(p.Addr(), p.Addr().BitLen()).String())
		}
	}
	return out
}

func (x *Card) calls(key, endpoint string) {
	if a, err := netip.ParseAddrPort(endpoint); endpoint != "" && (err != nil || !a.IsValid()) {
		if x.Names == nil {
			x.Names = map[string]string{}
		}
		x.Names[key] = endpoint
	}
}

// Cards are those that should be there now.
func (c Config) Cards() (out []Card) {
	if c.On {
		x := Card{Link: Link, Conf: c.Wire(), Addresses: []string{c.Address}, MTU: cmp.Or(c.MTU, usualMTU)}
		if c.Six != "" {
			x.Addresses = append(x.Addresses, c.Six)
		}
		for _, d := range c.Devices {
			if !d.Off {
				x.Routes = append(x.Routes, d.Behind...)
				x.calls(d.Public, d.Endpoint)
			}
		}
		out = append(out, x)
	}
	for _, t := range c.Tunnels {
		if !t.On {
			continue
		}
		x := Card{Link: t.Link(), Conf: "[Interface]\nPrivateKey = " + t.Key + "\nFwMark = " + mark + "\n\n" + t.peer(), Addresses: hosts(t.Addresses), MTU: cmp.Or(t.MTU, usualMTU)}
		x.calls(t.Public, t.Endpoint)
		if t.Kind == "home" {
			x.Routes = t.Allowed
		} else if x.Table = t.table(); t.Whole {
			x.DNS = []string{t.dns()}
		}
		out = append(out, x)
	}
	return out
}

// Way is a rule of the kernel that says by which table something goes.
type Way struct {
	Six      bool
	Priority int
	Match    string // what "ip rule" takes
}

// Tables are those of providers. Each ends with a way to nowhere, so that what uses it never
// takes the home's own connection while the tunnel is off or broken.
func (c Config) Tables() (out []int) {
	for _, t := range c.Tunnels {
		if t.Kind == "provider" {
			out = append(out, t.table())
		}
	}
	return out
}

// The priorities of our rules. Those of Tailscale are from 5210 to 5270, and what goes to its
// devices isn't for the provider, so the rules for the whole server come after them.
const firstWay, wholeWay, lastWay = 5100, 5290, 5299

// Ways are for providers. Those for containers are there also while a tunnel is off.
func (c Config) Ways() (out []Way) {
	for _, t := range c.Tunnels {
		if t.Kind != "provider" {
			continue
		}
		n := firstWay + 10*(t.table()-5100)
		out = append(out,
			Way{false, n, fmt.Sprintf("from %s to %s lookup %d", t.Subnet, t.dns(), t.table())},
			Way{false, n + 1, fmt.Sprintf("from %s lookup main suppress_prefixlength 0", t.Subnet)}, // the home's own network
			Way{false, n + 2, fmt.Sprintf("from %s lookup %d", t.Subnet, t.table())})
		if t.Whole && t.On {
			for _, six := range []bool{false, true} {
				out = append(out, Way{six, wholeWay, "from all lookup main suppress_prefixlength 0"}, Way{six, wholeWay + 1, fmt.Sprintf("not from all fwmark %s lookup %d", mark, t.table())})
			}
		}
	}
	return out
}

// Forwards says whether the server has to pass anything on.
func (c Config) Forwards() (four, six bool) {
	for _, d := range c.Devices {
		if c.On && !d.Off && (d.May != "server" || len(d.Behind) > 0) {
			four, six = true, six || c.Six != ""
		}
	}
	return four || len(c.Tunnels) > 0, six
}

// Rules are what nft reads. near are all networks that the server is in, and home those of
// them that are the home's.
func (c Config) Rules(near, home []netip.Prefix) string {
	const wg = `"wg*"`
	n, _ := c.net()
	var f, in, dns, whole []string // lines
	add := func(l *[]string, s string, a ...any) { *l = append(*l, fmt.Sprintf(s, a...)) }
	set := func(ps []string) string { return "{ " + strings.Join(ps, ", ") + " }" }
	split := func(ps []netip.Prefix) (four, six []string) {
		for i, p := range ps {
			// What is part of another one would be refused as a conflict.
			if slices.ContainsFunc(ps, func(o netip.Prefix) bool { return o.Bits() < p.Bits() && o.Contains(p.Addr()) }) {
				continue
			}
			ps[i] = p.Masked()
			l := &six
			if p.Addr().Is4() {
				l = &four
			}
			if s := p.Masked().String(); !slices.Contains(*l, s) {
				*l = append(*l, s)
			}
		}
		slices.Sort(four)
		slices.Sort(six)
		return four, six
	}
	// let allows what comes in by a card from some addresses to go to others.
	let := func(link string, from []string, to []netip.Prefix) {
		a, b := split(to)
		src4, src6 := "", ""
		if from != nil {
			ps, _ := prefixes(from)
			x, y := split(ps)
			if src4 = "ip saddr " + set(x) + " "; len(x) == 0 {
				a = nil
			}
			if src6 = "ip6 saddr " + set(y) + " "; len(y) == 0 {
				b = nil
			}
		}
		if len(a) > 0 {
			add(&f, "iifname %q %sip daddr %s accept", link, src4, set(a))
		}
		if len(b) > 0 {
			add(&f, "iifname %q %sip6 daddr %s accept", link, src6, set(b))
		}
	}
	// First what must never happen: a container of a provider on the home's own connection.
	local, _ := split(near)
	for _, t := range c.Tunnels {
		if t.Kind != "provider" {
			continue
		}
		add(&f, "ip saddr %s ip daddr != %s oifname != %q drop", t.Subnet, set(append(slices.Clone(local), t.Subnet)), t.Link())
		// Nobody on the other side should get in here. Private addresses aren't home there.
		add(&in, "iifname %q ct state established,related accept", t.Link())
		add(&in, "iifname %q drop", t.Link())
		add(&dns, "ip saddr %s ip daddr != %s meta l4proto { tcp, udp } th dport 53 dnat ip to %s", t.Subnet, t.Subnet, t.dns())
		if t.Whole && t.On {
			// Who reaches the server by the home's own connection gets the answer by it too.
			add(&whole, "iifname != { \"lo\", %q } ct state new fib daddr type local ct mark set %s", t.Link(), mark)
			add(&whole, "ct direction reply ct mark %s meta mark set %s", mark, mark)
		}
	}
	add(&f, "iifname != %s oifname != %s accept", wg, wg)
	add(&f, "ct state established,related accept")
	for _, t := range c.Tunnels {
		if t.Kind == "provider" {
			add(&f, "iifname %q drop", t.Link())
			add(&f, "oifname %q ip saddr %s accept", t.Link(), t.Subnet)
			if t.Whole && t.On {
				add(&f, "oifname %q accept", t.Link())
			}
		}
	}
	add(&f, "iifname %s ct status dnat accept", wg) // the server's own containers
	inside := append([]netip.Prefix{n}, home...)
	if p, err := netip.ParsePrefix(c.Six); err == nil {
		inside = append(inside, p)
	}
	var away []netip.Prefix // the networks of other homes that come by wg0
	for _, may := range []string{"all", "network"} {
		var from []string
		for _, d := range c.Devices {
			if d.Off || d.May != may {
				continue
			}
			from = append(append(from, d.IP), d.Behind...)
			if x := c.six(d.IP); x != "" {
				from = append(from, x)
			}
		}
		if len(from) == 0 {
			continue
		}
		if may == "network" {
			let(Link, from, inside)
			continue
		}
		ps, _ := prefixes(from)
		a, b := split(ps)
		add(&f, "iifname %q ip saddr %s accept", Link, set(a))
		if len(b) > 0 {
			add(&f, "iifname %q ip6 saddr %s accept", Link, set(b))
		}
	}
	for _, d := range c.Devices {
		if d.Off {
			continue
		}
		if d.May == "some" {
			to, _ := prefixes(d.To)
			from := append([]string{d.IP}, d.Behind...)
			if x := c.six(d.IP); x != "" {
				from = append(from, x)
			}
			let(Link, from, to)
		}
		b, _ := prefixes(d.Behind)
		away = append(away, b...)
	}
	out := func(link string, to []netip.Prefix) {
		a, b := split(to)
		if len(a) > 0 {
			add(&f, "iifname != %s oifname %q ip daddr %s accept", wg, link, set(a))
		}
		if len(b) > 0 {
			add(&f, "iifname != %s oifname %q ip6 daddr %s accept", wg, link, set(b))
		}
	}
	out(Link, away)
	for _, t := range c.Tunnels {
		if t.Kind != "home" || !t.On {
			continue
		}
		to, _ := prefixes(t.Allowed)
		out(t.Link(), to)
		switch t.May {
		case "network":
			let(t.Link(), nil, inside)
		case "some":
			to, _ := prefixes(t.To)
			let(t.Link(), nil, to)
		}
	}
	add(&f, "drop")

	b := &strings.Builder{}
	b.WriteString("add table inet arknas_vpn\ndelete table inet arknas_vpn\ntable inet arknas_vpn {\n")
	chain := func(name, hook string, lines []string) {
		if len(lines) > 0 {
			fmt.Fprintf(b, "\tchain %s {\n\t\ttype %s; policy accept;\n\t\t%s\n\t}\n", name, hook, strings.Join(lines, "\n\t\t"))
		}
	}
	chain("forward", "filter hook forward priority -5", f)
	chain("input", "filter hook input priority -5", in)
	chain("names", "nat hook prerouting priority dstnat - 5", dns)
	chain("arrive", "filter hook prerouting priority mangle", whole)
	if len(whole) > 0 {
		// What WireGuard itself sends is marked. Its answers have to be too, or they seem to come by the wrong way.
		chain("sent", "filter hook postrouting priority mangle", []string{"meta l4proto udp meta mark " + mark + " ct mark set " + mark})
		chain("leave", "route hook output priority mangle", []string{"ct mark " + mark + " meta mark set " + mark})
	}
	// The home's other computers, and those on the other side, don't know the way back, so
	// they see the server instead.
	var nat []string
	if n.IsValid() {
		add(&nat, "ip saddr %s oifname != %s oifname != \"lo\" ct status dnat return", n.Masked(), wg)
		add(&nat, "ip saddr %s oifname != %s oifname != \"lo\" masquerade", n.Masked(), wg)
	}
	if p, err := netip.ParsePrefix(c.Six); err == nil {
		add(&nat, "ip6 saddr %s oifname != %s oifname != \"lo\" ct status dnat return", p.Masked(), wg)
		add(&nat, "ip6 saddr %s oifname != %s oifname != \"lo\" masquerade", p.Masked(), wg)
	}
	if ps, _ := split(away); len(ps) > 0 { // networks of other homes that came by wg0
		add(&nat, "ip saddr %s oifname != %s oifname != \"lo\" ct status dnat return", set(ps), wg)
		add(&nat, "ip saddr %s oifname != %s oifname != \"lo\" masquerade", set(ps), wg)
		add(&nat, "oifname %q ip daddr %s masquerade", Link, set(ps))
	}
	for _, t := range c.Tunnels {
		if add(&nat, "oifname %q masquerade", t.Link()); t.Kind == "home" {
			add(&nat, "iifname %q oifname != \"lo\" ct status dnat return", t.Link())
			add(&nat, "iifname %q oifname != \"lo\" masquerade", t.Link())
		}
	}
	chain("out", "nat hook postrouting priority srcnat", nat)
	b.WriteString("}\n")
	return b.String()
}

// freeID finds a number for another tunnel.
func (c Config) freeID() (string, error) {
	for i := 1; i <= mostTunnels; i++ {
		if id := strconv.Itoa(i); !slices.ContainsFunc(c.Tunnels, func(t Tunnel) bool { return t.ID == id }) {
			return id, nil
		}
	}
	return "", fmt.Errorf("there can be %d further tunnels at most", mostTunnels)
}

// freeSubnet finds addresses for the containers of a provider.
func freeSubnet(id string, near []netip.Prefix) (string, error) {
	for _, base := range []string{"10.254.%s.0/24", "172.30.%s.0/24", "192.168.24%s.0/24"} {
		p, err := netip.ParsePrefix(fmt.Sprintf(base, id))
		if err == nil && !slices.ContainsFunc(near, p.Overlaps) {
			return p.String(), nil
		}
	}
	return "", errors.New("there are no free addresses for containers")
}

var odd = regexp.MustCompile(`[^a-z0-9]+`)

// slug is a name that Docker takes.
func slug(name string) string {
	s := strings.Trim(odd.ReplaceAllString(strings.ToLower(name), "-"), "-")
	return "vpn-" + strings.Trim(s[:min(len(s), 30)], "-")
}

// newSix makes a private IPv6 network that most likely nobody else has.
func newSix() string {
	b := [16]byte{0: 0xfd, 15: 1}
	rand.Read(b[1:6])
	return netip.PrefixFrom(netip.AddrFrom16(b), 64).String()
}
