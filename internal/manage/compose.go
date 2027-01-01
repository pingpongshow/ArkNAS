package manage

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"arrayinspect/internal/access"
	"arrayinspect/internal/appstore"
	"arrayinspect/internal/docker"
	"arrayinspect/internal/rest"
	"arrayinspect/internal/task"
)

// DockerAbout is what the page of Docker's settings has at its top.
type DockerAbout struct {
	Version string `json:"version"` // empty while it doesn't run
	Data    bool   `json:"data"`    // the place for the programs' own files is there
}

// LookFor is an image that is looked up.
type LookFor struct {
	Image string `json:"image"`
	Name  string `json:"name,omitempty"` // of the container, for its folders
}

// RunLine is one with "docker run".
type RunLine struct {
	Line string `json:"line"`
}

// Shown is a container in the words of others.
type Shown struct {
	Line     string `json:"line"`
	File     string `json:"file"`
	Template string `json:"template"` // our own
}

// Address is of a file on the internet.
type Address struct {
	Address string `json:"address"`
}

// PortUse is a port of the server, and who has it.
type PortUse struct {
	Port     int    `json:"port"`
	Protocol string `json:"protocol"`
	By       string `json:"by"` // a container's name, or words for something else
	App      bool   `json:"app"`
}

// Wrong is a program that its owner should look at.
type Wrong struct {
	Name    string   `json:"name"`
	Stack   bool     `json:"stack"`
	Kind    string   `json:"kind"` // "fault", "ended", "update" or "recipe"
	Text    string   `json:"text,omitempty"`
	Differs []string `json:"differs,omitempty"`
	Instead string   `json:"instead,omitempty"` // another program in the list
}

// Merged is what a program would be with the list's present description.
type Merged struct {
	App     *docker.App   `json:"app,omitempty"` // one of both
	Stack   *docker.Stack `json:"stack,omitempty"`
	Differs []string      `json:"differs"`
}

// Which is a container, or a group with a Compose file.
type Which struct {
	Name  string `json:"name"`
	Stack bool   `json:"stack"`
}

func composeRoutes() []Route {
	read, change := Right{Group: "docker"}, Right{Group: "docker", Change: true}
	r := func(method, path, says string, right Right, in, out any, do func(*Server, http.ResponseWriter, *http.Request, access.Who) (any, error)) Route {
		return Route{rest.Route{Method: method, Path: path, Says: says, In: in, Out: out}, right, do}
	}
	return []Route{
		r("GET", "/docker/about", "Docker's version, and whether the place for the programs' own files is there.", read, nil, DockerAbout{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var a DockerAbout
			a.Version, _ = s.Docker.Engine.Release(q.Context())
			i, err := os.Stat(s.Docker.Settings().Data)
			a.Data = err == nil && i.IsDir()
			return a, nil
		}),
		r("GET", "/docker/space", "How much space images, containers, Docker's own places and its store for making images use, as Docker added it up last; it's added up again in the background after 2 minutes, and busy says so. With ?fresh=1 it waits for Docker, which can take minutes.", read, nil, docker.Space{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			x, err := s.Docker.Space(q.Context(), q.URL.Query().Get("fresh") == "1")
			return x, refuse(err)
		}),
		r("DELETE", "/docker/builds", "Empties Docker's store for making images. Only the next time takes longer.", change, nil, docker.Space{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			if err := s.Docker.DropBuilds(q.Context()); err != nil {
				return nil, refuse(err)
			}
			x, err := s.Docker.Space(q.Context(), true)
			return x, refuse(err)
		}),
		r("GET", "/docker/volumes", "The places that Docker itself keeps for containers.", read, nil, []docker.VolumeSeen{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			x, err := s.Docker.Volumes(q.Context())
			return x, refuse(err)
		}),
		r("DELETE", "/docker/volumes/{name}", "Removes such a place with everything in it, if nobody uses it. With \"unused\", all that nobody uses or gave a name.", change, nil, []docker.VolumeSeen{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			if err := s.Docker.DropVolume(q.Context(), q.PathValue("name")); err != nil {
				return nil, refuse(err)
			}
			x, err := s.Docker.Volumes(q.Context())
			return x, refuse(err)
		}),
		r("GET", "/docker/networks", "Docker's networks, and who is in them.", read, nil, []docker.NetSeen{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			x, err := s.Docker.Networks(q.Context())
			return x, refuse(err)
		}),
		r("DELETE", "/docker/networks/{name}", "Removes a network that was left behind and that nobody uses. The own ones are in Docker's settings.", change, nil, []docker.NetSeen{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			if err := s.Docker.DropNetwork(q.Context(), q.PathValue("name")); err != nil {
				return nil, refuse(err)
			}
			x, err := s.Docker.Networks(q.Context())
			return x, refuse(err)
		}),
		r("GET", "/docker/offers", "For each of the server's connections, a network that gives containers an address of their own at home. They can be added to Docker's settings as they are.", read, nil, []docker.Offer{}, func(s *Server, _ http.ResponseWriter, _ *http.Request, _ access.Who) (any, error) {
			return s.Docker.Offers(), nil
		}),
		r("GET", "/docker/ports", "Which ports of the server are in use, and by whom.", read, nil, []PortUse{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			return s.ports(q.Context()), nil
		}),
		r("POST", "/docker/look", "Says what an image says about itself: its ports, folders and values. It isn't loaded for that.", change, LookFor{}, docker.Found{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x LookFor
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			ctx, end := context.WithTimeout(q.Context(), 30*time.Second)
			defer end()
			f, err := s.Docker.LookUp(ctx, x.Image, x.Name, s.outside())
			return f, refuse(err)
		}),
		r("POST", "/docker/line", "Translates a line with “docker run”. Nothing is made yet.", change, RunLine{}, AppSeen{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x RunLine
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			a, notes, err := docker.FromLine(x.Line, s.Docker.Settings().Data)
			if err != nil {
				return nil, refuse(err)
			}
			return AppSeen{a, append([]string{}, a.Risks()...), append([]string{}, notes...)}, nil
		}),
		r("POST", "/docker/shown", "Writes a container's description as a line with “docker run”, as a Compose file and as a template.", change, docker.App{}, Shown{}, func(_ *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			a := docker.New("")
			if err := rest.Read(q, &a); err != nil {
				return nil, err
			}
			if err := a.Valid(); err != nil {
				return nil, refuse(err)
			}
			f, err := a.File()
			if err != nil {
				return nil, refuse(err)
			}
			t, err := a.Template()
			return Shown{a.Line(), f, t}, refuse(err)
		}),
		r("GET", "/docker/gone", "Descriptions of containers and groups that were removed, without their passwords. They're kept for a year.", change, nil, []docker.Gone{}, func(s *Server, _ http.ResponseWriter, _ *http.Request, _ access.Who) (any, error) {
			return s.Docker.Removed(), nil
		}),
		r("DELETE", "/docker/gone/{name}", "Forgets one. With ?stack=1, that of a group.", change, nil, []docker.Gone{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			if err := s.Docker.Forget(q.PathValue("name"), q.URL.Query().Get("stack") != ""); err != nil {
				return nil, refuse(err)
			}
			return s.Docker.Removed(), nil
		}),
		r("POST", "/docker/compose/look", "Says what a Compose file would make, what it asks for, and what is wrong with it. Nothing is saved or made.", change, docker.Looking{}, docker.StackLook{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x docker.Looking
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			v, err := s.Docker.StackLook(q.Context(), x, s.taken(q.Context(), s.boxesOf(q.Context(), x.Name)...))
			return v, refuse(err)
		}),
		r("GET", "/docker/compose/folder", "The Compose files of a folder on the server. ?path= says which.", change, nil, docker.Looking{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			p := q.URL.Query().Get("path")
			if p == "" {
				return nil, rest.Invalid("which folder is missing")
			}
			x, err := s.Docker.Folder(p)
			return x, refuse(err)
		}),
		r("POST", "/docker/compose/fetch", "Gets a Compose file from the internet, to look at it.", change, Address{}, docker.Looking{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x Address
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			b, at, err := s.fetch(q.Context(), x.Address)
			if err != nil {
				return nil, err
			}
			var out docker.Looking
			out.Start, out.Compose = true, b
			out.Name = nameOf(at)
			return out, nil
		}),
		r("GET", "/docker/stacks/{name}/versions", "Earlier versions of a group's files, the last one first.", change, nil, []docker.Version{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			x, err := s.Docker.Versions(q.PathValue("name"))
			return x, refuse(err)
		}),
		r("GET", "/docker/stacks/{name}/said", "What Docker said when the group was started, updated or stopped the last time.", change, nil, docker.Said{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			x, err := s.Docker.Said(q.Context(), q.PathValue("name"))
			return x, refuse(err)
		}),
		r("GET", "/docker/stacks/{name}/log", "What all containers of a group have written. With ?follow=1 it goes on. ?lines= says how much of the past. With ?marks=1, a line that went to stderr has the byte 0x1e after the name.", read, nil, nil, func(s *Server, w http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			n, err := strconv.Atoi(q.URL.Query().Get("lines"))
			if err != nil || n < 0 || n > 10000 {
				n = 500
			}
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			if err := s.Docker.StackLog(q.Context(), q.PathValue("name"), n, q.URL.Query().Get("follow") != "", q.URL.Query().Get("marks") != "", flushing{w}); err != nil {
				w.Header().Del("Content-Type")
				return nil, refuse(err)
			}
			return nil, nil
		}),
		r("GET", "/docker/attention", "Containers and groups that somebody should look at: with a fault, with an update, no longer looked after by their makers, or with a newer description in the list.", read, nil, []Wrong{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			return s.wrong(q.Context())
		}),
		r("GET", "/docker/gpus", "The graphics cards that a program of the lists can use, what it needs for each, and which of them this server has. ?from= is the entry that it was made from, such as “arknas/immich”. ?image= is its image, by which one that wasn't made from a list is known. Without options, the lists say nothing about it.", read, nil, appstore.GPUChoice{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			cards := docker.Cards()
			if c := appstore.GPUs(q.URL.Query().Get("from"), cards); c != nil {
				return c, nil
			}
			if c := appstore.GPUsOfImage(q.URL.Query().Get("image"), cards); c != nil {
				return c, nil
			}
			return appstore.GPUChoice{Options: []appstore.GPUOption{}}, nil
		}),
		r("POST", "/docker/newer", "What a container or group would be with the list's present description. What its owner chose stays. Nothing is changed yet.", change, Which{}, Merged{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x Which
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			return s.newer(q, x)
		}),
		r("PUT", "/docker/recipe", "Says that a container or group stays as it is, although the list has a newer description.", change, Which{}, Accepted{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x Which
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			i, ok := appstore.Find(s.from(x))
			if !ok {
				return nil, rest.Fail(http.StatusNotFound, "unknown", "%s isn't from the list", x.Name)
			}
			return accept(task.Task{}, s.Docker.Settle(x.Name, x.Stack, i.From(), i.Recipe))
		}),
	}
}

// ports puts together who uses which port. Containers that are stopped now count too.
func (s *Server) ports(ctx context.Context) []PortUse {
	by := map[string]PortUse{}
	put := func(p int, proto, who string, app bool) {
		if k := proto + " " + strconv.Itoa(p); p > 0 && by[k].By == "" {
			by[k] = PortUse{p, proto, who, app}
		}
	}
	// The server's own come first: no container may have them, also not one made before.
	if s.Firewall != nil {
		for k, what := range s.Firewall.Reserved() {
			proto, p, _ := strings.Cut(k, " ")
			n, _ := strconv.Atoi(p)
			put(n, proto, what, false)
		}
	}
	if v, err := s.Docker.Look(ctx, ""); err == nil {
		for _, x := range v.Apps {
			for _, p := range x.Ports {
				put(p.Outside, p.Protocol, x.Name, true)
			}
			// One that is stopped says nothing, but has them again when it starts.
			if a, ok := s.Docker.App(x.Name); ok && len(x.Ports) == 0 && !s.Docker.Own(a) && a.Network != "host" && !strings.HasPrefix(a.Network, "container:") {
				for _, p := range a.Ports {
					put(p.Outside, cmp.Or(p.Protocol, "tcp"), x.Name, true)
				}
			}
		}
	}
	if x, err := s.Book.Load(); err == nil {
		put(x.HTTPS, "tcp", "the server's own pages", false)
		put(x.HTTP, "tcp", "the server's own pages", false)
	}
	for p, who := range taken {
		put(p, "tcp", who, false)
		put(p, "udp", who, false)
	}
	for k := range listening("/proc/net") {
		proto, p, _ := strings.Cut(k, " ")
		n, _ := strconv.Atoi(p)
		put(n, proto, "a program of the server", false)
	}
	out := []PortUse{}
	for _, p := range by {
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b PortUse) int {
		return cmp.Or(cmp.Compare(a.Port, b.Port), cmp.Compare(a.Protocol, b.Protocol))
	})
	return out
}

// boxesOf are the names of a group's containers.
func (s *Server) boxesOf(ctx context.Context, stack string) (out []string) {
	if v, err := s.Docker.Look(ctx, ""); err == nil && stack != "" {
		for _, a := range v.Apps {
			if a.Stack == stack {
				out = append(out, a.Name)
			}
		}
	}
	return out
}

var (
	onGitHub = regexp.MustCompile(`^/([^/]+/[^/]+)/(?:blob|raw)/(.+)$`)
	onGitLab = regexp.MustCompile(`^(/.+/-)/blob/(.+)$`)
)

// plainFile turns the address of a page that shows a file into that of the file.
func plainFile(u *url.URL) {
	switch u.Host {
	case "github.com":
		if m := onGitHub.FindStringSubmatch(u.Path); m != nil {
			u.Host, u.Path = "raw.githubusercontent.com", "/"+m[1]+"/"+m[2]
		}
	case "gitlab.com":
		if m := onGitLab.FindStringSubmatch(u.Path); m != nil {
			u.Path = m[1] + "/raw/" + m[2]
		}
	}
	u.Fragment = ""
}

// nameOf proposes a group's name from where its file was.
func nameOf(u *url.URL) string {
	ps := strings.Split(strings.Trim(path.Dir(u.Path), "/"), "/")
	for _, p := range slices.Backward(ps) {
		if n := docker.Named(p); len(n) > 1 && !slices.Contains([]string{"main", "master", "docker", "deploy", "latest", "download", "raw", "compose", "examples", "example", "src", "refs", "heads"}, n) {
			return n
		}
	}
	return ""
}

// fetch gets a small text from the internet.
func (s *Server) fetch(ctx context.Context, at string) (string, *url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(at))
	if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" || u.User != nil {
		return "", nil, rest.Invalid("this isn't the address of a file. It begins with https://")
	}
	plainFile(u)
	ctx, end := context.WithTimeout(ctx, 20*time.Second)
	defer end()
	q, err := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
	if err != nil {
		return "", nil, refuse(err)
	}
	a, err := s.outside().Do(q)
	if err != nil {
		return "", nil, rest.Fail(http.StatusConflict, "refused", "%s can't be asked: %v", u.Host, reason(err))
	}
	defer a.Body.Close()
	if a.StatusCode != http.StatusOK {
		return "", nil, rest.Fail(http.StatusConflict, "refused", "%s answers %s", u.Host, a.Status)
	}
	b, err := io.ReadAll(io.LimitReader(a.Body, 1<<18+1))
	if err != nil {
		return "", nil, refuse(err)
	}
	if len(b) > 1<<18 {
		return "", nil, rest.Fail(http.StatusConflict, "refused", "this file is too long")
	}
	if t := http.DetectContentType(b); !strings.HasPrefix(t, "text/plain") && !strings.HasPrefix(t, "text/xml") {
		return "", nil, rest.Fail(http.StatusConflict, "refused", "there is a page at this address, not the file itself. Use the address of the file, which is often called “raw”")
	}
	return strings.ReplaceAll(string(b), "\r\n", "\n"), u, nil
}

func reason(err error) error {
	if u, ok := err.(*url.Error); ok {
		return u.Err
	}
	return err
}

// wrong finds what somebody should look at.
func (s *Server) wrong(ctx context.Context) ([]Wrong, error) {
	v, err := s.Docker.Look(ctx, "")
	if err != nil {
		return nil, refuse(err)
	}
	out := []Wrong{}
	add := func(w Wrong) { out = append(out, w) }
	recipe := func(name, from, recipe string, stack bool) {
		if i, ok := appstore.Find(from); ok && recipe != "" && (i.Recipe != recipe || appstore.GPUChanged(from, s.gpu(Which{name, stack}))) {
			add(Wrong{Name: name, Stack: stack, Kind: "recipe"})
		}
	}
	images := map[string][]string{}
	mine := map[string]bool{}
	for _, x := range v.Stacks {
		mine[x.Name] = true
	}
	for _, a := range v.Apps {
		if a.Stack != "" && mine[a.Stack] {
			images[a.Stack] = append(images[a.Stack], a.Image)
			continue
		}
		if a.Fault != "" {
			add(Wrong{Name: a.Name, Kind: "fault", Text: a.Fault})
		}
		if o, ok := appstore.Ended(a.Image); ok {
			add(Wrong{Name: a.Name, Kind: "ended", Text: o.Text, Instead: o.Instead})
		}
		if a.Update {
			add(Wrong{Name: a.Name, Kind: "update"})
		}
		recipe(a.Name, a.From, a.Recipe, false)
	}
	for _, x := range v.Stacks {
		if x.Fault != "" {
			add(Wrong{Name: x.Name, Stack: true, Kind: "fault", Text: x.Fault})
		}
		for _, i := range images[x.Name] {
			if o, ok := appstore.Ended(i); ok {
				add(Wrong{Name: x.Name, Stack: true, Kind: "ended", Text: o.Text, Instead: o.Instead})
				break
			}
		}
		if x.Update {
			add(Wrong{Name: x.Name, Stack: true, Kind: "update"})
		}
		recipe(x.Name, x.From, x.Recipe, true)
	}
	order := []string{"fault", "ended", "update", "recipe"}
	slices.SortStableFunc(out, func(a, b Wrong) int {
		return cmp.Or(cmp.Compare(slices.Index(order, a.Kind), slices.Index(order, b.Kind)), cmp.Compare(a.Name, b.Name))
	})
	return out, nil
}

// from is the entry that something was made from.
func (s *Server) from(x Which) string {
	if x.Stack {
		g, _ := s.Docker.Stack(x.Name)
		return g.From
	}
	a, _ := s.Docker.App(x.Name)
	return a.From
}

// gpu is the graphics card that something was set up for, or nil.
func (s *Server) gpu(x Which) *docker.GPU {
	if x.Stack {
		g, _ := s.Docker.Stack(x.Name)
		return g.GPU
	}
	a, _ := s.Docker.App(x.Name)
	return a.GPU
}

func (s *Server) newer(q *http.Request, x Which) (any, error) {
	i, ok := appstore.Find(s.from(x))
	if !ok {
		return nil, rest.Fail(http.StatusNotFound, "unknown", "%s isn't from the list", x.Name)
	}
	around := s.around(q)
	around.Self, around.GPU = x.Name, s.gpu(x)
	if a, ok := s.Docker.App(x.Name); ok && !x.Stack {
		around.Was = &a
	}
	r, err := appstore.Prepare(i.ID, around)
	if err != nil {
		return nil, refuse(err)
	}
	if x.Stack && r.Stack != nil {
		g, _ := s.Docker.Stack(x.Name)
		n, differs := appstore.NewerStack(g, *r.Stack)
		return Merged{Stack: &n, Differs: differs}, nil
	} else if x.Stack || r.App == nil {
		return nil, rest.Fail(http.StatusConflict, "refused", "the list has something of another kind under this name now")
	}
	a, _ := s.Docker.App(x.Name)
	n, differs := appstore.Newer(a, *r.App)
	return Merged{App: &n, Differs: differs}, nil
}

// clash is a port that a new or changed container wants, and somebody else has.
type clash = docker.LookPort

// taken says who has which port, such as "udp 53": "pihole". The containers of names don't
// count: those that are changed, and those that they were until now. The server's own name
// service doesn't count either, because a container's isn't reached at the same address.
func (s *Server) taken(ctx context.Context, names ...string) map[string]string {
	out := map[string]string{}
	for _, p := range s.ports(ctx) {
		if slices.Contains(names, p.By) || p.Port == 53 && !p.App && p.By == "a program of the server" {
			continue
		}
		by := p.By
		if !p.App && p.By != "a program of the server" {
			by = "the server (" + p.By + ")"
		}
		out[p.Protocol+" "+strconv.Itoa(p.Port)] = by
	}
	return out
}

// clashes are the ports of a container that are taken, with a free one for each.
func clashes(a docker.App, taken map[string]string) []clash {
	out := []clash{}
	if a.Network == "host" || strings.HasPrefix(a.Network, "container:") {
		return out
	}
	mine := map[string]bool{}
	for _, p := range a.Ports {
		if p.Outside == 0 {
			continue
		}
		proto := cmp.Or(p.Protocol, "tcp")
		k := proto + " " + strconv.Itoa(p.Outside)
		by := taken[k]
		if by == "" && mine[k] {
			by = "another port of the same container"
		}
		mine[k] = true
		if by == "" {
			continue
		}
		c := clash{Outside: p.Outside, Inside: p.Inside, Protocol: proto, By: by}
		for f := p.Outside + 1; f < 65536 && c.Free == 0; f++ {
			if k := proto + " " + strconv.Itoa(f); taken[k] == "" && !mine[k] {
				c.Free = f
			}
		}
		out = append(out, c)
	}
	return out
}

// refuseClashes says which ports have to be changed first.
func refuseClashes(l []clash) error {
	if len(l) == 0 {
		return nil
	}
	var says []string
	for _, c := range l {
		p := strconv.Itoa(c.Outside)
		if c.Protocol == "udp" {
			p += " UDP"
		}
		if c.Free != 0 {
			says = append(says, fmt.Sprintf("The port %s is in use by %s. Choose another one, such as %d.", p, c.By, c.Free))
		} else {
			says = append(says, fmt.Sprintf("The port %s is in use by %s. Choose another one.", p, c.By))
		}
	}
	return rest.Fail(http.StatusConflict, "port", "%s", strings.Join(says, " "))
}
