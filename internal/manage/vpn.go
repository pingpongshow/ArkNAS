package manage

import (
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"slices"
	"strings"

	"arrayinspect/internal/access"
	"arrayinspect/internal/docker"
	"arrayinspect/internal/notify"
	"arrayinspect/internal/rest"
	"arrayinspect/internal/takeover"
	"arrayinspect/internal/vpn"
)

// DeviceChange adds a device to the VPN, or changes what it may do.
type DeviceChange struct {
	vpn.Change
	New bool   `json:"new,omitempty"`          // it's added
	Own string `json:"own_password,omitempty"` // for that, one's own password is needed
}

// DeviceAnswer has what a new device needs. It's shown once.
type DeviceAnswer struct {
	Text    string `json:"text,omitempty"`    // a file for WireGuard
	Picture string `json:"picture,omitempty"` // the same as a square code, as the path of an SVG
	Size    int    `json:"picture_size,omitempty"`
}

type vpnTunnel = vpn.SeenTunnel

// VPNSeen is the VPN, and which containers use a provider.
type VPNSeen struct {
	vpn.View
	Containers map[string][]string `json:"containers"` // by the tunnel's id, also those of groups
	// Leaky are those of them that are also in another network. Docker may choose that one for
	// their way to the internet.
	Leaky []string `json:"leaky,omitempty"`
}

// TunnelFile brings in a tunnel that somebody else made.
type TunnelFile struct {
	vpn.TunnelChange
	Kind string `json:"kind"` // "home" or "provider"
	File string `json:"file"` // of WireGuard
	Own  string `json:"own_password"`
}

// TunnelAnswer is what came of it.
type TunnelAnswer struct {
	ID    string   `json:"id,omitempty"`
	Notes []string `json:"notes,omitempty"` // what is different from the file
}

// TunnelSet changes a tunnel.
type TunnelSet struct {
	vpn.TunnelChange
	Containers *[]string `json:"containers,omitempty"` // exactly these use a provider. Without it, they stay
}

// OwnPassword asks for what only its owner may see.
type OwnPassword struct {
	Own string `json:"own_password"`
}

func vpnRoutes() []Route {
	r := func(method, path, says string, right Right, in, out any, do func(*Server, http.ResponseWriter, *http.Request, access.Who) (any, error)) Route {
		return Route{rest.Route{Method: method, Path: path, Says: says, In: in, Out: out}, right, do}
	}
	read, change := Right{Group: "network"}, Right{Group: "network", Change: true, Person: true, Admin: true}
	return []Route{
		r("GET", "/vpn", "The VPN: own devices that reach the server from outside, other homes, and providers.", read, nil, VPNSeen{}, func(s *Server, _ http.ResponseWriter, _ *http.Request, _ access.Who) (any, error) {
			return s.vpnSeen(), nil
		}),
		r("PUT", "/vpn", "Switches it on or off, and changes how it's reached.", change, vpn.Settings{}, VPNSeen{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x vpn.Settings
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			if v := s.VPN.View(); !x.On || x.Port != v.Port || x.Address != v.Address {
				if err := s.byVPN(q, ""); err != nil {
					return nil, err
				}
			}
			if err := s.VPN.Set(x); err != nil {
				return nil, refuse(err)
			}
			return s.vpnSeen(), nil
		}),
		r("PUT", "/vpn/devices/{name}", "Adds a device or another home, or changes what one may reach. The answer for a new one, or with \"again\", has its key, which nobody can see again.", change, DeviceChange{}, DeviceAnswer{}, (*Server).putDevice),
		r("DELETE", "/vpn/devices/{name}", "Removes a device. Its key is worth nothing then.", change, nil, VPNSeen{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			if err := s.byVPN(q, q.PathValue("name")); err != nil {
				return nil, err
			}
			if err := s.VPN.Remove(q.PathValue("name")); err != nil {
				return nil, refuse(err)
			}
			return s.vpnSeen(), nil
		}),
		r("POST", "/vpn/tunnels", "Brings in a tunnel to another home or to a provider, from a file of WireGuard.", change, TunnelFile{}, TunnelAnswer{}, (*Server).bringTunnel),
		r("PUT", "/vpn/tunnels/{id}", "Changes a tunnel. If the whole server takes another way to the internet then, the answer has a key, and the change is undone after two minutes unless /network/keep gets it.", change, TunnelSet{}, vpn.Trial{}, (*Server).putTunnel),
		r("DELETE", "/vpn/tunnels/{id}", "Removes a tunnel with its keys.", change, nil, VPNSeen{}, (*Server).dropTunnel),
		r("POST", "/vpn/tunnels/{id}/file", "The file of a tunnel with its keys.", change, OwnPassword{}, DeviceAnswer{}, func(s *Server, _ http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
			var x OwnPassword
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			if err := s.Keeper.Again(who, x.Own, client(q)); err != nil {
				return nil, err
			}
			t, err := s.VPN.Copy(q.PathValue("id"))
			return DeviceAnswer{Text: t}, refuse(err)
		}),
		r("POST", "/vpn/undo", "Brings back the server's old way to the internet now, without waiting.", change, nil, VPNSeen{}, func(s *Server, _ http.ResponseWriter, _ *http.Request, _ access.Who) (any, error) {
			if err := s.VPN.Undo(); err != nil {
				return nil, refuse(err)
			}
			return s.vpnSeen(), nil
		}),
		r("POST", "/vpn/outside", "Asks a computer on the internet for the home's address, and where the name of the home leads.", change, nil, vpn.Outside{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			return s.VPN.Look(q.Context()), nil
		}),
	}
}

func (s *Server) vpnSeen() VPNSeen {
	v := VPNSeen{View: s.VPN.View(), Containers: map[string][]string{}}
	if s.Docker == nil {
		return v
	}
	if !slices.ContainsFunc(v.Tunnels, func(t vpnTunnel) bool { return t.Network != "" }) {
		return v
	}
	names := s.Docker.Names()
	slices.Sort(names)
	inside, only := s.Docker.Inside()
	for _, t := range v.Tunnels {
		if t.Network == "" {
			continue
		}
		v.Containers[t.ID] = []string{}
		for _, n := range inside[t.Network] { // those of groups
			if !slices.Contains(names, n) {
				if v.Containers[t.ID] = append(v.Containers[t.ID], n); only[n] > 1 {
					v.Leaky = append(v.Leaky, n)
				}
			}
		}
		for _, n := range names {
			a, ok := s.Docker.App(n)
			in := a.Network == t.Network || slices.ContainsFunc(a.Links, func(l docker.Link) bool { return l.Network == t.Network })
			if !ok || !in {
				continue
			}
			if v.Containers[t.ID] = append(v.Containers[t.ID], n); len(a.Links) > 0 {
				v.Leaky = append(v.Leaky, n)
			}
		}
	}
	return v
}

// vpnNets makes Docker's networks fit the providers.
func (s *Server) vpnNets(gone string) error {
	x := s.Docker.Settings()
	x.Networks = slices.Clone(x.Networks)
	n := len(x.Networks)
	x.Networks = slices.DeleteFunc(x.Networks, func(o docker.Network) bool { return gone != "" && o.Name == gone })
	changed := len(x.Networks) != n
	for _, t := range s.VPN.View().Tunnels {
		if t.Network == "" || t.Network == gone || slices.ContainsFunc(x.Networks, func(o docker.Network) bool { return o.Name == t.Network }) {
			continue
		}
		x.Networks, changed = append(x.Networks, docker.Network{Name: t.Network, Driver: "bridge", Subnet: t.Subnet}), true
	}
	if !changed {
		return nil
	}
	return s.Docker.SetSettings(x)
}

func (s *Server) bringTunnel(_ http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
	var x TunnelFile
	if err := rest.Read(q, &x); err != nil {
		return nil, err
	}
	if x.Kind != "home" && x.Kind != "provider" {
		return nil, rest.Invalid("a tunnel goes to another home or to a provider")
	}
	if err := s.Keeper.Again(who, x.Own, client(q)); err != nil {
		return nil, err
	}
	id, notes, err := s.VPN.Bring(x.Kind, x.File, x.TunnelChange)
	if err != nil {
		return nil, refuse(err)
	}
	if x.Kind == "provider" && s.Docker != nil {
		if err := s.vpnNets(""); err != nil {
			notes = append(notes, "Docker's network for it can't be made yet: "+err.Error())
		}
	}
	return TunnelAnswer{id, notes}, nil
}

func (s *Server) tunnel(id string) (t vpn.SeenTunnel, err error) {
	for _, t := range s.VPN.View().Tunnels {
		if t.ID == id {
			return t, nil
		}
	}
	return t, rest.Fail(http.StatusNotFound, "unknown", "there is no such tunnel")
}

func (s *Server) putTunnel(_ http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
	t, err := s.tunnel(q.PathValue("id"))
	if err != nil {
		return nil, err
	}
	x := TunnelSet{TunnelChange: vpn.TunnelChange{Name: t.Name, On: t.On, May: t.May, To: t.To, Whole: t.Whole}}
	if err := rest.Read(q, &x); err != nil {
		return nil, err
	}
	if t.Kind == "home" && (!x.On || x.May != t.May) {
		if err := s.byVPN(q, t.Name); err != nil {
			return nil, err
		}
	}
	var move []docker.App
	if x.Containers != nil && t.Kind == "provider" && s.Docker != nil {
		if move, err = s.moved(t, *x.Containers); err != nil {
			return nil, refuse(err)
		}
	}
	var out vpn.Trial
	if x.Name != t.Name || x.On != t.On || x.May != t.May || !slices.Equal(x.To, t.To) || x.Whole != t.Whole {
		if out, err = s.VPN.Alter(t.ID, x.TunnelChange); err != nil {
			return nil, refuse(err)
		}
	}
	if len(move) > 0 {
		if err := s.vpnNets(""); err != nil {
			return nil, refuse(err)
		}
	}
	for _, a := range move {
		if _, err := s.Docker.SetApp(a.Name, a, who.Name); err != nil {
			return nil, refuse(err)
		}
	}
	return out, nil
}

// moved says how containers have to change so that exactly those of a list use a provider.
func (s *Server) moved(t vpn.SeenTunnel, want []string) (out []docker.App, err error) {
	names := s.Docker.Names()
	for _, n := range want {
		if !slices.Contains(names, n) {
			return nil, fmt.Errorf("there is no container %s", n)
		}
	}
	for _, n := range names {
		a, ok := s.Docker.App(n)
		in, should := a.Network == t.Network, slices.Contains(want, n)
		switch {
		case !ok || in == should:
			continue
		case !should:
			a.Network = "bridge"
		case len(a.Links) > 0:
			return nil, fmt.Errorf("%s is in more than one network, so it could go past the provider. Take it out of the others in its settings first", n)
		case a.Network == "host":
			return nil, fmt.Errorf("%s uses the server's own network, so its ports aren't known. Choose the network %s in its settings, and say there which ports it has", n, t.Network)
		case strings.HasPrefix(a.Network, "container:"):
			return nil, fmt.Errorf("%s uses the network of %s. It goes where that one goes, so choose that one", n, strings.TrimPrefix(a.Network, "container:"))
		default:
			a.Network = t.Network
		}
		a.Address = ""
		out = append(out, a)
	}
	return out, nil
}

func (s *Server) dropTunnel(_ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
	t, err := s.tunnel(q.PathValue("id"))
	if err != nil {
		return nil, err
	}
	if t.Kind == "home" {
		if err := s.byVPN(q, t.Name); err != nil {
			return nil, err
		}
	} else if in := s.vpnSeen().Containers[t.ID]; len(in) > 0 {
		return nil, rest.Fail(http.StatusConflict, "refused", "%s still use it. Take them out first, so that you decide how they reach the internet", strings.Join(in, ", "))
	}
	if t.Network != "" && s.Docker != nil {
		if err := s.vpnNets(t.Network); err != nil {
			return nil, refuse(err)
		}
	}
	if err := s.VPN.Drop(t.ID); err != nil {
		return nil, refuse(err)
	}
	return s.vpnSeen(), nil
}

// byVPN refuses to cut the connection by which somebody asks. With a name, it's only about
// that device.
func (s *Server) byVPN(q *http.Request, name string) error {
	a, err := netip.ParseAddr(client(q))
	if err != nil {
		return nil
	}
	if n, ok := s.VPN.By(a.Unmap().String()); ok && (name == "" || n == name) {
		return rest.Fail(http.StatusConflict, "refused", "you're connected by this VPN with %s, and would lock yourself out. Do this at home, or with another device", n)
	}
	return nil
}

func (s *Server) putDevice(_ http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
	var x DeviceChange
	if err := rest.Read(q, &x); err != nil {
		return nil, err
	}
	name := q.PathValue("name")
	there := false
	for _, d := range s.VPN.View().Devices {
		there = there || d.Name == name
	}
	switch {
	case x.New == there:
		return nil, refuse(errors.New(map[bool]string{true: "there is already a device with this name", false: "there is no device with this name"}[there]))
	case x.New || x.Again:
		if x.Again {
			if err := s.byVPN(q, name); err != nil {
				return nil, err
			}
		}
		if err := s.Keeper.Again(who, x.Own, client(q)); err != nil {
			return nil, err
		}
	case x.Off || x.Home:
		if err := s.byVPN(q, name); err != nil {
			return nil, err
		}
	}
	t, err := s.VPN.Put(name, x.Change)
	if err != nil || t == "" {
		return DeviceAnswer{}, refuse(err)
	}
	out := DeviceAnswer{Text: t}
	if x.Public == "" { // otherwise the device has the most important part already
		if out.Picture, out.Size, err = square(t); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// takeVPN uses the one that Unraid had. Its keys are read from the stick only now.
func (s *Server) takeVPN() ([]string, error) {
	var t takeover.Tunnel
	var err error
	switch {
	case s.old.part != "":
		t, err = takeover.FromStickVPN(s.old.part, s.oldDir()+".mount")
	case s.old.folder != "":
		t, err = takeover.VPN(s.old.folder)
	default:
		err = errors.New("read Unraid's stick once more first. The keys of its VPN weren't copied")
	}
	if err != nil {
		return nil, err
	}
	c, notes, err := vpn.FromUnraid(t.File, t.Settings, t.Theirs)
	if err != nil {
		return notes, err
	}
	if c.Reach == "" {
		notes = append(notes, "Unraid didn't note by which name or address your home is reached. Say it in the VPN's settings before you add devices")
	}
	return notes, s.VPN.Take(c)
}

func vpnFacts(v vpn.View, add func(key string, l notify.Level, title, text, do, page string)) {
	if v.Why != "" {
		add("vpn:", notify.Warning, "The VPN doesn't work", v.Why, "", "/settings/vpn")
	}
	for _, t := range v.Tunnels {
		if t.On && t.Why != "" {
			add("vpn:"+t.ID, notify.Warning, "The tunnel "+t.Name+" doesn't work", t.Why, "", "/settings/vpn")
		}
	}
}
