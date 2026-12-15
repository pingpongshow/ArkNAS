package network

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
)

// Place is a connection as the rest of the system sees it. Its ID stays the same when others
// are added or removed: the hardware address of its first card, with the number of a VLAN
// after a dot.
type Place struct {
	ID     string   `json:"id"`
	Device string   `json:"device"`          // the kernel's name for it, such as "br0"
	Cards  []string `json:"cards,omitempty"` // the kernel's names of its cards
	VLAN   int      `json:"vlan,omitempty"`
	Auto   bool     `json:"automatic,omitempty"` // nobody set it up, so the card asks the router
}

// Connection is a place and how it does now.
type Connection struct {
	Place
	Says      string   `json:"description,omitempty"`
	Up        bool     `json:"up"`
	Mbit      int      `json:"mbit,omitempty"`
	WiFi      string   `json:"wifi,omitempty"` // the wireless network in which it is
	Addresses []string `json:"addresses"`      // with the size of the network
	Routers   []string `json:"routers"`
	MTU       int      `json:"mtu,omitempty"`
	Received  uint64   `json:"received"` // bytes since the server started
	Sent      uint64   `json:"sent"`
}

// State is what the kernel says about a device.
type State struct {
	Up        bool
	Addresses []string
	MTU       int
	Received  uint64
	Sent      uint64
}

// Way is a line of the system's table of routes.
type Way struct {
	To     string `json:"to"` // a network, or "default" for all others
	Via    string `json:"via,omitempty"`
	Device string `json:"device"`
	Metric int    `json:"metric,omitempty"`
	// Of says where it comes from: "own" (the owner's), "network", "docker", "machines",
	// "tailscale" or "vpn".
	Of string `json:"of"`
}

// Details are what a card says about itself.
type Details struct {
	MAC      string `json:"mac"`
	Name     string `json:"name"`
	Maker    string `json:"maker,omitempty"`
	Product  string `json:"product,omitempty"`
	Driver   string `json:"driver,omitempty"`
	Firmware string `json:"firmware,omitempty"`
	Mbit     int    `json:"mbit,omitempty"`
	Best     int    `json:"best_mbit,omitempty"` // what it could do
	Duplex   string `json:"duplex,omitempty"`    // "full" or "half"
	MTU      int    `json:"mtu,omitempty"`
	// Since the server started.
	BadIn   uint64 `json:"bad_received"` // packets that were damaged
	BadOut  uint64 `json:"bad_sent"`
	LostIn  uint64 `json:"lost_received"` // packets that nobody could take in time
	LostOut uint64 `json:"lost_sent"`
	// Slow means that the connection is slower than the card, as with a bad cable.
	Slow bool `json:"slow,omitempty"`
}

// Places lists all connections: those that are set up, and cards that nobody set up.
func (c Config) Places(cards []Card) []Place {
	names := map[string]string{}
	for _, x := range cards {
		names[x.MAC] = x.Name
	}
	out, used := []Place{}, map[string]bool{}
	for i, l := range c.Links {
		if len(l.Cards) == 0 {
			continue
		}
		n := strconv.Itoa(i)
		p := Place{ID: l.Cards[0]}
		for _, m := range l.Cards {
			used[m] = true
			if names[m] != "" {
				p.Cards = append(p.Cards, names[m])
			}
		}
		switch {
		case l.Bridge:
			p.Device = "br" + n
		case l.Bond != "":
			p.Device = "bond" + n
		default:
			p.Device = names[l.Cards[0]]
		}
		out = append(out, p)
		for _, v := range l.VLANs {
			d := "lan"
			if v.Bridge {
				d = "br"
			}
			out = append(out, Place{ID: fmt.Sprintf("%s.%d", p.ID, v.ID), Device: fmt.Sprintf("%s%s.%d", d, n, v.ID), Cards: p.Cards, VLAN: v.ID})
		}
	}
	for _, x := range cards {
		if !used[x.MAC] {
			out = append(out, Place{ID: x.MAC, Device: x.Name, Cards: []string{x.Name}, Auto: true})
		}
	}
	return out
}

// route is what "ip -json route" says.
type route struct {
	Type    string `json:"type"`
	Dst     string `json:"dst"`
	Gateway string `json:"gateway"`
	Via     struct {
		Host string `json:"host"`
	} `json:"via"`
	Dev    string `json:"dev"`
	Table  any    `json:"table"`
	Metric int    `json:"metric"`
	Hops   []struct {
		Gateway string `json:"gateway"`
		Dev     string `json:"dev"`
	} `json:"nexthops"`
}

// ways reads the kernel's table. own are the routes that the owner made.
func ways(b []byte, own []Route) []Way {
	var all []route
	json.Unmarshal(b, &all)
	out := []Way{}
	for _, r := range all {
		if r.Dst == "" || !slices.Contains([]string{"", "unicast"}, r.Type) || r.Dst == "ff00::/8" || strings.HasPrefix(r.Dst, "fe80::/") || r.Dev == "lo" {
			continue
		}
		if len(r.Hops) > 0 {
			r.Gateway, r.Dev = r.Hops[0].Gateway, r.Hops[0].Dev
		}
		w := Way{To: r.Dst, Via: r.Gateway, Device: r.Dev, Metric: r.Metric, Of: "network"}
		if w.Via == "" {
			w.Via = r.Via.Host
		}
		switch d := r.Dev; {
		case d == "docker0" || strings.HasPrefix(d, "br-") || strings.HasPrefix(d, "veth"):
			w.Of = "docker"
		case strings.HasPrefix(d, "virbr") || strings.HasPrefix(d, "vnet"):
			w.Of = "machines"
		case strings.HasPrefix(d, "tailscale"):
			w.Of = "tailscale"
		case strings.HasPrefix(d, "wg"):
			w.Of = "vpn"
		}
		for _, o := range own {
			if same(o.To, w.To) && o.Via == w.Via {
				w.Of = "own"
			}
		}
		out = append(out, w)
	}
	rank := []string{"own", "network", "vpn", "tailscale", "machines", "docker"}
	slices.SortStableFunc(out, func(a, b Way) int { return slices.Index(rank, a.Of) - slices.Index(rank, b.Of) })
	return out
}

// same compares two networks. The kernel writes one address without a size.
func same(a, b string) bool {
	if b == "default" {
		return a == "0.0.0.0/0" || a == "::/0"
	}
	p, err := netip.ParsePrefix(a)
	if x, e := netip.ParseAddr(b); e == nil && err == nil {
		return p.Bits() == p.Addr().BitLen() && p.Addr() == x
	}
	q, e := netip.ParsePrefix(b)
	return err == nil && e == nil && p == q
}

// abilities reads what ethtool says about a card.
func (d *Details) abilities(s string) {
	in := false
	for l := range strings.Lines(s) {
		k, v, ok := strings.Cut(strings.TrimSpace(l), ":")
		if ok {
			in = k == "Supported link modes"
		} else {
			v = k
		}
		if in {
			for _, f := range strings.Fields(v) {
				n, _, _ := strings.Cut(f, "base")
				if x, err := strconv.Atoi(n); err == nil {
					d.Best = max(d.Best, x)
				}
			}
		}
	}
	d.Slow = d.Mbit > 0 && d.Mbit < 1000 && d.Best >= 1000
}

// Ports are those of the services that can be limited to some connections.
type Ports struct {
	Pages []int
	SSH   int
}

// Answers says where the server answers: the IDs of places, "vpn" or "tailscale". An empty
// list stands for all.
type Answers struct {
	Pages  []string `toml:"pages,omitempty" json:"pages"`
	Shares []string `toml:"shares,omitempty" json:"shares"`
	SSH    []string `toml:"ssh,omitempty" json:"ssh"`
}

func (a Answers) any() bool { return len(a.Pages)+len(a.Shares)+len(a.SSH) > 0 }

// clearRules removes ours.
const clearRules = "add table inet arknas_answers\ndelete table inet arknas_answers\n"

// Rules are for nft. A service whose places are all gone, for example because a card was
// taken out, answers everywhere again: better there than nowhere. Containers and virtual
// machines on this server aren't connections, and can always ask.
func (a Answers) Rules(all []Place, p Ports) string {
	if !a.any() {
		return clearRules
	}
	b := &strings.Builder{}
	b.WriteString(clearRules + "table inet arknas_answers {\n\tchain input {\n\t\ttype filter hook input priority filter - 5; policy accept;\n\t\tiifname \"lo\" accept\n\t\tct state established,related accept\n")
	for _, n := range []string{"docker*", "br-*", "veth*", "virbr*"} {
		fmt.Fprintf(b, "\t\tiifname %q accept\n", n)
	}
	rule := func(ids []string, kinds ...string) {
		var at []string
		for _, x := range all {
			if slices.Contains(ids, x.ID) && x.Device != "" {
				at = append(at, x.Device)
			}
		}
		if len(at) == 0 {
			return
		}
		for _, k := range kinds {
			kind, ports, _ := strings.Cut(k, " ")
			to, how := fmt.Sprintf("%s dport { %s }", kind, ports), "reject"
			if kind == "tcp" {
				how = "reject with tcp reset"
			}
			for _, d := range at {
				fmt.Fprintf(b, "\t\tiifname %q %s accept\n", d, to)
			}
			fmt.Fprintf(b, "\t\t%s %s\n", to, how)
		}
	}
	var pages []string
	for _, n := range p.Pages {
		if n > 0 {
			pages = append(pages, strconv.Itoa(n))
		}
	}
	if len(pages) > 0 {
		rule(a.Pages, "tcp "+strings.Join(pages, ", "))
	}
	rule(a.Shares, "tcp 111, 139, 445, 2049, 5357, 20048-20050", "udp 111, 3702, 20048-20050")
	if p.SSH > 0 {
		rule(a.SSH, "tcp "+strconv.Itoa(p.SSH))
	}
	b.WriteString("\t}\n}\n")
	return b.String()
}

// Asked is how a name server did.
type Asked struct {
	Server string `json:"server"`
	Works  bool   `json:"works"`
	Millis int    `json:"milliseconds,omitempty"`
	Why    string `json:"why,omitempty"`
}
