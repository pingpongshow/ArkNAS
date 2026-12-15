package manage

import (
	"net/http"
	"slices"
	"time"

	"arrayinspect/internal/access"
	"arrayinspect/internal/extra"
	"arrayinspect/internal/notify"
	"arrayinspect/internal/rest"
	"arrayinspect/internal/tailnet"
)

func tailnetRoutes() []Route {
	r := func(method, path, says string, right Right, in, out any, do func(*Server, http.ResponseWriter, *http.Request, access.Who) (any, error)) Route {
		return Route{rest.Route{Method: method, Path: path, Says: says, In: in, Out: out}, right, do}
	}
	change := Right{Group: "network", Change: true, Person: true, Admin: true}
	act := func(path, says string, cuts bool, do func(*Server) error) Route {
		return r("POST", path, says, change, nil, tailnet.View{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			if cuts {
				if err := s.byTailnet(q); err != nil {
					return nil, err
				}
			}
			if err := do(s); err != nil {
				return nil, refuse(err)
			}
			return s.Tailnet.View(), nil
		})
	}
	return []Route{
		// Whoever sees the page to sign in could connect the server to their own devices.
		r("GET", "/tailscale", "The connection to the owner's other devices by Tailscale.", Right{Group: "network"}, nil, tailnet.View{}, func(s *Server, _ http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
			v := s.Tailnet.View()
			v.Via = s.viaTailnet(q)
			if who.Role != "admin" || who.Token != "" {
				v.SignIn = ""
			}
			return v, nil
		}),
		r("GET", "/tailscale/containers", "The containers that are devices of their own in the owner's Tailscale network.", Right{Group: "network"}, nil, TailBoxes{}, func(s *Server, _ http.ResponseWriter, _ *http.Request, who access.Who) (any, error) {
			l := s.TailBoxes.List()
			if who.Role != "admin" || who.Token != "" {
				for i := range l {
					l[i].SignIn = ""
				}
			}
			return TailBoxes{l}, nil
		}),
		r("DELETE", "/tailscale/containers/{name}", "Forgets a container that isn't wanted as a device any more.", change, nil, TailBoxes{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			if err := s.TailBoxes.Forget(q.PathValue("name")); err != nil {
				return nil, refuse(err)
			}
			return TailBoxes{s.TailBoxes.List()}, nil
		}),
		r("PUT", "/tailscale", "Changes its settings. One's own password is needed to let people sign in over SSH, because that opens the whole server.", change, TailnetChange{}, tailnet.View{}, func(s *Server, _ http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
			var x TailnetChange
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			was := s.Tailnet.Settings()
			if via := s.viaTailnet(q); via && (!x.On || slices.Contains(x.Closed, "pages")) {
				return nil, s.byTailnet(q)
			} else if !via && x.On && x.Use != "" && x.Away {
				return nil, rest.Fail(http.StatusConflict, "refused", "with that, your own computer couldn't reach the server any more. Do this from a device that is connected by Tailscale")
			}
			if x.SSH && x.On && !(was.SSH && was.On) {
				if err := s.again(who, x.Own, q); err != nil {
					return nil, err
				}
			}
			if err := s.Tailnet.Set(x.Settings); err != nil {
				return nil, refuse(err)
			}
			return s.Tailnet.View(), nil
		}),
		act("/tailscale/sign-out", "Takes the server out of the owner's devices.", true, func(s *Server) error { return s.Tailnet.SignOut() }),
		act("/tailscale/sign-in", "Makes a page on which somebody signs in anew, such as before the present sign-in runs out.", true, func(s *Server) error { return s.Tailnet.SignInAgain() }),
		act("/tailscale/restart", "Begins Tailscale's program anew. Connections are there again after a few seconds.", false, func(s *Server) error { return s.Tailnet.Restart() }),
		act("/tailscale/forget", "Takes the server out of the owner's devices, and forgets all settings of Tailscale.", true, func(s *Server) error { return s.Tailnet.Forget() }),
		r("POST", "/tailscale/test", "Tries to reach a device, and says which way that goes. This takes up to 20 seconds.", Right{Group: "network", Change: true, Person: true}, TailnetTest{}, tailnet.Ping{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x TailnetTest
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			p, err := s.Tailnet.Test(x.IP)
			return p, refuse(err)
		}),
		r("POST", "/tailscale/lock/sign", "Signs a device that waits for it, if this server's key is trusted. One's own password is needed, because the device then reaches all others.", change, TailnetSign{}, tailnet.View{}, func(s *Server, _ http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
			var x TailnetSign
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			if err := s.again(who, x.Own, q); err != nil {
				return nil, err
			}
			if err := s.Tailnet.Sign(x.Key); err != nil {
				return nil, refuse(err)
			}
			return s.Tailnet.View(), nil
		}),
	}
}

// TailnetSign says which device is let in.
type TailnetSign struct {
	Key string `json:"key"`
	Own string `json:"own_password,omitempty"`
}

// TailnetChange is for new settings.
type TailnetChange struct {
	tailnet.Settings
	Own string `json:"own_password,omitempty"`
}

// TailBoxes are containers as devices.
type TailBoxes struct {
	Containers []tailnet.Box `json:"containers"`
}

// TailnetTest says which device is meant.
type TailnetTest struct {
	IP string `json:"ip"`
}

func tailnetFacts(v tailnet.View, add func(key string, l notify.Level, title, text, do, page string)) {
	switch {
	case !v.On:
	case v.State == "missing":
		add("tailscale:", notify.Warning, "Tailscale is switched on, but its package isn't installed", "So the server can't be reached by it", "Install it on the page Plugins", "/plugins")
	case v.Why != "":
		add("tailscale:", notify.Warning, "Tailscale doesn't work", v.Why, "", "/settings/tailscale")
	case v.State == "sign-in":
		add("tailscale:", notify.Warning, "Tailscale waits for somebody to sign in", "Until then, the server can't be reached by it", "", "/settings/tailscale")
	case !v.Until.IsZero() && time.Until(v.Until) < 14*24*time.Hour:
		add("tailscale:until", notify.Warning, "The sign-in at Tailscale runs out soon", "After that, the server can't be reached by it until somebody signs in again", "Sign in anew in the settings of Tailscale, or switch the end off for this server in your Tailscale account", "/settings/tailscale")
	}
}

func packageFacts(id, title, do, page string, v extra.View, add func(key string, l notify.Level, title, text, do, page string)) {
	if v.State == "other" || v.State == "failed" {
		add("server:"+id, notify.Warning, title+" isn't loaded", v.Why, do, page)
	} else if v.Ahead != nil && v.Ahead.State == "failed" {
		add("server:"+id+" next", notify.Warning, "The system update is ready, but "+title+" for it isn't", v.Ahead.Why, "Wait with the restart if containers need the card", page)
	} else if v.Newer != "" && !v.Auto {
		add("server:"+id+" new", notify.Note, "There is a newer version of "+title, "Version "+v.Newer, "", page)
	}
}
