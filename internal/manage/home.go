package manage

import (
	"cmp"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"arrayinspect/internal/access"
	"arrayinspect/internal/home"
	"arrayinspect/internal/rest"
	"arrayinspect/internal/theme"
)

// HomeSeen is the home page as the administrator sees it.
type HomeSeen struct {
	home.View
	Settings home.Settings `json:"settings"`
	Why      string        `json:"why,omitempty"` // it doesn't answer
}

// reached is the name by which a browser reaches the server, without the port.
func (s *Server) reached(q *http.Request) string {
	h := q.Header.Get(HostHeader)
	if strings.HasPrefix(h, "[") {
		h, _, _ = strings.Cut(h, "]")
		return h + "]"
	}
	h, _, _ = strings.Cut(h, ":")
	return cmp.Or(h, s.Host.Name())
}

func (s *Server) home(q *http.Request, all bool) (home.View, error) {
	x := s.Home.Settings()
	v := home.View{Title: x.Title, Apps: []home.Shown{}}
	if x.Look.On {
		v.Look = &x.Look
	} else if x.ThemeOf != "" {
		v.Theme = followed(s.Themes.Of(x.ThemeOf))
	}
	v.Picture = s.backdrop().stamp()
	if v.Title == "" {
		v.Title = s.Host.Name()
	}
	d, err := s.Docker.Look(q.Context(), s.reached(q))
	if err != nil {
		return v, err
	}
	v.Apps = x.List(d.Apps, s.reached(q), all)
	return v, nil
}

// followed is what others need of somebody's theme to see the same colours, and nothing else.
func followed(c theme.Choice) *theme.Choice {
	x := theme.Choice{Mode: c.Mode, Light: c.Light, Dark: c.Dark, Own: []theme.Theme{}, Holidays: c.Holidays}
	for _, t := range c.Own {
		if t.Name == c.Light || t.Name == c.Dark {
			x.Own = append(x.Own, t)
		}
	}
	return &x
}

// visitor checks who may see the page that isn't the administrator's.
func (s *Server) visitor(q *http.Request) error {
	x := s.Home.Settings()
	if !x.On {
		return rest.Fail(http.StatusNotFound, "unknown", "there is no home page")
	}
	if x.SignIn {
		_, err := s.who(q)
		return err
	}
	return nil
}

// onHome reports whether somebody may see one container on the page.
func (s *Server) onHome(q *http.Request, name string) bool {
	who, err := s.who(q)
	if err == nil && who.Role == "admin" {
		return true
	}
	if s.visitor(q) != nil {
		return false
	}
	v, err := s.home(q, false)
	return err == nil && slices.ContainsFunc(v.Apps, func(a home.Shown) bool { return a.Name == name })
}

func homeRoutes() []Route {
	r := func(method, path, says string, right Right, in, out any, do func(*Server, http.ResponseWriter, *http.Request, access.Who) (any, error)) Route {
		return Route{rest.Route{Method: method, Path: path, Says: says, In: in, Out: out}, right, do}
	}
	boss := Right{Group: "settings", Change: true, Admin: true}
	seen := func(s *Server, q *http.Request) (any, error) {
		v, err := s.home(q, true)
		x := HomeSeen{View: v, Settings: s.Home.Settings()}
		if x.Settings.On && err == nil {
			c, e := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(x.Settings.Port)), time.Second)
			if e != nil {
				x.Why = "it isn't open yet. If that lasts, another program uses its port"
			} else {
				c.Close()
			}
		}
		return x, err
	}
	return []Route{
		// Whoever is at home may see it, so this says nothing but names and addresses of pages.
		r("GET", "/home", "The home page: containers that run and have a page. If it's only for people with an account, they have to be signed in.", Open, nil, home.View{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			if err := s.visitor(q); err != nil {
				return nil, err
			}
			return s.home(q, false)
		}),
		r("GET", "/home/icon/{name}", "The picture of a container on it.", Open, nil, nil, (*Server).icon),
		r("GET", "/home/background", "The picture behind it, for whoever may see the page.", Open, nil, nil, func(s *Server, w http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			if who, err := s.who(q); err != nil || who.Role != "admin" {
				if err := s.visitor(q); err != nil {
					return nil, err
				}
			}
			b, _ := os.ReadFile(string(s.backdrop()))
			return show(w, q, b)
		}),
		r("PUT", "/home/background", "Puts a picture behind the home page. The request is the file itself: PNG, JPEG or GIF, up to 12 MB. A smaller copy is kept.", boss, nil, HomeSeen{}, func(s *Server, w http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			b, err := io.ReadAll(http.MaxBytesReader(w, q.Body, backFile))
			if err != nil {
				return nil, rest.Invalid("this picture is too large. It can have up to 12 MB")
			}
			if b, err = backed(b); err != nil {
				return nil, err
			}
			if err := s.backdrop().set(b, s.Persist); err != nil {
				return nil, refuse(err)
			}
			return seen(s, q)
		}),
		r("DELETE", "/home/background", "Removes that picture.", boss, nil, HomeSeen{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			if err := s.backdrop().set(nil, s.Persist); err != nil {
				return nil, refuse(err)
			}
			return seen(s, q)
		}),
		r("GET", "/home/all", "All containers that run, also hidden ones and those without a page, with the settings.", boss, nil, HomeSeen{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			return seen(s, q)
		}),
		r("PUT", "/home/settings", "Changes the home page, and what is on it.", boss, home.Settings{}, HomeSeen{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x home.Settings // all of them, because those that are off are left out
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			own, _ := s.Book.Load()
			if old := s.Home.Settings(); x.On && x.Port != old.Port {
				if c, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(x.Port)), time.Second); err == nil {
					c.Close()
					return nil, refuse(fmt.Errorf("another program uses the port %d", x.Port))
				}
			}
			if err := s.Home.Set(x, own.HTTPS, own.HTTP); err != nil {
				return nil, refuse(err)
			}
			return seen(s, q)
		}),
	}
}
