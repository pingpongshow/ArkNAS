// Package vpn lets people reach the server from outside their home with WireGuard. Each
// device gets an address, and a limit to what it may reach.
package vpn

import (
	"bufio"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Link is the name of the network card that the VPN for one's own devices makes. Further
// tunnels are wg1, wg2 and so on.
const Link = "wg0"

// usualMTU is what fits through almost every connection.
const usualMTU = 1420

// Config is the VPN. The keys are only in the file, and never in an answer.
type Config struct {
	On      bool   `toml:"on" json:"on"`
	Address string `toml:"address" json:"address"`                 // the server's in it, and how large it is, such as "10.253.0.1/24"
	Port    int    `toml:"port" json:"port"`                       // UDP, that the router passes on to the server
	Reach   string `toml:"reach,omitempty" json:"reach,omitempty"` // the name or address by which the home is reached from outside
	DNS     string `toml:"dns,omitempty" json:"dns,omitempty"`     // for the devices; empty for the server's own
	// Six is the server's IPv6 address in it, such as "fd12:3456:789a::1/64", or empty.
	Six     string   `toml:"six,omitempty" json:"six,omitempty"`
	MTU     int      `toml:"mtu,omitempty" json:"mtu,omitempty"` // the largest packet, or 0 for the usual one
	Key     string   `toml:"key" json:"-"`
	Devices []Device `toml:"device" json:"devices"`
	Tunnels []Tunnel `toml:"tunnel,omitempty" json:"-"`
}

// Device is a phone or computer that may connect.
type Device struct {
	Name   string `toml:"name" json:"name"`
	Public string `toml:"public" json:"public_key"`
	Shared string `toml:"shared,omitempty" json:"-"`
	IP     string `toml:"ip" json:"ip"`
	// May reach "server", "some" (and the addresses in To), "network" (and the home's network),
	// or "all" (and the internet by it).
	May string   `toml:"may" json:"may"`
	To  []string `toml:"to,omitempty" json:"to,omitempty"`
	Off bool     `toml:"off,omitempty" json:"off,omitempty"`
	// Home says that it's the server of another home, and Behind are the networks there.
	Home     bool     `toml:"home,omitempty" json:"home,omitempty"`
	Behind   []string `toml:"behind,omitempty" json:"behind,omitempty"`
	Endpoint string   `toml:"endpoint,omitempty" json:"endpoint,omitempty"` // where this server calls it, if it does
}

var (
	goodHost = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)
	goodName = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{N} ._'()-]{0,39}$`)
)

func secret() string {
	b := make([]byte, 32)
	rand.Read(b)
	return base64.StdEncoding.EncodeToString(b)
}

// pair makes the two keys of one side.
func pair() (private, public string) {
	for {
		private = secret()
		if p, err := publicOf(private); err == nil {
			return private, p
		}
	}
}

func publicOf(private string) (string, error) {
	b, err := base64.StdEncoding.DecodeString(private)
	if err != nil || len(b) != 32 {
		return "", errors.New("this isn't a key of WireGuard")
	}
	k, err := ecdh.X25519().NewPrivateKey(b)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(k.PublicKey().Bytes()), nil
}

func goodKey(s string) bool {
	b, err := base64.StdEncoding.Strict().DecodeString(s)
	return err == nil && len(b) == 32
}

func (c Config) net() (netip.Prefix, error) {
	p, err := netip.ParsePrefix(c.Address)
	if err != nil || !p.Addr().Is4() || !p.Addr().IsPrivate() || p.Bits() < 16 || p.Bits() > 29 {
		return p, errors.New("choose a private network that isn't used at home or where you are, such as 10.253.0.1/24")
	}
	if p.Addr() == p.Masked().Addr() || !p.Masked().Contains(p.Addr().Next()) {
		return p, errors.New("the server's own address can't be the first or last one of the network, so 10.253.0.1/24 is right, and 10.253.0.0/24 isn't")
	}
	return p, nil
}

// Valid checks it. near are the networks that the server is in.
func (c Config) Valid(near []netip.Prefix) error {
	n, err := c.net()
	if err != nil {
		return err
	}
	if c.On {
		for _, x := range near {
			if x.Overlaps(n) {
				return fmt.Errorf("the server is already in the network %s. Choose another one for the VPN", x.Masked())
			}
		}
	}
	if c.Port < 1 || c.Port > 65535 {
		return errors.New("the port has to be a number up to 65535. 51820 is usual")
	}
	if c.Reach != "" {
		if _, err := netip.ParseAddr(c.Reach); err != nil && !goodHost.MatchString(c.Reach) {
			return errors.New("the name or address from outside isn't right. Give it without https:// and without a port")
		}
	}
	if c.DNS != "" {
		if _, err := netip.ParseAddr(c.DNS); err != nil {
			return errors.New("the name server has to be an address, such as 192.168.1.1")
		}
	}
	if c.Six != "" {
		if p, err := netip.ParsePrefix(c.Six); err != nil || !p.Addr().Is6() || !p.Addr().IsPrivate() || p.Bits() != 64 {
			return errors.New("the VPN's IPv6 network has to be a private one, such as fd12:3456:789a::1/64")
		}
	}
	if c.MTU != 0 && (c.MTU < 1280 || c.MTU > 9000) {
		return errors.New("the largest packet (MTU) is a number from 1280 to 9000. 1420 is usual")
	}
	if !goodKey(c.Key) {
		return errors.New("the server's key for the VPN can't be used")
	}
	seen := map[string]bool{n.Addr().String(): true}
	for _, d := range c.Devices {
		ip, err := netip.ParseAddr(d.IP)
		switch {
		case !goodName.MatchString(d.Name):
			return fmt.Errorf("%q can't be a device's name. Use up to 40 letters, digits and spaces", d.Name)
		case err != nil || !n.Contains(ip) || ip == n.Masked().Addr():
			return fmt.Errorf("%s has the address %s, which isn't in the VPN's network", d.Name, d.IP)
		case !goodKey(d.Public) || d.Shared != "" && !goodKey(d.Shared):
			return fmt.Errorf("the key of %s can't be used", d.Name)
		case !slices.Contains([]string{"server", "some", "network", "all"}, d.May) || d.Home && d.May == "all":
			return fmt.Errorf("choose what %s may reach", d.Name)
		case d.May == "some" && len(d.To) == 0:
			return fmt.Errorf("say which addresses %s may reach", d.Name)
		case d.Endpoint != "" && !goodEndpoint(d.Endpoint):
			return fmt.Errorf("%q isn't an address with a port", d.Endpoint)
		case seen[ip.String()] || seen[d.Public] || seen["n "+strings.ToLower(d.Name)]:
			return fmt.Errorf("there is already a device with the name, address or key of %s", d.Name)
		}
		seen[ip.String()], seen[d.Public], seen["n "+strings.ToLower(d.Name)] = true, true, true
		if _, err := prefixes(d.To); err != nil {
			return err
		}
		if err := c.apart(d.Name, d.Behind, near, ""); err != nil {
			return err
		}
	}
	return c.tunnels(near)
}

// prefixes reads addresses and networks.
func prefixes(l []string) (out []netip.Prefix, err error) {
	for _, s := range l {
		p, err := netip.ParsePrefix(s)
		if a, e := netip.ParseAddr(s); e == nil && a.Zone() == "" {
			p, err = netip.PrefixFrom(a, a.BitLen()), nil
		}
		if err != nil || p.Bits() == 0 || p.Addr().Is4In6() {
			return nil, fmt.Errorf("%q is no address or network. Write it like 192.168.5.20 or 192.168.5.0/24", s)
		}
		out = append(out, p.Masked())
	}
	return out, nil
}

// apart checks that the networks of another home aren't used here too. Nobody could tell then
// where an address is.
func (c Config) apart(name string, nets []string, near []netip.Prefix, id string) error {
	ps, err := prefixes(nets)
	if err != nil {
		return err
	}
	own, _ := c.net()
	for _, p := range ps {
		for _, x := range near {
			if x.Overlaps(p) {
				return fmt.Errorf("the network %s of %s is also used here (%s). One of the two homes needs other addresses, or leave this network out and reach only the server there", p, name, x.Masked())
			}
		}
		if own.IsValid() && own.Overlaps(p) && own.Masked() != p {
			return fmt.Errorf("the network %s of %s is also the one of the VPN here", p, name)
		}
		for _, d := range c.Devices {
			if q, _ := prefixes(d.Behind); d.Name != name && slices.ContainsFunc(q, p.Overlaps) {
				return fmt.Errorf("%s and %s both have the network %s", name, d.Name, p)
			}
		}
		for _, t := range c.Tunnels {
			if q, _ := prefixes(t.Allowed); t.Kind == "home" && t.ID != id && slices.ContainsFunc(q, p.Overlaps) {
				return fmt.Errorf("%s and %s both have the network %s", name, t.Name, p)
			}
		}
	}
	return nil
}

// free finds an address for another device.
func (c Config) free() (string, error) {
	n, err := c.net()
	if err != nil {
		return "", err
	}
	for ip := n.Masked().Addr().Next(); n.Contains(ip.Next()); ip = ip.Next() { // the last one is for all
		if ip != n.Addr() && !slices.ContainsFunc(c.Devices, func(d Device) bool { return d.IP == ip.String() }) {
			return ip.String(), nil
		}
	}
	return "", errors.New("the VPN's network has no address left")
}

// six is the IPv6 address of a device, which has the same end as its other one.
func (c Config) six(ip string) string {
	p, err := netip.ParsePrefix(c.Six)
	a, e := netip.ParseAddr(ip)
	if err != nil || e != nil || !a.Is4() {
		return ""
	}
	b, n := p.Masked().Addr().As16(), a.As4()
	b[14], b[15] = n[2], n[3]
	return netip.AddrFrom16(b).String()
}

// mark is on everything that WireGuard itself sends, so that it never goes through a tunnel.
const mark = "0xa7c0"

// Wire is what the program wg reads.
func (c Config) Wire() string {
	s := fmt.Sprintf("[Interface]\nPrivateKey = %s\nListenPort = %d\nFwMark = %s\n", c.Key, c.Port, mark)
	for _, d := range c.Devices {
		if d.Off {
			continue
		}
		s += "\n[Peer]\nPublicKey = " + d.Public + "\n"
		if d.Shared != "" {
			s += "PresharedKey = " + d.Shared + "\n"
		}
		to := []string{d.IP + "/32"}
		if x := c.six(d.IP); x != "" {
			to = append(to, x+"/128")
		}
		s += "AllowedIPs = " + strings.Join(append(to, d.Behind...), ", ") + "\n"
		if d.Endpoint != "" {
			s += "Endpoint = " + d.Endpoint + "\nPersistentKeepalive = 25\n"
		}
	}
	return s
}

// text is what a device needs. near and dns are the home's networks and name server.
func (c Config) text(d Device, private string, near []netip.Prefix, dns string) (string, error) {
	if c.Reach == "" {
		return "", errors.New("say first by which name or address your home is reached from outside")
	}
	n, err := c.net()
	if err != nil {
		return "", err
	}
	server, err := publicOf(c.Key)
	if err != nil {
		return "", err
	}
	s := "[Interface]\nPrivateKey = " + private + "\nAddress = " + d.IP + "/32"
	six, v6 := c.six(d.IP), netip.Prefix{}
	if six != "" {
		v6, _ = netip.ParsePrefix(c.Six)
		s += ", " + six + "/128"
	}
	s += "\n"
	if c.MTU != 0 {
		s += "MTU = " + strconv.Itoa(c.MTU) + "\n"
	}
	if c.DNS != "" {
		dns = c.DNS
	}
	to := []string{n.Addr().String() + "/32"}
	if six != "" {
		to = append(to, v6.Addr().String()+"/128")
	}
	switch d.May {
	case "some":
		ps, err := prefixes(d.To)
		if err != nil {
			return "", err
		}
		for _, p := range ps {
			to = append(to, p.String())
		}
		dns = c.DNS
	case "network":
		to = []string{n.Masked().String()}
		if six != "" {
			to = append(to, v6.Masked().String())
		}
		for _, x := range near {
			if x.Addr().Is4() || six != "" {
				to = append(to, x.Masked().String())
			}
		}
		dns = c.DNS
	case "all":
		// Also IPv6. If the VPN doesn't have it, it goes nowhere then, instead of past the VPN.
		to = []string{"0.0.0.0/0", "::/0"}
	default:
		dns = ""
	}
	if d.Home { // the other server has name servers of its own
		dns = ""
	}
	if dns != "" {
		s += "DNS = " + dns + "\n"
	}
	at := c.Reach
	if strings.Contains(at, ":") {
		at = "[" + at + "]"
	}
	return s + "\n[Peer]\nPublicKey = " + server + "\nPresharedKey = " + d.Shared + "\nAllowedIPs = " + strings.Join(to, ", ") + "\nEndpoint = " + at + ":" + strconv.Itoa(c.Port) + "\nPersistentKeepalive = 25\n", nil
}

// Section is one part of WireGuard's own files.
type Section struct {
	Name  string // "interface" or "peer"
	Says  string // the first comment in it
	Value map[string]string
}

// Sections reads such a file. Several values with one name are joined with commas.
func Sections(s string) (out []Section) {
	in := bufio.NewScanner(strings.NewReader(s))
	for in.Scan() {
		l := strings.TrimSpace(in.Text())
		switch {
		case strings.HasPrefix(l, "["):
			out = append(out, Section{strings.ToLower(strings.Trim(l, "[] ")), "", map[string]string{}})
		case len(out) == 0 || l == "":
		case strings.HasPrefix(l, "#"):
			if x := &out[len(out)-1]; x.Says == "" {
				x.Says = strings.TrimSpace(strings.TrimLeft(l, "# "))
			}
		default:
			l, _, _ = strings.Cut(l, "#")
			k, v, ok := strings.Cut(l, "=")
			if k = strings.ToLower(strings.TrimSpace(k)); ok {
				m := out[len(out)-1].Value
				if v = strings.TrimSpace(v); m[k] != "" {
					v = m[k] + "," + v
				}
				m[k] = v
			}
		}
	}
	return out
}

// FromUnraid makes a VPN of a tunnel that Unraid had, so that its devices go on working.
// cfg is its own file beside it, and theirs are the files that it gave to the devices. They
// say what a device wants to reach.
func FromUnraid(file, cfg string, theirs []string) (c Config, notes []string, err error) {
	c = Config{Port: 51820}
	bits := 24
	for _, l := range strings.Split(cfg, "\n") {
		k, v, _ := strings.Cut(strings.TrimSpace(l), "=")
		v = strings.Trim(v, `"`)
		switch k {
		case "Endpoint:0":
			if h := strings.Trim(v, "[]"); goodHost.MatchString(h) {
				c.Reach = h
			} else if _, err := netip.ParseAddr(h); err == nil {
				c.Reach = h
			}
		case "Network:0":
			if p, err := netip.ParsePrefix(v); err == nil && p.Addr().Is4() {
				bits = p.Bits()
			}
		}
	}
	wants := map[string]string{} // by address
	for _, f := range theirs {
		var ip, to string
		for _, x := range Sections(f) {
			if x.Name == "interface" {
				ip = x.Value["address"]
			} else {
				to += "," + x.Value["allowedips"]
			}
		}
		for _, a := range strings.Split(ip, ",") {
			if p, err := netip.ParsePrefix(strings.TrimSpace(a)); err == nil {
				wants[p.Addr().String()] = to
			}
		}
	}
	for i, x := range Sections(file) {
		if x.Name == "interface" {
			c.Key = x.Value["privatekey"]
			if n, err := strconv.Atoi(x.Value["listenport"]); err == nil {
				c.Port = n
			}
			for _, a := range strings.Split(x.Value["address"], ",") {
				a = strings.TrimSpace(a)
				if !strings.Contains(a, "/") {
					a += "/" + strconv.Itoa(bits)
				}
				if p, err := netip.ParsePrefix(a); err == nil && p.Addr().Is4() && c.Address == "" {
					c.Address = p.String()
				}
			}
			continue
		}
		if x.Name != "peer" {
			continue
		}
		d := Device{Name: x.Says, Public: x.Value["publickey"], Shared: x.Value["presharedkey"], May: "server"}
		if !goodName.MatchString(d.Name) || slices.ContainsFunc(c.Devices, func(o Device) bool { return strings.EqualFold(o.Name, d.Name) }) {
			d.Name = "Device " + strconv.Itoa(i)
		}
		other := x.Value["endpoint"] != "" // a server, which this one calls
		for _, a := range strings.Split(x.Value["allowedips"], ",") {
			p, err := netip.ParsePrefix(strings.TrimSpace(a))
			if err != nil || !p.Addr().Is4() {
				continue
			}
			if p.Bits() == 32 && d.IP == "" {
				d.IP = p.Addr().String()
			} else {
				other, d.Behind = true, append(d.Behind, p.Masked().String())
			}
		}
		if d.IP == "" || slices.Contains(d.Behind, "0.0.0.0/0") {
			notes = append(notes, d.Name+" is a provider and no device. Bring its file in under “Through a provider”")
			continue
		}
		if d.Home = other; other {
			d.Endpoint = x.Value["endpoint"]
			notes = append(notes, d.Name+" is another home. It may only reach this server until you allow more")
			c.Devices = append(c.Devices, d)
			continue
		}
		n, _ := c.net()
		for _, a := range strings.Split(wants[d.IP], ",") {
			p, err := netip.ParsePrefix(strings.TrimSpace(a))
			if err != nil {
				continue
			}
			if p.Bits() == 0 {
				d.May = "all"
			} else if p.Addr().Is4() && d.May == "server" && !p.Overlaps(n) {
				d.May = "network"
			}
		}
		if wants[d.IP] == "" {
			notes = append(notes, "It isn't known what "+d.Name+" was allowed to reach, so it's only the server now")
		}
		c.Devices = append(c.Devices, d)
	}
	if len(c.Devices) == 0 {
		return c, notes, errors.New("there are no devices in it")
	}
	return c, notes, c.Valid(nil)
}
