package docker

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"time"
)

// Lan is one of the server's connections at home.
type Lan struct {
	Name    string   `json:"name"`    // such as "br0"
	Address string   `json:"address"` // of the server in it, such as "192.168.1.10/24"
	Gateway string   `json:"gateway,omitempty"`
	Router  bool     `json:"router"`         // the router gave the server this address, so it gives out others too
	Air     bool     `json:"wifi,omitempty"` // wireless
	Near    []string `json:"near"`           // addresses that other devices use there now
}

// Offer is a network that can be switched on as it is. With it, containers get an address of
// their own at home.
type Offer struct {
	Lan
	Network Network `json:"network"`
	Have    bool    `json:"have"` // there is one for this connection already
}

// Offers proposes one network for each connection.
func (m *Manager) Offers() []Offer {
	out := []Offer{}
	have := m.Settings().Networks
	for _, l := range m.Host.Lans() {
		n, ok := l.network()
		if !ok {
			continue
		}
		o := Offer{Lan: l, Network: n}
		o.Have = slices.ContainsFunc(have, func(h Network) bool { return h.Parent == l.Name })
		for i := 2; slices.ContainsFunc(have, func(h Network) bool { return h.Name == o.Network.Name }); i++ {
			o.Network.Name = fmt.Sprint(n.Name, i)
		}
		out = append(out, o)
	}
	if len(out) > 1 { // otherwise their names say nothing
		for i := range out {
			out[i].Network.Name += "-" + strings.NewReplacer(".", "-", "@", "-").Replace(out[i].Lan.Name)
		}
	}
	return out
}

func (l Lan) network() (Network, bool) {
	p, err := netip.ParsePrefix(l.Address)
	if err != nil || !p.Addr().Is4() || p.Bits() > 29 {
		return Network{}, false
	}
	n := Network{Name: "home", Driver: "macvlan", Parent: l.Name, Subnet: p.Masked().String(), Gateway: l.Gateway}
	if l.Air { // a wireless card has only one hardware address
		n.Driver = "ipvlan"
	}
	if g, err := netip.ParseAddr(l.Gateway); err != nil || !p.Contains(g) {
		n.Gateway = ""
	}
	if r, ok := quiet(p.Masked(), append([]string{p.Addr().String(), n.Gateway}, l.Near...)); ok {
		n.Range = r.String()
	}
	return n, true
}

// quiet looks for 16 addresses near the end of a network in which nobody is. Routers mostly
// give out those before.
func quiet(in netip.Prefix, used []string) (netip.Prefix, bool) {
	bits := max(28, in.Bits()+2)
	if bits > 30 {
		return netip.Prefix{}, false
	}
	size := uint32(1) << (32 - bits)
	b := in.Addr().As4()
	first := uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
	count := uint32(1) << (bits - in.Bits())
	// The last one has the address that means everybody, and the first one that of the network.
	for i, n := count-2, 0; i >= 1 && n < 64; i, n = i-1, n+1 {
		a := first + i*size
		p := netip.PrefixFrom(netip.AddrFrom4([4]byte{byte(a >> 24), byte(a >> 16), byte(a >> 8), byte(a)}), bits)
		if !slices.ContainsFunc(used, func(s string) bool { x, err := netip.ParseAddr(s); return err == nil && p.Contains(x) }) {
			return p, true
		}
	}
	return netip.Prefix{}, false
}

// Way leads from the server to containers that have an address of their own.
type Way struct {
	Parent, Driver string
	To             []string // their addresses
}

// reach makes the ways that are needed now. Without containers, none is left.
func (m *Manager) reach(bs []Box) error {
	s := m.Settings()
	ways := map[string]*Way{}
	if s.Reach {
		for _, n := range s.Networks {
			if n.Driver == "bridge" || n.Internal {
				continue
			}
			for _, b := range bs {
				x, ok := b.NetworkSettings.Networks[n.Name]
				if a, err := netip.ParseAddr(x.IPAddress); !ok || err != nil || !a.Is4() || b.State != "running" && b.State != "paused" {
					continue
				}
				w := ways[n.Parent]
				if w == nil {
					w = &Way{Parent: n.Parent, Driver: n.Driver}
					ways[n.Parent] = w
				}
				if !slices.Contains(w.To, x.IPAddress) {
					w.To = append(w.To, x.IPAddress)
				}
			}
		}
	}
	var all []Way
	for _, w := range ways {
		slices.Sort(w.To)
		all = append(all, *w)
	}
	slices.SortFunc(all, func(a, b Way) int { return cmp.Compare(a.Parent, b.Parent) })
	now := "made" + fmt.Sprint(all)
	m.mu.Lock()
	same, look := m.reached == now, time.Since(m.lookedAt) >= reachLook
	if same && look {
		m.lookedAt = time.Now()
	}
	m.mu.Unlock()
	// What was made is looked at now and then: the server may have got its address only after
	// the first try, or got another one, or something else removed a way.
	if same && (!look || m.Host.Reached(all)) {
		return nil
	}
	err := m.Host.Reach(all)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reached, m.lookedAt = "", time.Now()
	if err == nil {
		m.reached, m.reachWhy = now, ""
		return nil
	}
	if why := err.Error(); why != m.reachWhy { // it's tried again each time, but said once
		m.reachWhy = why
		return fmt.Errorf("the server and the containers with an address of their own can't reach each other: %w", err)
	}
	return nil
}

// reachLook is how often the ways are looked at.
var reachLook = time.Minute

// NetSeen is one of Docker's networks, as people see it.
type NetSeen struct {
	Name     string  `json:"name"`
	Kind     string  `json:"kind"` // "usual", "host", "none", "own", "compose" or "other"
	Driver   string  `json:"driver"`
	Stack    string  `json:"stack,omitempty"` // the Compose file that made it. It vanishes with it
	Subnet   string  `json:"subnet,omitempty"`
	Gateway  string  `json:"gateway,omitempty"`
	Range    string  `json:"range,omitempty"`
	Parent   string  `json:"parent,omitempty"`
	Internal bool    `json:"internal,omitempty"`
	There    bool    `json:"there"` // Docker has made it
	Used     []InNet `json:"used"`
}

// InNet is a container in a network.
type InNet struct {
	Name    string `json:"name"`
	Address string `json:"address,omitempty"`
}

// Networks lists all of them, the usual ones first.
func (m *Manager) Networks(ctx context.Context) ([]NetSeen, error) {
	out := []NetSeen{}
	s := m.Settings()
	own := func(name string) int {
		return slices.IndexFunc(s.Networks, func(n Network) bool { return n.Name == name })
	}
	if m.up() == nil {
		ns, err := m.Engine.Nets(ctx)
		if err != nil {
			return nil, err
		}
		bs, err := m.Engine.Boxes(ctx)
		if err != nil {
			return nil, err
		}
		for _, n := range ns {
			x := NetSeen{Name: n.Name, Driver: n.Driver, Stack: n.Labels[project], Internal: n.Internal, Parent: n.Options["parent"], There: true, Used: []InNet{}, Kind: "other"}
			switch {
			case n.Name == "bridge":
				x.Kind = "usual"
			case n.Name == "host" || n.Name == "none":
				x.Kind = n.Name
			case own(n.Name) >= 0:
				x.Kind = "own"
			case x.Stack != "":
				x.Kind = "compose"
			}
			for _, r := range n.IPAM.Config {
				if p, err := netip.ParsePrefix(r.Subnet); err == nil && p.Addr().Is4() {
					x.Subnet, x.Gateway, x.Range = r.Subnet, r.Gateway, r.IPRange
				}
			}
			for _, b := range bs {
				if a, ok := b.NetworkSettings.Networks[n.Name]; ok {
					x.Used = append(x.Used, InNet{b.Name(), a.IPAddress})
				}
			}
			slices.SortFunc(x.Used, func(a, b InNet) int { return cmp.Compare(a.Name, b.Name) })
			out = append(out, x)
		}
	} else {
		for _, n := range [][3]string{{"bridge", "usual", "bridge"}, {"host", "host", "host"}, {"none", "none", "null"}} {
			out = append(out, NetSeen{Name: n[0], Kind: n[1], Driver: n[2], Used: []InNet{}})
		}
	}
	for _, n := range s.Networks {
		if !slices.ContainsFunc(out, func(x NetSeen) bool { return x.Name == n.Name }) {
			out = append(out, NetSeen{Name: n.Name, Kind: "own", Driver: n.Driver, Subnet: n.Subnet, Gateway: n.Gateway, Range: n.Range, Parent: n.Parent, Internal: n.Internal, Used: []InNet{}})
		}
	}
	order := []string{"usual", "host", "none", "own", "compose", "other"}
	slices.SortStableFunc(out, func(a, b NetSeen) int {
		return cmp.Or(cmp.Compare(slices.Index(order, a.Kind), slices.Index(order, b.Kind)), cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)))
	})
	return out, nil
}

// DropNetwork removes one that was left behind and that nobody uses.
func (m *Manager) DropNetwork(ctx context.Context, name string) error {
	l, err := m.Networks(ctx)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(l, func(n NetSeen) bool { return n.Name == name })
	switch {
	case i < 0 || !l[i].There:
		return fmt.Errorf("there is no network %s", name)
	case l[i].Kind == "own":
		return errors.New("remove this network in Docker's settings")
	case l[i].Kind != "other" && l[i].Kind != "compose":
		return errors.New("Docker itself needs this network")
	case len(l[i].Used) > 0:
		return fmt.Errorf("the network %s is still used", name)
	}
	return m.Engine.DropNet(ctx, name)
}

// limits gives all containers that run, or those of one Compose file, the most processes that
// the settings say, unless they say it themselves. They needn't be restarted for that.
func (m *Manager) limits(ctx context.Context, only string) error {
	bs, err := m.Engine.Boxes(ctx)
	if err != nil {
		return err
	}
	most := int64(m.Settings().Pids)
	if most == 0 {
		most = -1
	}
	var bad []error
	for _, b := range bs {
		n := b.Name()
		want := most
		if g := b.Labels[project]; g != "" {
			if _, ok := m.Stack(g); !ok || only != "" && g != only {
				continue
			}
			u, err := m.judge(ctx, g, m.stackDir(g))
			if err != nil || slices.Contains(u.counts, b.Labels[service]) { // the file says it
				continue
			}
		} else if only != "" || b.Labels[ours] != n {
			continue
		} else {
			m.mu.Lock()
			a := m.apps[n]
			m.mu.Unlock()
			if s, err := a.spec(); err != nil || s.HostConfig.PidsLimit != nil {
				continue
			}
		}
		i, err := m.Engine.Inspect(ctx, b.ID)
		if Missing(err) {
			continue
		} else if err != nil {
			return err
		}
		have := int64(-1)
		if p := i.HostConfig.PidsLimit; p != nil && *p > 0 {
			have = *p
		}
		if have != want {
			if err := m.Engine.Limit(ctx, b.ID, want); err != nil {
				bad = append(bad, fmt.Errorf("the most processes of %s can't be set: %w", n, err))
			}
		}
	}
	return errors.Join(bad...)
}
