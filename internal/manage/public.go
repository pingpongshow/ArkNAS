package manage

import (
	"context"
	"net/http"
	"time"

	"arrayinspect/internal/access"
	"arrayinspect/internal/notify"
	"arrayinspect/internal/public"
	"arrayinspect/internal/rest"
)

// Guard is for the web part: whether names are reached from the internet, and whether the
// server's own pages may be too.
type Guard struct {
	Public bool `json:"public"`
	Admin  bool `json:"admin"`
}

// localNames are the hosts under Local names.
func (s *Server) LocalNames() []string {
	out := []string{}
	if s.Names != nil {
		for _, n := range s.Names.Settings().Names {
			out = append(out, n.Host)
		}
	}
	return out
}

// publicFacts warns about certificates that couldn't be renewed.
func (s *Server) publicFacts(add func(key string, l notify.Level, title, text, do, page string)) {
	if s.Public == nil {
		return
	}
	for _, x := range s.Public.Problems() {
		add("network:public "+x.Host, notify.Warning, "No certificate for "+x.Host, x.Why+".", "Look at Settings, Public addresses", "/settings/public")
	}
}

func (s *Server) publicView() public.View {
	v := s.Public.View()
	if b, err := s.Book.Load(); err == nil {
		v.HTTP, v.HTTPS, v.Safe = b.HTTP, b.HTTPS, b.Secure
	}
	return v
}

func publicRoutes() []Route {
	r := func(method, path, says string, right Right, in, out any, do func(*Server, http.ResponseWriter, *http.Request, access.Who) (any, error)) Route {
		return Route{rest.Route{Method: method, Path: path, Says: says, In: in, Out: out}, right, do}
	}
	read, change := Right{Group: "network"}, Right{Group: "network", Change: true, Person: true, Admin: true}
	none := func(s *Server) error {
		if s.Public == nil {
			return rest.Invalid("public addresses aren't possible here")
		}
		return nil
	}
	return []Route{
		r("GET", "/public", "Public addresses: names under Local names that are reached from the internet, each with a certificate from Let's Encrypt that is renewed by itself.", read, nil, public.View{}, func(s *Server, _ http.ResponseWriter, _ *http.Request, _ access.Who) (any, error) {
			if err := none(s); err != nil {
				return nil, err
			}
			return s.publicView(), nil
		}),
		r("PUT", "/public", "Changes them. The whole list is given. Nothing is reachable from the internet unless the router passes ports 80 and 443 on to the server.", change, public.Settings{}, public.View{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			if err := none(s); err != nil {
				return nil, err
			}
			var x public.Settings
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			if b, _ := s.Book.Load(); x.On && len(x.Names) > 0 && !b.Secure {
				return nil, rest.Invalid("switch https:// on under Settings, Management access first. Public names are only offered with it")
			}
			old := s.Public.Settings()
			if err := s.Public.Set(x); err != nil {
				return nil, refuse(err)
			}
			for _, n := range old.Names { // a name that isn't public any more keeps no certificate
				gone := true
				for _, m := range x.Names {
					gone = gone && m.Host != n.Host
				}
				if gone {
					s.Public.Forget(n.Host)
				}
			}
			s.Public.Tick()
			return s.publicView(), nil
		}),
		r("POST", "/public/{host}/renew", "Gets a new certificate for a name now. It takes up to a few minutes.", change, nil, public.View{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			if err := none(s); err != nil {
				return nil, err
			}
			ctx, done := context.WithTimeout(q.Context(), 8*time.Minute)
			defer done()
			if err := s.Public.Get(ctx, q.PathValue("host")); err != nil {
				return nil, refuse(err)
			}
			return s.publicView(), nil
		}),
	}
}

// The certificates and the account are got again on a new server. A backup isn't encrypted,
// so their keys stay out of it.
func init() { not = append(not, "public") }
