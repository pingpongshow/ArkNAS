package manage

import (
	"fmt"
	"net/http"

	"arrayinspect/internal/access"
	"arrayinspect/internal/notify"
	"arrayinspect/internal/rest"
	"arrayinspect/internal/ups"
	"arrayinspect/internal/users"
)

func upsRoutes() []Route {
	return []Route{
		{rest.Route{Method: "GET", Path: "/ups", Says: "The battery backup (UPS): what it says, and when the server is switched off.", Out: ups.View{}}, Right{Group: "system"}, func(s *Server, _ http.ResponseWriter, _ *http.Request, _ access.Who) (any, error) {
			return s.UPS.View(), nil
		}},
		{rest.Route{Method: "PUT", Path: "/ups", Says: "Changes the settings for it.", In: ups.Settings{}, Out: ups.View{}}, Right{Group: "settings", Change: true}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x ups.Settings
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			if err := s.UPS.Set(x); err != nil {
				return nil, refuse(err)
			}
			return s.UPS.View(), nil
		}},
		{rest.Route{Method: "GET", Path: "/ups/values", Says: "Everything the UPS says, in its own words. Only administrators see serial numbers.", Out: []ups.Value{}}, Right{Group: "system"}, func(s *Server, _ http.ResponseWriter, _ *http.Request, who access.Who) (any, error) {
			return s.UPS.Values(who.Local || who.Role == users.Admin && who.Token == ""), nil
		}},
		{rest.Route{Method: "POST", Path: "/ups/test", Says: "Lets the UPS test its battery for some seconds, with everything that is connected to it as the load.", Out: ups.View{}}, Right{Group: "settings", Change: true}, func(s *Server, _ http.ResponseWriter, _ *http.Request, _ access.Who) (any, error) {
			if err := s.UPS.Test(); err != nil {
				return nil, refuse(err)
			}
			return s.UPS.View(), nil
		}},
	}
}

func upsFacts(v ups.View, silent string, add func(key string, l notify.Level, title, text, do, page string)) {
	const page = "/settings/ups"
	switch {
	case v.Ending != "": // that has been told
	case silent != "":
		add("ups:silent", notify.Warning, "The battery backup (UPS) doesn't answer", silent, "Look at its cable. If the power fails now, the server isn't switched off in time", page)
	case v.State != nil && v.State.Battery:
		text := "The server runs on the battery of its UPS."
		if c := v.State.Charge; c != nil {
			text += fmt.Sprintf(" It's charged to %d%%", *c)
			if l := v.State.Left; l != nil {
				text += fmt.Sprintf(", and lasts for about %d minutes", *l/60)
			}
			text += "."
		}
		add("ups:battery", notify.Urgent, "The power has failed", text, "The server is switched off before the battery is empty", page)
	}
	if v.State != nil && v.State.Replace {
		add("ups:replace", notify.Warning, "The battery of the UPS is worn out", "It says so itself.", "Replace its battery", page)
	}
}
