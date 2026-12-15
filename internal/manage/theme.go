package manage

import (
	"net/http"

	"arrayinspect/internal/access"
	"arrayinspect/internal/rest"
	"arrayinspect/internal/theme"
)

func themeRoutes() []Route {
	r := func(method, path, says string, right Right, in, out any, do func(*Server, http.ResponseWriter, *http.Request, access.Who) (any, error)) Route {
		return Route{rest.Route{Method: method, Path: path, Says: says, In: in, Out: out}, right, do}
	}
	put := func(name func(access.Who) string) func(*Server, http.ResponseWriter, *http.Request, access.Who) (any, error) {
		return func(s *Server, _ http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
			var x theme.Choice
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			if err := s.Themes.Set(name(who), x); err != nil {
				return nil, refuse(err)
			}
			return s.Themes.Of(name(who)), nil
		}
	}
	return []Route{
		r("GET", "/auth/look", "How the pages look for whoever asks. Those who aren't signed in get what is meant for everybody.", Open, nil, theme.Choice{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			who, err := s.who(q)
			if err != nil {
				who.Name = ""
			}
			return s.Themes.Of(who.Name), nil
		}),
		r("PUT", "/auth/look", "Changes that for oneself. A theme has only values: no code, no pictures and no links.", Own, theme.Choice{}, theme.Choice{}, put(func(w access.Who) string { return w.Name })),
		r("PUT", "/auth/look/common", "Changes the language of the whole server, and how it writes dates and times. It applies to the page to sign in, and to all who haven't chosen their own.", Right{Group: "settings", Change: true, Person: true, Admin: true}, theme.Common{}, theme.Choice{}, func(s *Server, _ http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
			x := s.Themes.Of("").Common
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			if err := s.Themes.SetCommon(x); err != nil {
				return nil, refuse(err)
			}
			return s.Themes.Of(who.Name), nil
		}),
		r("PUT", "/auth/look/everybody", "Changes it for the page to sign in, and for those who have chosen nothing.", Right{Person: true, Admin: true}, theme.Choice{}, theme.Choice{}, put(func(access.Who) string { return "" })),
	}
}
