package manage

import (
	"context"
	"net/http"
	"time"

	"arrayinspect/internal/access"
	"arrayinspect/internal/ddns"
	"arrayinspect/internal/rest"
)

func ddnsRoutes() []Route {
	r := func(method, path, says string, right Right, in, out any, do func(*Server, http.ResponseWriter, *http.Request, access.Who) (any, error)) Route {
		return Route{rest.Route{Method: method, Path: path, Says: says, In: in, Out: out}, right, do}
	}
	read, change := Right{Group: "network"}, Right{Group: "network", Change: true, Admin: true}
	return []Route{
		r("GET", "/ddns", "Dynamic DNS: names on the internet that follow the public address of the home network. Tokens are never shown.", read, nil, ddns.View{}, func(s *Server, _ http.ResponseWriter, _ *http.Request, _ access.Who) (any, error) {
			return s.DDNS.View(), nil
		}),
		r("PUT", "/ddns", "Changes dynamic DNS. The whole list is given; a token left empty stays as it was.", change, ddns.Settings{}, ddns.View{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x ddns.Settings
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			if err := s.DDNS.Set(x); err != nil {
				return nil, refuse(err)
			}
			go func() { // at once, so that the page shows how it went
				ctx, done := context.WithTimeout(context.Background(), 2*time.Minute)
				defer done()
				s.DDNS.Again(ctx)
			}()
			return s.DDNS.View(), nil
		}),
		r("POST", "/ddns/update", "Looks at the public address now, and tells every name, also without a change.", change, nil, ddns.View{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			ctx, done := context.WithTimeout(q.Context(), time.Minute)
			defer done()
			s.DDNS.Again(ctx)
			return s.DDNS.View(), nil
		}),
	}
}
