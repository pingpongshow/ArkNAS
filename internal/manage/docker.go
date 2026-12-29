package manage

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"arrayinspect/internal/access"
	"arrayinspect/internal/appstore"
	"arrayinspect/internal/backup"
	"arrayinspect/internal/docker"
	"arrayinspect/internal/rest"
	"arrayinspect/internal/task"
)

// AppSeen is everything about one container, to change it.
type AppSeen struct {
	App   docker.App `json:"app"`
	Risks []string   `json:"risks"` // what it could do to the server
	Notes []string   `json:"notes"` // of a template that was translated
}

// AppSet is a new or changed description.
type AppSet struct {
	App docker.App `json:"app"`
	Was string     `json:"was,omitempty"` // its name until now, if it exists already
	// Like is another one that it's a copy of. Secret values that are still hidden come from it.
	Like string `json:"like,omitempty"`
}

// Template is a description of a container, our own or one for Unraid. Its field is called xml
// for the sake of programs that use it already.
type Template struct {
	XML string `json:"xml,omitempty"`
	// Address is where the template is on the internet, if it isn't given itself.
	Address string `json:"address,omitempty"`
}

// Arranged is when a container starts by itself.
type Arranged struct {
	Start bool `json:"start"`
	Order int  `json:"order"`
	Wait  int  `json:"wait_seconds"`
}

// Bundle is a group of containers that are shown together.
type Bundle struct {
	Was  string   `json:"was,omitempty"` // its name until now, if it exists already
	Name string   `json:"name"`
	Apps []string `json:"apps"` // without any, the group is gone
}

// Accepted is a request that was carried out, or that has become a task.
type Accepted struct {
	Task *task.Task `json:"task,omitempty"` // what is still being done
}

// ImageSeen is an image on the server.
type ImageSeen struct {
	ID    string    `json:"id"`
	Names []string  `json:"names"`
	Bytes int64     `json:"bytes"`
	Made  time.Time `json:"made"`
	Used  []string  `json:"used"`            // by these containers
	Base  []string  `json:"base,omitempty"`  // images that containers use and that are made from this one, so it can't go
	Loose bool      `json:"loose,omitempty"` // it has no name of its own, so it goes by itself when nobody uses it
	Here  bool      `json:"here,omitempty"`  // made on this server, so it can't be loaded again
}

// Letgo asks to end everything that uses some folders, until Back is asked for.
type Letgo struct {
	Folders []string `json:"folders"`
}

type Held struct {
	ID string `json:"id"`
}

func dockerRoutes() []Route {
	r := func(method, path, about string, right Right, in, out any, do func(*Server, http.ResponseWriter, *http.Request, access.Who) (any, error)) Route {
		return Route{rest.Route{Method: method, Path: path, Says: about, In: in, Out: out}, right, do}
	}
	read, change := Right{Group: "docker"}, Right{Group: "docker", Change: true}
	return []Route{
		r("GET", "/docker", "All containers and Compose groups, and whether Docker runs.", read, nil, docker.View{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			return s.Docker.Look(q.Context(), s.reached(q))
		}),
		r("POST", "/docker/begin", "Starts Docker itself, if it waits because the server was started in safe mode.", change, nil, docker.View{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			s.Docker.Begin()
			return s.Docker.Look(q.Context(), s.reached(q))
		}),
		r("GET", "/docker/settings", "Docker's settings and networks.", read, nil, docker.Daemon{}, func(s *Server, _ http.ResponseWriter, _ *http.Request, _ access.Who) (any, error) {
			return s.Docker.Settings(), nil
		}),
		r("PUT", "/docker/settings", "Changes them. What isn't given stays as it was. If Docker moves to another pool, its containers are made there anew. Their folders stay where they are.", change, docker.Daemon{}, docker.Daemon{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			x := s.Docker.Settings()
			was := x
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			if x.Enabled && !was.Enabled {
				if err := s.tried(); err != nil {
					return nil, err
				}
			}
			if x.Copy = was.Copy; x.Copy != "" && x.Pool != was.Pool {
				return nil, rest.Fail(http.StatusConflict, "refused", "Docker stays on the pool %s during the trial", was.Pool)
			}
			if err := s.Docker.SetSettings(x); err != nil {
				return nil, refuse(err)
			}
			return s.Docker.Settings(), nil
		}),
		r("GET", "/docker/apps/{name}", "One container's description. Secret values are hidden.", read, nil, AppSeen{}, func(s *Server, _ http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
			a, ok := s.Docker.App(q.PathValue("name"))
			if !ok {
				return nil, rest.Fail(http.StatusNotFound, "unknown", "there is no app %s", q.PathValue("name"))
			}
			risks := append([]string{}, a.Risks()...)
			if !who.May("docker", true) { // passwords are often in these too
				for _, s := range []*string{&a.Options, &a.Command} {
					if *s != "" {
						*s = docker.Hidden
					}
				}
			}
			return AppSeen{a, risks, []string{}}, nil
		}),
		r("PUT", "/docker/apps", "Makes a container from its description, or changes one. The old one is only removed when the new one runs.", change, AppSet{}, Accepted{}, func(s *Server, _ http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
			var x AppSet
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			if x.Was == "" && x.Like != "" {
				if err := s.Docker.Take(&x.App, x.Like); err != nil {
					return nil, refuse(err)
				}
			}
			// Docker would make it and then fail to start it.
			if !s.Docker.Own(x.App) {
				if err := refuseClashes(clashes(x.App, s.taken(q.Context(), x.App.Name, x.Was))); err != nil {
					return nil, err
				}
			}
			if err := s.Docker.CheckAddress(q.Context(), x.App, x.Was); err != nil {
				return nil, rest.Fail(http.StatusConflict, "taken", "%v", err)
			}
			if x.App.From != "" { // hashes of its passwords, as they are now
				var was *docker.App
				if a, ok := s.Docker.Unhidden(x.Was); ok {
					was = &a
				}
				if err := appstore.HashApp(&x.App, was); err != nil {
					return nil, refuse(err)
				}
			}
			_, had := s.Docker.App(x.App.Name)
			fresh := x.Was == "" && !had
			if fresh && x.App.From != "" {
				if err := appstore.Lay(x.App.From, x.App.Name, s.around(q), appstore.Values(x.App)); err != nil {
					return nil, refuse(fmt.Errorf("its own files: %w", err))
				}
			}
			t, err := s.Docker.SetApp(x.Was, x.App, who.Name)
			if err == nil {
				err = s.setup(q, x.App.Name, false, x.App.From, who.Name, fresh)
			}
			return accept(t, err)
		}),
		r("POST", "/docker/risks", "Says what a container with this description could do to the server, or what is wrong with it.", change, docker.App{}, AppSeen{}, func(_ *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			a := docker.New("")
			if err := rest.Read(q, &a); err != nil {
				return nil, err
			}
			if err := a.Valid(); err != nil {
				return nil, refuse(err)
			}
			return AppSeen{a, append([]string{}, a.Risks()...), []string{}}, nil
		}),
		r("POST", "/docker/template", "Reads a container's template, our own or one for Unraid. Nothing is made yet.", change, Template{}, AppSeen{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x Template
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			if x.XML == "" && x.Address != "" {
				var err error
				if x.XML, _, err = s.fetch(q.Context(), x.Address); err != nil {
					return nil, err
				}
			}
			a, notes, err := docker.FromTemplate([]byte(x.XML))
			if err != nil {
				return nil, refuse(err)
			}
			return AppSeen{a, append([]string{}, a.Risks()...), append([]string{}, notes...)}, nil
		}),
		r("PUT", "/docker/apps/{name}/start", "Says whether a container starts with the server, and in which order.", change, Arranged{}, Accepted{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x Arranged
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			return accept(task.Task{}, s.Docker.Arrange(q.PathValue("name"), x.Start, x.Order, x.Wait))
		}),
		r("PUT", "/docker/bundle", "Puts containers into a group, so that they are shown together. The containers themselves stay as they are.", change, Bundle{}, Accepted{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x Bundle
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			return accept(task.Task{}, s.Docker.Bundle(x.Was, x.Name, x.Apps))
		}),
		r("POST", "/docker/apps/{name}/{do}", "Starts, stops, restarts, pauses, resumes or updates a container: start, stop, restart, pause, resume or update.", change, nil, Accepted{}, func(s *Server, _ http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
			do := q.PathValue("do")
			if strings.HasPrefix(do, "remove") {
				return nil, rest.Invalid("use DELETE for this")
			}
			return accept(s.Docker.Do(context.WithoutCancel(q.Context()), q.PathValue("name"), do, who.Name))
		}),
		r("DELETE", "/docker/apps/{name}", "Removes a container and its description. Its folders on the server stay. With ?image=1, its image goes too if nothing else uses it.", change, nil, Accepted{}, func(s *Server, _ http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
			return accept(s.Docker.Do(context.WithoutCancel(q.Context()), q.PathValue("name"), removal(q), who.Name))
		}),
		r("GET", "/docker/apps/{name}/setup", "The setup steps of a program from a list and how they went, what is done in its console afterwards, and the values that the person needs. ?stack=1 for a group.", read, nil, SetupSeen{}, func(s *Server, _ http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
			return s.setupSeenOf(q.PathValue("name"), q.URL.Query().Get("stack") == "1", who.May("docker", true))
		}),
		r("GET", "/docker/apps/{name}/log", "What a container has written. With ?follow=1 it goes on. ?lines= says how much of the past. With ?marks=1, a line that went to stderr begins with the byte 0x1e.", read, nil, nil, (*Server).boxLog),
		r("GET", "/docker/apps/{name}/use", "How much of the processor and memory it uses now. This takes about a second.", read, nil, docker.Load{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			x, err := s.Docker.Engine.Use(q.Context(), q.PathValue("name"))
			return x, refuse(err)
		}),
		r("GET", "/docker/use", "The same of all containers that run.", read, nil, map[string]docker.Load{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			x, err := s.Docker.Loads(q.Context())
			return x, refuse(err)
		}),
		r("POST", "/docker/updates", "Asks where the images come from whether there are newer ones. They aren't loaded.", change, nil, Accepted{}, func(s *Server, _ http.ResponseWriter, _ *http.Request, who access.Who) (any, error) {
			return accept(s.Tasks.Add("docker check", "updates", who.Name, nil))
		}),
		r("GET", "/docker/stacks/{name}", "A Compose group with its files.", change, nil, docker.Stack{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			x, ok := s.Docker.Stack(q.PathValue("name"))
			if !ok {
				return nil, rest.Fail(http.StatusNotFound, "unknown", "there is no group %s", q.PathValue("name"))
			}
			return x, nil
		}),
		r("PUT", "/docker/stacks/{name}", "Makes a group of containers from a Compose file, or changes one.", change, docker.Stack{}, Accepted{}, func(s *Server, _ http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
			var x docker.Stack
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			x.Name = q.PathValue("name")
			if v, err := s.Docker.StackLook(q.Context(), docker.Looking{Stack: x}, s.taken(q.Context(), s.boxesOf(q.Context(), x.Name)...)); err == nil {
				var l []clash
				for _, b := range v.Boxes {
					for _, p := range b.Ports {
						if p.By != "" {
							l = append(l, p)
						}
					}
				}
				if err := refuseClashes(l); err != nil {
					return nil, err
				}
			}
			if x.From != "" {
				var err error
				if x.Env, err = appstore.HashEnv(x.Env); err != nil {
					return nil, refuse(err)
				}
			}
			_, had := s.Docker.Stack(x.Name)
			if !had && x.From != "" {
				if err := appstore.Lay(x.From, x.Name, s.around(q), appstore.EnvValues(x.Env)); err != nil {
					return nil, refuse(fmt.Errorf("its own files: %w", err))
				}
			}
			t, err := s.Docker.SetStack(context.WithoutCancel(q.Context()), x, who.Name)
			if err == nil {
				err = s.setup(q, x.Name, true, x.From, who.Name, !had)
			}
			return accept(t, err)
		}),
		r("POST", "/docker/stacks/{name}/risks", "Says what the containers of such a group could do to the server, or what is wrong with its file. Nothing is saved.", change, docker.Stack{}, docker.Stack{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x docker.Stack
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			x.Name = q.PathValue("name")
			l, err := s.Docker.StackRisks(q.Context(), x)
			x.Risks = append([]string{}, l...)
			return x, refuse(err)
		}),
		r("POST", "/docker/stacks/{name}/{do}", "Starts, stops, restarts or updates a group, or makes its programs from their Dockerfiles again: start, stop, restart, update or build.", change, nil, Accepted{}, func(s *Server, _ http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
			if strings.HasPrefix(q.PathValue("do"), "remove") {
				return nil, rest.Invalid("use DELETE for this")
			}
			return accept(s.Docker.DoStack(q.PathValue("name"), q.PathValue("do"), who.Name))
		}),
		r("DELETE", "/docker/stacks/{name}", "Removes a group with its containers. Folders on the server and Docker's own volumes stay. With ?image=1, the images that only it used go too.", change, nil, Accepted{}, func(s *Server, _ http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
			return accept(s.Docker.DoStack(q.PathValue("name"), removal(q), who.Name))
		}),
		r("GET", "/docker/images", "The images on the server, and who uses them.", read, nil, []ImageSeen{}, (*Server).imagesSeen),
		r("DELETE", "/docker/images/{id}", "Removes an image that nobody uses. With \"unused\", all of those.", change, nil, []ImageSeen{}, (*Server).dropImages),
		r("GET", "/tasks", "What takes a while, and what has ended recently.", read, nil, []task.Task{}, func(s *Server, _ http.ResponseWriter, _ *http.Request, _ access.Who) (any, error) {
			return s.Tasks.List(), nil
		}),
		r("GET", "/tasks/{id}", "One of these.", read, nil, task.Task{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			t, ok := s.Tasks.Get(q.PathValue("id"))
			if !ok {
				return nil, rest.Fail(http.StatusNotFound, "unknown", "there is no such task")
			}
			return t, nil
		}),
		r("DELETE", "/tasks/{id}", "Cancels one.", change, nil, []task.Task{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			if err := s.Tasks.Cancel(q.PathValue("id")); err != nil {
				return nil, refuse(err)
			}
			return s.Tasks.List(), nil
		}),
	}
}

// refuse is for what can't be done as asked.
func refuse(err error) error {
	var p rest.Failure
	if err == nil || errors.As(err, &p) {
		return err
	}
	if errors.Is(err, backup.ErrCopyLocked) {
		return rest.Fail(http.StatusConflict, "copy-locked", "%v", err) // the page asks for the key
	}
	return rest.Fail(http.StatusConflict, "refused", "%v", err)
}

func accept(t task.Task, err error) (any, error) {
	if err != nil {
		return nil, refuse(err)
	}
	if t.ID == "" {
		return Accepted{}, nil
	}
	t.Args = nil
	return Accepted{&t}, nil
}

func (s *Server) boxLog(w http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
	n, err := strconv.Atoi(q.URL.Query().Get("lines"))
	if err != nil || n < 0 || n > 100000 {
		n = 500
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	logs := s.Docker.Engine.Logs
	if q.URL.Query().Get("marks") != "" {
		logs = s.Docker.Engine.LogsMarked
	}
	if err := logs(q.Context(), q.PathValue("name"), n, q.URL.Query().Get("follow") != "", flushing{w}); err != nil {
		w.Header().Del("Content-Type")
		return nil, refuse(err)
	}
	return nil, nil
}

// flushing sends each line at once.
type flushing struct{ http.ResponseWriter }

func (f flushing) Write(b []byte) (int, error) {
	n, err := f.ResponseWriter.Write(b)
	http.NewResponseController(f.ResponseWriter).Flush()
	return n, err
}

// pictures are the kinds of icons that are shown. Others could have programs in them.

// outside asks other servers, but never one in the home network or this one: the address comes
// from whoever wrote the template.
// With a proxy, that one looks for them.
func (s *Server) outside() *http.Client {
	d := &net.Dialer{Timeout: 10 * time.Second, Control: onlyOutside}
	return &http.Client{Transport: &http.Transport{DisableKeepAlives: true, Proxy: s.Outgoing.Proxy, DialContext: func(ctx context.Context, how, at string) (net.Conn, error) {
		if s.Outgoing.At(at) {
			return (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, how, at)
		}
		return d.DialContext(ctx, how, at)
	}}}
}

func onlyOutside(_, at string, _ syscall.RawConn) error {
	a, err := netip.ParseAddrPort(at)
	if ip := a.Addr().Unmap(); err != nil || !ip.IsGlobalUnicast() || ip.IsPrivate() || shared.Contains(ip) {
		return errHome
	}
	return nil
}

var errHome = errors.New("only addresses on the internet are asked")

// pictureClient is outside, but it may also ask this server itself on the ports of the
// container whose picture it is: many programs have their own picture there.
func (s *Server) pictureClient(ports []int) *http.Client {
	ok := func(at string) error { return ownPort(at, ownAddress, ports) }
	d := &net.Dialer{Timeout: 10 * time.Second, Control: func(_, at string, _ syscall.RawConn) error { return ok(at) }}
	return &http.Client{Transport: &http.Transport{DisableKeepAlives: true, Proxy: func(q *http.Request) (*url.URL, error) {
		if h := q.URL.Hostname(); h == "localhost" || ownHost(h) {
			return nil, nil // a proxy can't reach it
		}
		return s.Outgoing.Proxy(q)
	}, DialContext: func(ctx context.Context, how, at string) (net.Conn, error) {
		if s.Outgoing.At(at) {
			return (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, how, at)
		}
		return d.DialContext(ctx, how, at)
	}}}
}

// ownPort allows an address on the internet, or one of this server's own on one of ports.
func ownPort(at string, own func(netip.Addr) bool, ports []int) error {
	if onlyOutside("", at, nil) == nil {
		return nil
	}
	a, err := netip.ParseAddrPort(at)
	if err == nil && own(a.Addr().Unmap()) && slices.Contains(ports, int(a.Port())) {
		return nil
	}
	return errHome
}

func ownHost(h string) bool {
	a, err := netip.ParseAddr(h)
	return err == nil && ownAddress(a.Unmap())
}

// ownAddress says whether an address is this server's.
func ownAddress(a netip.Addr) bool {
	if a.IsLoopback() {
		return true
	}
	l, _ := net.InterfaceAddrs()
	for _, x := range l {
		if p, err := netip.ParsePrefix(x.String()); err == nil && p.Addr().Unmap() == a {
			return true
		}
	}
	return false
}

var shared = netip.MustParsePrefix("100.64.0.0/10") // also home networks, such as those of VPNs

// removal is what to do with a container or group that has to go.
func removal(q *http.Request) string {
	if q.URL.Query().Get("image") == "1" {
		return docker.RemoveAll
	}
	return "remove"
}

func (s *Server) imagesSeen(_ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
	is, err := s.Docker.Engine.Images(q.Context())
	if err != nil {
		return nil, refuse(err)
	}
	bs, err := s.Docker.Engine.Boxes(q.Context())
	if err != nil {
		return nil, refuse(err)
	}
	out := []ImageSeen{}
	for _, i := range is {
		x := ImageSeen{ID: i.ID, Names: append([]string{}, i.RepoTags...), Bytes: i.Size, Made: time.Unix(i.Created, 0), Used: []string{}, Loose: i.Loose(), Here: len(i.RepoDigests) == 0}
		if len(x.Names) == 0 {
			for _, d := range i.RepoDigests {
				n, _, _ := strings.Cut(d, "@")
				x.Names = append(x.Names, n)
			}
		}
		for _, b := range bs {
			if b.ImageID == i.ID {
				x.Used = append(x.Used, b.Name())
			}
		}
		out = append(out, x)
	}
	above, err := s.Docker.Engine.Above(q.Context(), is)
	if err != nil {
		return nil, refuse(err)
	}
	by := map[string]ImageSeen{}
	for _, x := range out {
		by[x.ID] = x
	}
	for n := range out {
		for _, id := range above[out[n].ID] {
			if x := by[id]; len(x.Used) > 0 {
				out[n].Base = append(out[n].Base, x.name())
			}
		}
		slices.Sort(out[n].Base)
	}
	// An image comes before the ones that it's made from, which are never larger.
	slices.SortStableFunc(out, func(a, b ImageSeen) int {
		return cmp.Or(cmp.Compare(b.Bytes, a.Bytes), cmp.Compare(len(above[a.ID]), len(above[b.ID])))
	})
	return out, nil
}

// name is what to call it, also if it has none.
func (x ImageSeen) name() string {
	if len(x.Names) > 0 {
		return x.Names[0]
	}
	id := strings.TrimPrefix(x.ID, "sha256:")
	return id[:min(12, len(id))]
}

func (s *Server) dropImages(w http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
	x, err := s.imagesSeen(w, q, who)
	if err != nil {
		return nil, err
	}
	id, found := q.PathValue("id"), false
	var bad []error
	for _, i := range x.([]ImageSeen) {
		if i.ID != id && !(id == "unused" && len(i.Used) == 0 && len(i.Base) == 0) {
			continue
		}
		found = true
		if len(i.Used) > 0 {
			return nil, refuse(errors.New("the image is used by " + strings.Join(i.Used, ", ")))
		}
		if len(i.Base) > 0 {
			return nil, refuse(errors.New("the image is needed, because others are made from it: " + strings.Join(i.Base, ", ")))
		}
		if len(i.Names) < 2 {
			bad = append(bad, s.Docker.Engine.DropImage(q.Context(), i.ID))
			continue
		}
		for _, n := range i.Names {
			bad = append(bad, s.Docker.Engine.DropImage(q.Context(), n))
		}
	}
	if !found && id != "unused" {
		return nil, rest.Fail(http.StatusNotFound, "unknown", "there is no such image")
	}
	s.Docker.Changed()
	if err := errors.Join(bad...); err != nil {
		return nil, refuse(err)
	}
	return s.imagesSeen(w, q, who)
}

// letgo is only for the storage service, before it unmounts something.
func (s *Server) letgo(w http.ResponseWriter, q *http.Request) {
	if uid, ok := q.Context().Value(peerKey).(int); !ok || uid != 0 || q.Header.Get(ClientHeader) != "" {
		http.NotFound(w, q)
		return
	}
	if q.Method == "DELETE" {
		s.setting.Lock()
		done := s.held[q.PathValue("id")]
		delete(s.held, q.PathValue("id"))
		s.setting.Unlock()
		if done != nil {
			done()
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	var x Letgo
	if err := rest.Read(q, &x); err != nil {
		rest.Refuse(w, err)
		return
	}
	s.leaveOld()
	// A drive beside the array and the pools is closed after each backup, for example. Scripts and
	// folders in pools have nothing to do with that. If a script uses it, it stays open.
	aside := backup.Aside(x.Folders)
	var both sync.WaitGroup
	var boxes, machines, scripts, work, copies, sets, backups func()
	var bad [7]error
	both.Add(7)
	go func() {
		defer both.Done()
		if s.ZFS != nil && !aside {
			sets, bad[5] = s.ZFS.Leave()
		}
	}()
	go func() {
		defer both.Done()
		// The backup may be waiting for the one of containers, so it goes first.
		if s.Backups != nil {
			backups, bad[6] = s.Backups.Leave(x.Folders)
		}
	}()
	go func() {
		defer both.Done()
		if !aside || s.Saves.In(x.Folders) {
			copies, bad[4] = s.Saves.Leave()
		}
	}()
	go func() { defer both.Done(); work, bad[3] = s.Files.Leave(x.Folders) }()
	go func() {
		defer both.Done()
		if !aside {
			scripts, bad[2] = s.Scripts.Leave()
		}
	}()
	go func() {
		defer both.Done()
		boxes, bad[0] = s.Docker.Leave(context.WithoutCancel(q.Context()), x.Folders)
	}()
	go func() { defer both.Done(); machines, bad[1] = s.VMs.Leave(x.Folders) }()
	both.Wait()
	done := func() {
		for _, d := range []func(){boxes, machines, scripts, work, copies, sets, backups} {
			if d != nil {
				d()
			}
		}
	}
	if err := errors.Join(bad[:]...); err != nil {
		done()
		rest.Refuse(w, refuse(err))
		return
	}
	s.setting.Lock()
	defer s.setting.Unlock()
	if s.held == nil {
		s.held = map[string]func(){}
	}
	s.holds++
	id := strconv.Itoa(s.holds)
	s.held[id] = done
	rest.Send(w, http.StatusOK, Held{id})
}
