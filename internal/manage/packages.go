package manage

import (
	"cmp"
	"context"
	"net/http"
	"net/netip"
	"slices"
	"strings"

	"arrayinspect/internal/access"
	"arrayinspect/internal/extra"
	"arrayinspect/internal/rest"
	"arrayinspect/internal/vm"
)

// PackageChoice is which versions may be fetched.
type PackageChoice struct {
	Version string `json:"version"` // "" for what is recommended, "newest", or such as "580.95.05"
	Auto    bool   `json:"auto"`    // newer ones are fetched by themselves
}

// Graphics is a card of Nvidia in this computer.
type Graphics struct {
	Place  string    `json:"place"` // such as "0000:01:00.0"
	Name   string    `json:"name"`
	Chip   string    `json:"chip,omitempty"`
	Family string    `json:"family,omitempty"`
	Number string    `json:"number"`           // maker and product, such as "10de:2882"
	UUID   string    `json:"uuid,omitempty"`   // the name by which a container can ask for this one
	Driver string    `json:"driver,omitempty"` // what the kernel uses for it now
	Users  []CardFor `json:"users"`
}

// CardFor is who uses a card now.
type CardFor struct {
	Kind string `json:"kind"` // "container" or "machine"
	Name string `json:"name"`
}

func (s *Server) cardsHere(ctx context.Context) ([]Graphics, error) {
	ds, err := s.hardware(vm.Devices)
	if err != nil {
		return nil, err
	}
	out := []Graphics{}
	uuids, numbers := extra.Names("/proc")
	for _, d := range ds {
		if d.Kind != "pci" || !strings.HasPrefix(d.Is, "10de:") || !strings.Contains(d.Class, "controller") || strings.Contains(d.Class, "USB") || strings.Contains(d.Class, "bus") {
			continue
		}
		g := Graphics{Place: d.ID, Number: d.Is, UUID: uuids[d.ID], Driver: d.Runs, Users: []CardFor{}}
		g.Name, g.Chip, g.Family = extra.Family(d.Name)
		if d.By != "" {
			g.Users = append(g.Users, CardFor{"machine", d.By})
		}
		out = append(out, g)
	}
	us, _ := s.Docker.CardUses(ctx) // without Docker, there are none
	for _, u := range us {
		for i, g := range out {
			if slices.ContainsFunc(u.Want, func(w string) bool {
				return w == "all" && g.UUID != "" || w != "" && (w == g.UUID || w == numbers[g.Place])
			}) {
				out[i].Users = append(out[i].Users, CardFor{"container", u.Name})
			}
		}
	}
	return out, nil
}

// packageRoutes are the same for each package.
func packageRoutes() []Route {
	r := func(method, path, about string, right Right, in, out any, do func(*Server, http.ResponseWriter, *http.Request, access.Who) (any, error)) Route {
		return Route{rest.Route{Method: method, Path: path, Says: about, In: in, Out: out}, right, do}
	}
	read, change := Right{Group: "system"}, Right{Group: "system", Change: true, Person: true, Admin: true}
	all := []Route{
		r("GET", "/packages/nvidia/cards", "Nvidia's cards in this computer, and what uses them now.", read, nil, []Graphics{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			return s.cardsHere(q.Context())
		}),
		r("GET", "/packages/intel/cards", "Intel's graphics units in this computer, and which videos they can work with. That is known once the package is installed.", read, nil, []Unit{}, func(s *Server, _ http.ResponseWriter, q *http.Request, w access.Who) (any, error) {
			return s.units(q.Context(), w, s.Intel, "8086", "i915", "xe")
		}),
		r("GET", "/packages/amd/cards", "The same for AMD's.", read, nil, []Unit{}, func(s *Server, _ http.ResponseWriter, q *http.Request, w access.Who) (any, error) {
			return s.units(q.Context(), w, s.AMD, "1002", "amdgpu", "radeon")
		}),
	}
	for _, p := range []struct {
		path, what string
		of         func(*Server) *extra.Manager
		leave      func(*Server, *http.Request) error // refuses what would lock out who asks
	}{
		{"/packages/nvidia", "the package with Nvidia's driver", func(s *Server) *extra.Manager { return s.Extra }, func(*Server, *http.Request) error { return nil }},
		{"/packages/tailscale", "the package with Tailscale", func(s *Server) *extra.Manager { return s.Tail }, (*Server).byTailnet},
		{"/packages/intel", "the package with the programs for Intel's graphics", func(s *Server) *extra.Manager { return s.Intel }, func(*Server, *http.Request) error { return nil }},
		{"/packages/amd", "the package with the programs for AMD's graphics", func(s *Server) *extra.Manager { return s.AMD }, func(*Server, *http.Request) error { return nil }},
	} {
		what := func(s string) string { return strings.ReplaceAll(s, "@", p.what) }
		do := func(f func(*extra.Manager, *http.Request) error) func(*Server, http.ResponseWriter, *http.Request, access.Who) (any, error) {
			return func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
				if err := f(p.of(s), q); err != nil {
					return nil, refuse(err)
				}
				return p.of(s).View(), nil
			}
		}
		all = append(all,
			r("GET", p.path, what("Whether @ is installed, and which versions there are."), read, nil, extra.View{}, do(func(*extra.Manager, *http.Request) error { return nil })),
			r("POST", p.path, what("Installs @ from a file that is sent as the request's body."), change, nil, extra.View{}, do(func(m *extra.Manager, q *http.Request) error { return m.Install(q.Body) })),
			r("POST", p.path+"/fetch", what("Gets @ from the address for updates, in the version that was chosen, and installs it."), change, nil, extra.View{}, do(func(m *extra.Manager, q *http.Request) error {
				return m.Fetch(context.WithoutCancel(q.Context()))
			})),
			r("PUT", p.path, what("Chooses which versions of @ are fetched: empty for what is recommended, \"newest\", or one such as \"580.95.05\"."), change, PackageChoice{}, extra.View{}, do(func(m *extra.Manager, q *http.Request) error {
				var x PackageChoice
				if err := rest.Read(q, &x); err != nil {
					return err
				}
				return m.Choose(x.Version, x.Auto)
			})),
			r("POST", p.path+"/look", what("Looks which versions of @ there are."), change, nil, extra.View{}, do(func(m *extra.Manager, q *http.Request) error { return m.Look(q.Context()) })),
			r("DELETE", p.path, what("Removes @. What uses it goes on until nothing needs it any more, or until the next restart."), change, nil, extra.View{}, func(s *Server, w http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
				if err := p.leave(s, q); err != nil {
					return nil, err
				}
				return do(func(m *extra.Manager, _ *http.Request) error { return m.Remove() })(s, w, q, who)
			}),
		)
	}
	return all
}

// byTailnet refuses to cut the connection by which somebody asks.
func (s *Server) byTailnet(q *http.Request) error {
	if !s.viaTailnet(q) {
		return nil
	}
	name := client(q)
	for _, d := range s.Tailnet.View().Devices {
		if d.IP == name {
			name = d.Name
		}
	}
	return rest.Fail(http.StatusConflict, "refused", "you're connected by Tailscale with %s, and would lock yourself out. Do this at home", name)
}

var tailNet = []netip.Prefix{netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("fd7a:115c:a1e0::/48")}

// viaTailnet says whether a request came by Tailscale.
func (s *Server) viaTailnet(q *http.Request) bool {
	a, err := netip.ParseAddr(cmp.Or(client(q), "-"))
	return err == nil && s.Tailnet.On() && slices.ContainsFunc(tailNet, func(p netip.Prefix) bool { return p.Contains(a.Unmap()) })
}
