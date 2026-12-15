package manage

import (
	"net/http"
	"net/netip"

	"arrayinspect/internal/access"
	"arrayinspect/internal/firewall"
	"arrayinspect/internal/notify"
	"arrayinspect/internal/rest"
)

func firewallRoutes() []Route {
	r := func(method, path, says string, right Right, in, out any, do func(*Server, http.ResponseWriter, *http.Request, access.Who) (any, error)) Route {
		return Route{rest.Route{Method: method, Path: path, Says: says, In: in, Out: out}, right, do}
	}
	return []Route{
		r("GET", "/firewall", "Which computers may reach the server itself, and which of its services. Containers' ports are open to everybody whom the router lets through.", Right{Group: "network"}, nil, firewall.View{}, func(s *Server, _ http.ResponseWriter, _ *http.Request, _ access.Who) (any, error) {
			return s.Firewall.View(), nil
		}),
		r("PUT", "/firewall", "Changes that. Nobody can lock out the computer from which they ask.", Right{Group: "network", Change: true, Person: true, Admin: true}, firewall.Settings{}, firewall.View{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x firewall.Settings
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			from, _ := netip.ParseAddr(client(q))
			if err := s.Firewall.Set(x, from); err != nil {
				return nil, refuse(err)
			}
			return s.Firewall.View(), nil
		}),
	}
}

func firewallFacts(v firewall.View, add func(key string, l notify.Level, title, text, do, page string)) {
	if v.Why != "" {
		add("firewall:", notify.Warning, "The firewall isn't as it should be", v.Why, "Save its settings again", "/settings/firewall")
	}
}
