package manage

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"arrayinspect/internal/access"
	"arrayinspect/internal/appstore"
	"arrayinspect/internal/docker"
	"arrayinspect/internal/notify"
	"arrayinspect/internal/plugin"
	"arrayinspect/internal/rest"
	"arrayinspect/internal/users"
)

// PluginLook asks what a plugin is and wants. One of both is given.
type PluginLook struct {
	From string `json:"from,omitempty"` // the address of its description
	Text string `json:"text,omitempty"` // or the description itself
	ID   string `json:"id,omitempty"`   // or the newer version of one that is there
	List string `json:"list,omitempty"` // or one of the lists, by its ID there
}

// PluginListed is a plugin of the lists.
type PluginListed struct {
	appstore.Listed
	Have string `json:"have,omitempty"` // the version that is installed
}

// PluginOffer is what a person has to agree to.
type PluginOffer struct {
	Plugin plugin.Installed `json:"plugin"`
	Plain  []string         `json:"plain"`
	Grave  []string         `json:"grave"`         // what could harm the server
	Was    string           `json:"was,omitempty"` // the version that is there
}

// PluginNotice is what a plugin tells the owner.
type PluginNotice struct {
	Key   string `json:"key"` // the same one isn't told twice
	Title string `json:"title"`
	Text  string `json:"text,omitempty"`
	Level string `json:"level,omitempty"` // "note", "warning" or "urgent"
}

// PluginSelf tells a plugin where it is.
type PluginSelf struct {
	ID      string `json:"id"`
	Server  string `json:"server"`
	Version string `json:"version"` // of ArkNAS
}

const pluginMark = "plugin:"

// told counts notices, so that a plugin with a mistake doesn't flood the owner.
type told struct {
	mu   sync.Mutex
	when map[string][]time.Time
}

func (t *told) may(id string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now()
	l := slices.DeleteFunc(t.when[id], func(x time.Time) bool { return now.Sub(x) > time.Hour })
	if len(l) >= 20 {
		return false
	}
	if t.when == nil {
		t.when = map[string][]time.Time{}
	}
	t.when[id] = append(l, now)
	return true
}

// ForPlugin answers the requests that come through the socket of one plugin. Whoever it is in
// the container, also root, gets only what its owner agreed to.
func (s *Server) ForPlugin(id string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		for _, h := range []string{"Authorization", "Cookie", ClientHeader, HostHeader, SafeHeader} {
			q.Header.Del(h)
		}
		if !strings.HasPrefix(q.URL.Path, rest.Base+"/") || strings.HasPrefix(q.URL.Path, rest.Base+"/auth") {
			http.NotFound(w, q)
			return
		}
		q.Header.Set(ClientHeader, "plugin "+id)
		s.handler.ServeHTTP(w, q.WithContext(context.WithValue(q.Context(), pluginKey, id)))
	})
}

// plugin is who asks, if it's one.
func (s *Server) plugin(q *http.Request) (access.Who, bool, error) {
	id, ok := q.Context().Value(pluginKey).(string)
	if !ok {
		return access.Who{}, false, nil
	}
	n, name, there := s.Plugins.Rights(id)
	if !there {
		return access.Who{}, true, rest.Fail(http.StatusUnauthorized, "sign-in", "this plugin was removed")
	}
	return access.Who{Name: "plugin " + name, Number: -1, Role: users.Admin, Token: pluginMark + id, Can: n.API}, true, nil
}

// Boxes are how plugins get their containers.
type Boxes struct{ Docker *docker.Manager }

func (b Boxes) SetPlugin(a docker.App, by string) error {
	was := ""
	if old, ok := b.Docker.App(a.Name); ok {
		was, a.CPUs, a.Order, a.Icon = a.Name, old.CPUs, old.Order, old.Icon
	}
	_, err := b.Docker.SetApp(was, a, by)
	return err
}

func (b Boxes) DropPlugin(ctx context.Context, name, by string) error {
	if _, ok := b.Docker.App(name); !ok {
		return nil
	}
	_, err := b.Docker.Do(ctx, name, "remove", by)
	return err
}

func pluginRoutes() []Route {
	r := func(method, path, about string, right Right, in, out any, do func(*Server, http.ResponseWriter, *http.Request, access.Who) (any, error)) Route {
		return Route{rest.Route{Method: method, Path: path, Says: about, In: in, Out: out}, right, do}
	}
	read, change, own := Right{Group: "system"}, Right{Group: "system", Change: true, Person: true, Admin: true}, Right{Plugin: true}
	list := func(s *Server) (any, error) { return s.Plugins.List(), nil }
	return []Route{
		r("GET", "/plugins", "The plugins, what they show on the dashboard, and whether there are newer versions.", read, nil, []plugin.Seen{}, func(s *Server, _ http.ResponseWriter, _ *http.Request, _ access.Who) (any, error) {
			return list(s)
		}),
		r("POST", "/plugins/look", "Reads a plugin's description, and says what it wants. Nothing is installed.", change, PluginLook{}, PluginOffer{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x PluginLook
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			o := PluginOffer{Plain: []string{}, Grave: []string{}}
			var err error
			switch {
			case x.ID != "":
				var ok bool
				if o.Plugin, ok = s.Plugins.Newer(x.ID); !ok {
					return nil, rest.Fail(http.StatusNotFound, "unknown", "there is no newer version")
				}
			case x.List != "":
				l, _, ok := appstore.Plugin(x.List)
				if !ok {
					return nil, rest.Fail(http.StatusNotFound, "unknown", "the lists have no plugin %s", x.List)
				}
				o.Plugin.From = "list:" + l.List + "/" + l.Plugin.ID
				o.Plugin.Manifest, err = s.Plugins.Fetch(q.Context(), o.Plugin.From)
			case x.From != "":
				o.Plugin.From = x.From
				o.Plugin.Manifest, err = s.Plugins.Fetch(q.Context(), x.From)
			default:
				o.Plugin.Manifest, err = plugin.Parse(x.Text)
			}
			if err != nil {
				return nil, refuse(err)
			}
			for _, p := range s.Plugins.List() {
				if p.Manifest.ID == o.Plugin.Manifest.ID {
					o.Was, o.Plugin.Folders, o.Plugin.Values, o.Plugin.Port = p.Manifest.Version, p.Folders, p.Values, p.Port
				}
			}
			o.Plain, o.Grave = o.Plugin.Manifest.Wants()
			return o, nil
		}),
		r("GET", "/plugins/listed", "The plugins of the lists that are on.", read, nil, []PluginListed{}, func(s *Server, _ http.ResponseWriter, _ *http.Request, _ access.Who) (any, error) {
			out := []PluginListed{}
			have := map[string]string{}
			for _, p := range s.Plugins.List() {
				have[p.From] = p.Manifest.Version
			}
			for _, l := range appstore.Plugins() {
				out = append(out, PluginListed{Listed: l, Have: have["list:"+l.List+"/"+l.Plugin.ID]})
			}
			return out, nil
		}),
		r("GET", "/plugins/listed/{id}/icon", "The picture of a plugin of the lists.", read, nil, nil, func(s *Server, w http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			return show(w, q, appstore.PluginIcon(q.PathValue("id")))
		}),
		r("PUT", "/plugins", "Installs a plugin with its folders and settings, or changes one. Sending it means agreeing to what it wants.", change, plugin.Installed{}, []plugin.Seen{}, func(s *Server, _ http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
			var x plugin.Installed
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			if err := s.Plugins.Install(x, who.Name); err != nil {
				return nil, refuse(err)
			}
			return list(s)
		}),
		r("DELETE", "/plugins/{id}", "Removes a plugin and its container. The folder with its data stays.", change, nil, []plugin.Seen{}, func(s *Server, _ http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
			if err := s.Plugins.Remove(q.Context(), q.PathValue("id"), who.Name); err != nil {
				return nil, refuse(err)
			}
			return list(s)
		}),
		r("POST", "/plugins/check", "Looks for newer versions.", change, nil, []plugin.Seen{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			s.Plugins.Check(q.Context())
			return list(s)
		}),
		r("GET", "/plugin", "For plugins only: which one asks, and where it is.", own, nil, PluginSelf{}, func(s *Server, _ http.ResponseWriter, _ *http.Request, who access.Who) (any, error) {
			return PluginSelf{strings.TrimPrefix(who.Token, pluginMark), s.Host.Name(), s.Version}, nil
		}),
		r("PUT", "/plugin/tile", "For plugins only: what is on its tile of the dashboard from now on.", own, plugin.Tile{}, nil, func(s *Server, w http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
			var x plugin.Tile
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			if err := s.Plugins.Show(strings.TrimPrefix(who.Token, pluginMark), x); err != nil {
				return nil, refuse(err)
			}
			w.WriteHeader(http.StatusNoContent)
			return nil, nil
		}),
		r("POST", "/plugin/notice", "For plugins only: tells the owner something, at most 20 times in an hour.", own, PluginNotice{}, nil, func(s *Server, w http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
			var x PluginNotice
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			id := strings.TrimPrefix(who.Token, pluginMark)
			n, name, _ := s.Plugins.Rights(id)
			if !n.Notices {
				return nil, rest.Fail(http.StatusForbidden, "forbidden", "this plugin didn't say that it wants to send notices")
			}
			levels := map[string]notify.Level{"": notify.Note, "note": notify.Note, "warning": notify.Warning, "urgent": notify.Urgent}
			l, ok := levels[x.Level]
			if x.Title == "" || x.Key == "" || len(x.Title) > 120 || len(x.Text) > 1000 || len(x.Key) > 100 || !ok {
				return nil, rest.Invalid("a notice has a key, a title of 120 letters, a text of 1000 letters, and a level")
			}
			if !s.told.may(id) {
				return nil, rest.Fail(http.StatusTooManyRequests, "refused", "a plugin can send 20 notices in an hour")
			}
			s.Notices.Once(notify.Fact{Key: "plugin " + id + " " + clean(x.Key), Level: l, Title: name + ": " + clean(x.Title), Text: strings.ToValidUTF8(x.Text, ""), Page: "/plugins"})
			w.WriteHeader(http.StatusNoContent)
			return nil, nil
		}),
	}
}
