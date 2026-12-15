package manage

import (
	"cmp"
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"arrayinspect/internal/access"
	"arrayinspect/internal/network"
	"arrayinspect/internal/outgoing"
	"arrayinspect/internal/rest"
)

// Trying is a change of the network that has to be confirmed over the new connection.
type Trying struct {
	Key   string    `json:"key"`
	Until time.Time `json:"until"`
}

// Nearby are the wireless networks that a card hears.
type Nearby struct {
	Networks []network.Air `json:"networks"`
}

// Routing is the table of routes.
type Routing struct {
	Routes []network.Way `json:"routes"`
}

// NamesTry is for trying name servers.
type NamesTry struct {
	Servers []string `json:"servers"`
	Name    string   `json:"name,omitempty"` // what to look up. Empty for a usual one
}

// NamesTried is how each did.
type NamesTried struct {
	Servers []network.Asked `json:"servers"`
}

// Reach is an address of the server's pages.
type Reach struct {
	URL   string `json:"url"`
	Of    string `json:"of"` // "name", "number", "certificate", "vpn" or "tailscale"
	Works bool   `json:"works"`
	Why   string `json:"why,omitempty"` // it doesn't
}

// Reached are all of them.
type Reached struct {
	Addresses []Reach `json:"addresses"`
}

// Confirm says that the server can be reached.
type Confirm struct {
	Key string `json:"key"`
}

func networkRoutes() []Route {
	r := func(method, path, says string, right Right, in, out any, do func(*Server, http.ResponseWriter, *http.Request, access.Who) (any, error)) Route {
		return Route{rest.Route{Method: method, Path: path, Says: says, In: in, Out: out}, right, do}
	}
	read, change := Right{Group: "network"}, Right{Group: "network", Change: true}
	return []Route{
		r("GET", "/network", "How the network is set up, the network cards, and the server's addresses.", read, nil, network.View{}, func(s *Server, _ http.ResponseWriter, _ *http.Request, _ access.Who) (any, error) {
			return s.Network.Look()
		}),
		r("PUT", "/network", "Changes it, for two minutes. If nobody confirms that with /network/keep by then, the old network comes back. So does a restart of the server. A change that cuts nobody off, such as a description, is saved at once, and the answer has no key then.", change, network.Config{}, Trying{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var c network.Config
			if err := rest.Read(q, &c); err != nil {
				return nil, err
			}
			t, err := s.Network.Try(c)
			if err != nil {
				return nil, refuse(err)
			}
			return Trying{t.Key, t.Until}, nil
		}),
		r("GET", "/network/wifi", "Wireless networks nearby. Say with ?card= which card looks for them.", change, nil, Nearby{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			l, err := s.Network.Scan(q.URL.Query().Get("card"))
			if err != nil {
				return nil, refuse(err)
			}
			return Nearby{l}, nil
		}),
		r("GET", "/network/cards/{mac}", "What a network card says about itself: its maker, its speed, and packets that were damaged or lost.", read, nil, network.Details{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			d, err := s.Network.Card(q.PathValue("mac"))
			return d, refuse(err)
		}),
		r("GET", "/network/routes", "The table of routes: by which way which addresses are reached.", read, nil, Routing{}, func(s *Server, _ http.ResponseWriter, _ *http.Request, _ access.Who) (any, error) {
			return Routing{s.Network.Ways()}, nil
		}),
		r("POST", "/network/names/try", "Asks name servers for a name, to see whether they work. Nothing is changed.", change, NamesTry{}, NamesTried{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x NamesTry
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			l, err := s.Network.Ask(x.Servers, cmp.Or(x.Name, "example.com"))
			return NamesTried{l}, refuse(err)
		}),
		r("GET", "/network/addresses", "All addresses at which the server's pages can be reached, and whether they answer there.", Right{Group: "settings"}, nil, Reached{}, (*Server).reaches),
		r("POST", "/system/proxy/test", "Says whether the internet is reached with these settings, or why not. They aren't saved. Without a proxy it's tried directly.", commander, outgoing.Config{}, outgoing.Tested{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x outgoing.Config
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			t, err := s.Outgoing.Test(q.Context(), x)
			return t, refuse(err)
		}),
		// The server may have another address now, at which nobody is signed in yet. Only the
		// person who made the change knows the key.
		r("POST", "/network/keep", "Confirms a change of the network, of the port of the pages, or of the server's way through a VPN provider, with the key from its answer.", Open, Confirm{}, Accepted{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var c Confirm
			if err := rest.Read(q, &c); err != nil {
				return nil, err
			}
			if is, err := s.keepPorts(c.Key); is || err != nil {
				return Accepted{}, err
			}
			if is, err := s.VPN.Keep(c.Key); is || err != nil {
				return Accepted{}, refuse(err)
			}
			return Accepted{}, refuse(s.Network.Keep(c.Key))
		}),
		r("POST", "/network/undo", "Brings the old network back now.", change, nil, network.View{}, func(s *Server, _ http.ResponseWriter, _ *http.Request, _ access.Who) (any, error) {
			if err := s.Network.Undo(); err != nil {
				return nil, refuse(err)
			}
			return s.Network.Look()
		}),
	}
}

// reaches tries each address from here. That shows a service that doesn't run and a name that
// leads elsewhere, but not a wall between the server and somebody's computer.
func (s *Server) reaches(_ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
	x, _ := s.Book.Load()
	way, port := "https://", ""
	if x.Secure && x.HTTPS != 443 {
		port = ":" + strconv.Itoa(x.HTTPS)
	}
	if !x.Secure {
		way = "http://"
		if x.HTTP != 80 {
			port = ":" + strconv.Itoa(x.HTTP)
		}
	}
	mine := s.Network.Host.Addresses()
	var all []Reach
	add := func(of, host string) {
		h := host
		if a, err := netip.ParseAddr(host); err == nil && a.Is6() {
			h = "[" + host + "]"
		}
		u := way + h + port
		if !slices.ContainsFunc(all, func(r Reach) bool { return r.URL == u }) {
			all = append(all, Reach{URL: u, Of: of})
		}
	}
	add("name", strings.ToLower(s.Host.Name())+".local")
	vpn := s.VPN.View()
	inside, _ := netip.ParsePrefix(vpn.Address)
	tail := s.Tailnet.View()
	six, _ := netip.ParsePrefix(vpn.Six)
	theirs := func(a string) bool { // in a tunnel to others, which isn't a way to these pages
		return slices.ContainsFunc(vpn.Tunnels, func(t vpnTunnel) bool {
			return slices.ContainsFunc(t.Addresses, func(x string) bool { x, _, _ = strings.Cut(x, "/"); return x == a })
		})
	}
	for _, a := range mine {
		ip, err := netip.ParseAddr(a)
		switch {
		case err != nil || slices.Contains(tail.IPs, a) || theirs(a):
		case vpn.On && (inside.IsValid() && ip == inside.Addr() || six.IsValid() && ip == six.Addr()):
			add("vpn", a)
		default:
			add("number", a)
		}
	}
	if tail.DNS != "" {
		add("tailscale", strings.TrimSuffix(tail.DNS, "."))
	}
	for _, a := range tail.IPs {
		add("tailscale", a)
	}
	if c, err := s.seeCert(nil, q, access.Who{}); err == nil {
		if c, ok := c.(CertSeen); ok && c.Own {
			for _, n := range c.Names {
				if !strings.HasPrefix(n, "*") && n != "" {
					add("certificate", n)
				}
			}
		}
	}
	var wait sync.WaitGroup
	for i := range all {
		wait.Add(1)
		go func() {
			defer wait.Done()
			all[i].Why = knock(q.Context(), all[i].URL, mine)
			all[i].Works = all[i].Why == ""
		}()
	}
	wait.Wait()
	return Reached{all}, nil
}

// knock says why the server's pages aren't at an address.
func knock(ctx context.Context, u string, mine []string) string {
	h, plain := strings.CutPrefix(u, "http://")
	h = strings.TrimPrefix(h, "https://")
	if !strings.Contains(strings.TrimPrefix(h, "["), ":") || strings.HasSuffix(h, "]") {
		h += map[bool]string{true: ":80", false: ":443"}[plain]
	}
	host, port, err := net.SplitHostPort(h)
	if err != nil {
		return err.Error()
	}
	ctx, done := context.WithTimeout(ctx, 3*time.Second)
	defer done()
	if _, err := netip.ParseAddr(host); err != nil {
		l, err := net.DefaultResolver.LookupHost(ctx, host)
		if err != nil {
			return "this name isn't known in the network"
		}
		if !slices.ContainsFunc(l, func(a string) bool { return slices.Contains(mine, a) }) {
			return "this name leads to " + strings.Join(l, ", ") + ", and not to this server"
		}
		host = l[0]
	}
	// Who it is was found out above. This is only about whether somebody answers.
	c, err := (&tls.Dialer{Config: &tls.Config{InsecureSkipVerify: true}}).DialContext(ctx, "tcp", net.JoinHostPort(host, port))
	if err != nil {
		return "nobody answers there"
	}
	c.Close()
	return ""
}
