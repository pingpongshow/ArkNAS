package manage

import (
	"cmp"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"

	"arrayinspect/internal/access"
	"arrayinspect/internal/appstore"
	"arrayinspect/internal/docker"
	"arrayinspect/internal/rest"
)

// StoreAbout is a program in the list with everything that it would get.
type StoreAbout struct {
	appstore.Ready
	Risks []string         `json:"risks"`
	Boxes []docker.LookBox `json:"containers,omitempty"` // of a group
}

func storeRoutes() []Route {
	return append(append(composeRoutes(), signRoutes(Right{Group: "docker"}, Right{Group: "docker", Change: true})...), []Route{
		{rest.Route{Method: "GET", Path: "/docker/store", Says: "Programs of the lists that are on, as ready descriptions, 48 at once. ?find= looks for words, ?kind= takes one kind, ?ids= some of them, ?good=1 those to begin with, and ?from= goes on after so many.", Out: appstore.View{}}, Right{Group: "docker"}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			x := q.URL.Query()
			w := appstore.Want{Find: x.Get("find"), Kind: x.Get("kind"), Good: x.Get("good") != ""}
			w.From, _ = strconv.Atoi(x.Get("from"))
			if x.Has("ids") {
				w.IDs = strings.Split(x.Get("ids"), ",")
			}
			v, err := appstore.List(s.around(q), w)
			if i, e := os.Stat(v.Data); e == nil && i.IsDir() {
				v.Share = true
			}
			return v, err
		}},
		{rest.Route{Method: "GET", Path: "/docker/store/{id}", Says: "One of them, made to fit this server: with a free name and free ports, and with passwords that were made up. Nothing is installed by this.", Out: appstore.Ready{}}, Right{Group: "docker", Change: true}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			r, err := appstore.Prepare(q.PathValue("id"), s.around(q))
			if err != nil {
				return nil, rest.Fail(http.StatusNotFound, "unknown", "%v", err)
			}
			return r, nil
		}},
		{rest.Route{Method: "GET", Path: "/docker/store/{id}/about", Says: "Everything about one of them, to read before it's installed.", Out: StoreAbout{}}, Right{Group: "docker"}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			r, err := appstore.Raw(q.PathValue("id"), s.around(q))
			if err != nil {
				return nil, rest.Fail(http.StatusNotFound, "unknown", "%v", err)
			}
			a := StoreAbout{Ready: *r, Risks: []string{}}
			if r.App != nil {
				a.Risks = append(a.Risks, r.App.Risks()...)
			} else if v, err := s.Docker.StackLook(q.Context(), docker.Looking{Stack: *r.Stack}, nil); err == nil {
				a.Boxes, a.Risks = v.Boxes, v.Risks
			}
			return a, nil
		}},
		{rest.Route{Method: "GET", Path: "/docker/sources", Says: "The lists of programs and plugins, and what is known about them.", Out: []appstore.SourceSeen{}}, Right{Group: "docker"}, func(s *Server, _ http.ResponseWriter, _ *http.Request, _ access.Who) (any, error) {
			return s.Sources.Sources(), nil
		}},
		{rest.Route{Method: "PUT", Path: "/docker/sources", Says: "Changes the lists. Those that are new are fetched at once. The project's own list stays, but it can be switched off.", In: []appstore.Source{}, Out: []appstore.SourceSeen{}}, Right{Group: "docker", Change: true}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var l []appstore.Source
			if err := rest.Read(q, &l); err != nil {
				return nil, err
			}
			was := s.Sources.Sources()
			if err := s.Sources.Set(l); err != nil {
				return nil, rest.Invalid("%v", err)
			}
			for _, x := range s.Sources.Sources() {
				if !x.Off && !x.Here && !slices.ContainsFunc(was, func(o appstore.SourceSeen) bool { return o.ID == x.ID && o.Here }) {
					s.Sources.Refresh(q.Context(), x.ID)
				}
			}
			return s.Sources.Sources(), nil
		}},
		{rest.Route{Method: "POST", Path: "/docker/sources/refresh", Says: "Asks all lists that are on for newer versions now. Otherwise that happens once a day.", Out: []appstore.SourceSeen{}}, Right{Group: "docker", Change: true}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			s.Sources.Refresh(q.Context(), "")
			return s.Sources.Sources(), nil
		}},
		{rest.Route{Method: "POST", Path: "/docker/sources/{id}/file", Says: "Puts a .tar.gz file in place of what a list has, for a server without the internet. The request is the file itself.", Out: []appstore.SourceSeen{}}, Right{Group: "docker", Change: true}, func(s *Server, w http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			if err := s.Sources.Upload(q.PathValue("id"), http.MaxBytesReader(w, q.Body, appstore.SourceSize+1)); err != nil {
				return nil, rest.Invalid("%v", err)
			}
			return s.Sources.Sources(), nil
		}},
	}...)
}

// around finds out which names and ports are free.
func (s *Server) around(q *http.Request) appstore.Around {
	a := appstore.Around{Zone: "Etc/UTC", Ports: listening("/proc/net"), Names: s.Docker.Names(), Data: s.Docker.Settings().Data, Cards: docker.Cards()}
	if n, ok := s.Docker.HomeNet(); ok {
		a.Home, a.HomeSubnet, a.HomeAddress, a.HomeReach = n.Name, n.Subnet, s.Docker.FreeAddress(n), s.Docker.Settings().Reach
	}
	// The server's own name service isn't at the address where a container with one is put.
	delete(a.Ports, "tcp 53")
	delete(a.Ports, "udp 53")
	if s.Names != nil {
		for _, x := range s.Names.Host.Addresses() {
			if x.Is4() {
				a.Host = x.String()
				break
			}
		}
	}
	if x, err := s.Book.Load(); err == nil {
		a.Zone = cmp.Or(x.Zone, a.Zone)
		a.Ports["tcp "+strconv.Itoa(x.HTTPS)], a.Ports["tcp "+strconv.Itoa(x.HTTP)] = true, true
	}
	for p := range taken {
		a.Ports["tcp "+strconv.Itoa(p)], a.Ports["udp "+strconv.Itoa(p)] = true, true
	}
	a.By = s.taken(q.Context())
	for k := range a.By {
		a.Ports[k] = true
	}
	// Those of containers that are stopped now count too.
	if v, err := s.Docker.Look(q.Context(), ""); err == nil {
		for _, x := range v.Apps {
			a.Names, a.Images = append(a.Names, x.Name), append(a.Images, x.Image)
			for _, p := range x.Ports {
				a.Ports[p.Protocol+" "+strconv.Itoa(p.Outside)] = true
			}
		}
		for _, x := range v.Stacks {
			a.Names = append(a.Names, x.Name)
		}
	}
	return a
}

// listening are the ports at which a program waits now, as the kernel lists them.
func listening(dir string) map[string]bool {
	out := map[string]bool{}
	for _, f := range []string{"tcp", "tcp6", "udp", "udp6"} {
		b, _ := os.ReadFile(dir + "/" + f)
		for l := range strings.Lines(string(b)) {
			w := strings.Fields(l)
			if len(w) < 4 || f[0] == 't' && w[3] != "0A" || f[0] == 'u' && w[3] != "07" {
				continue
			}
			i := strings.LastIndexByte(w[1], ':')
			if p, err := strconv.ParseUint(w[1][i+1:], 16, 16); err == nil {
				out[f[:3]+" "+strconv.Itoa(int(p))] = true
			}
		}
	}
	return out
}
