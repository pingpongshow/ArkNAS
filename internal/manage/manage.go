// Package manage is the service behind the server's pages. It checks who sends a request
// and what they may do, answers what belongs to the server as a whole, and passes the rest
// on to the storage daemon. It runs as root, but is only reached through a socket: the part
// that talks to the network is a program of its own, without any rights.
package manage

import (
	"arrayinspect/internal/bays"
	"arrayinspect/internal/ddns"
	"arrayinspect/internal/extra"
	"arrayinspect/internal/gear"
	"arrayinspect/internal/plugin"
	"arrayinspect/internal/python"
	"arrayinspect/internal/tune"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"arrayinspect/internal/access"
	"arrayinspect/internal/api"
	"arrayinspect/internal/appsave"
	"arrayinspect/internal/appstore"
	"arrayinspect/internal/backup"
	"arrayinspect/internal/bootopt"
	"arrayinspect/internal/docker"
	"arrayinspect/internal/files"
	"arrayinspect/internal/firewall"
	"arrayinspect/internal/home"
	"arrayinspect/internal/idle"
	"arrayinspect/internal/journal"
	"arrayinspect/internal/names"
	"arrayinspect/internal/network"
	"arrayinspect/internal/notify"
	"arrayinspect/internal/outgoing"
	"arrayinspect/internal/programs"
	"arrayinspect/internal/public"
	"arrayinspect/internal/rest"
	"arrayinspect/internal/script"
	"arrayinspect/internal/settings"
	"arrayinspect/internal/sshd"
	"arrayinspect/internal/tailnet"
	"arrayinspect/internal/task"
	"arrayinspect/internal/terminal"
	"arrayinspect/internal/theme"
	"arrayinspect/internal/update"
	"arrayinspect/internal/ups"
	"arrayinspect/internal/users"
	"arrayinspect/internal/vm"
	"arrayinspect/internal/vpn"
	"arrayinspect/internal/zfs"
)

// Socket is where the service listens.
const Socket = "/run/arknas/manager/manager.sock"

// Names of what the web part adds to a request. It removes them from what comes from outside.
const (
	ClientHeader = "X-Arknas-Client" // the address of the computer that asks
	HostHeader   = "X-Arknas-Host"   // the name that its browser shows
	// SafeHeader is "1" for a request with https://, and "0" for one with http:// while the
	// pages are offered so. Other requests can't use a sign-in.
	SafeHeader = "X-Arknas-Safe"
)

// Cookie is what a browser keeps. Its name makes browsers insist on a safe connection, and
// refuse one that another computer in the same domain has set. PlainCookie is the one for
// pages without https://, where browsers allow neither.
const (
	Cookie      = "__Host-arknas"
	PlainCookie = "arknas"
)

// cookie is the name of the sign-in's cookie for this request, and whether it needs https://.
func cookie(q *http.Request) (string, bool) {
	if q.Header.Get(SafeHeader) == "0" {
		return PlainCookie, false
	}
	return Cookie, true
}

// Server answers requests.
type Server struct {
	last    steady // the server's settings, as backups saw them last
	Keeper  *access.Keeper
	SignIns SignIns
	Setup   *Setup
	Way     *WayIn
	Host    Host
	// Storage is the storage daemon's socket.
	Storage string
	Version string
	// Cert is the server's certificate.
	Cert func() (Pair, error)
	// Own replaces it with the owner's, or ends that if both are empty.
	Own  func(Pair) error
	Book *Book
	// Config is the folder with all settings, and Persist saves it on the boot stick.
	Config  string
	Persist func() error
	// Private is a folder that only root can read. It's gone after a restart of the server.
	Private string
	// More has facts about the system itself that aren't in order. It may be nil.
	More func() []notify.Fact

	// Docker and Tasks may be nil only in tests.
	Docker *docker.Manager
	// Stick are the kernel's names of the boot sticks.
	Stick     func() ([]string, error)
	Tasks     *task.Runner
	VMs       *vm.Manager
	Network   *network.Manager
	Notices   *notify.Manager
	Scripts   *script.Manager
	UPS       *ups.Manager
	VPN       *vpn.Manager
	Firewall  *firewall.Manager
	Tailnet   *tailnet.Manager
	TailBoxes *tailnet.Boxes // containers that are devices of their own
	SSH       *sshd.Manager
	Themes    *theme.Book
	Home      *home.Book
	Update    *update.Manager
	Names     *names.Manager
	Public    *public.Manager // names reached from the internet, with their certificates
	DDNS      *ddns.Manager
	Graphs    *Graphs
	System    *SystemFolder
	Journal   *journal.Manager
	Runs      RunBook
	Files     *files.Manager
	Saves     *appsave.Manager
	Backups   *backup.Manager
	Cooler    *Cooler
	Plugins   *plugin.Manager
	SDR       *gear.SDR      // the TV drivers of RTL2832 sticks
	Extra     *extra.Manager // Nvidia's driver
	Tail      *extra.Manager // Tailscale
	Intel     *extra.Manager // programs for graphics of these makers
	AMD       *extra.Manager
	Python    *python.Manager
	handler   http.Handler
	told      told
	Bays      *bays.Manager
	Tune      *tune.Manager
	Idle      *idle.Manager
	Programs  *programs.Viewer
	Past      *programs.Past
	Cards     *Cards
	ZFS       *zfs.Manager
	Boot      *bootopt.Manager
	Starter   *Starter
	Outgoing  *outgoing.Manager
	Sources   *appstore.Store // lists of programs and plugins
	// CertFor is for a name that leads to a program.
	CertFor func(name string, all []string) (Pair, error)
	// Lines are the open terminals, and Shell opens one on the server.
	Lines terminal.Hub
	Shell func(id string, cols, rows int) (terminal.Line, error)

	// Safe is for a start without anything that was added, IsSafe is whether this one is, and
	// Start is the kernel's number of it.
	Safe   Safe
	IsSafe bool
	Start  string

	confs   confs      // the page Config
	setting sync.Mutex // also for held
	held    map[string]func()
	holds   int
	proved  map[string]time.Time // when a session gave its password for a terminal
	next    sync.Mutex           // Unraid's stick is looked at or chosen for the next start
	old     old                  // what was read from an Unraid system

	calls counter // of programs

	proxy *httputil.ReverseProxy
	api   *api.Client
}

// Right is what someone must be allowed to do for a request.
type Right struct {
	Group  string
	Change bool
	// Person means that a token isn't enough, and Admin that only an administrator may do it.
	Person, Admin bool
	Plugin        bool // only for what comes through a plugin's own socket
}

// Open is for requests that need no right, because they're about signing in.
var Open = Right{}

// Own is for what people do with their own account.
var Own = Right{Person: true}

// Route is one request that this service answers itself.
type Route struct {
	rest.Route
	Right Right
	do    func(*Server, http.ResponseWriter, *http.Request, access.Who) (any, error)
}

// passed lists what the storage daemon answers, and who may ask for it. Nothing that isn't
// in this list gets through.
var passed = map[string]Right{}

func pass(group string, reads, changes string) {
	for _, p := range strings.Fields(reads) {
		passed["GET "+p] = Right{Group: group}
	}
	for _, p := range strings.Fields(changes) {
		m, p, _ := strings.Cut(p, ":")
		passed[m+" "+p] = Right{Group: group, Change: true}
	}
}

func init() {
	pass("storage", "/drives/{id}/readings /array /array/events /array/operations /array/operations/{id} /array/checks /array/journal /array/settings /disks /disks/unready /drives /pools /unlock /unlock/sticks /guests",
		// The headers and the report aren't for everybody who may look.
		"GET:/array/header/{slot} GET:/pools/header/{drive} GET:/array/diagnostics POST:/array/plans POST:/array/plans/{token} POST:/drives/{id}/accept POST:/drives/spin "+
			"POST:/unlock POST:/unlock/ways POST:/unlock/helper DELETE:/unlock/ways/{name} PUT:/unlock/ways/{name}/lock PUT:/array/settings "+
			"PUT:/guests/drives/{id} DELETE:/guests/drives/{id} POST:/guests/prepare POST:/guests/drives/{id}/open POST:/guests/drives/{id}/close")
	pass("storage", "/shift", "POST:/shift/plan DELETE:/shift/plan POST:/shift/start")
	pass("shares", "/shares /shares/{name}/empty /mover /mover/runs", "PUT:/shares PUT:/shares/access/{user} POST:/shares/sizes POST:/shares/sizes/stop PUT:/shares/{name} POST:/shares/{name}/rename DELETE:/shares/{name} POST:/mover/start POST:/mover/stop")
	pass("users", "/users /domain /domain/names", "")
	// Erasing another system's boot stick, or formatting a drive anew, can't be undone.
	passed["POST /disks/{serial}/erase"] = Right{Group: "storage", Change: true, Person: true, Admin: true}
	passed["POST /disks/{serial}/reformat"] = Right{Group: "storage", Change: true, Person: true, Admin: true}
	for _, p := range []string{"PUT /users", "PUT /users/{name}", "DELETE /users/{name}", "POST /domain/join", "POST /domain/leave"} {
		passed[p] = Right{Group: "users", Change: true, Person: true, Admin: true}
	}
	// These read a folder of the server that the request names.
	for _, p := range []string{"POST /shares/import", "POST /users/import"} {
		passed[p] = Right{Group: "settings", Change: true, Person: true, Admin: true}
	}
}

// kept are the daemon's routes that only programs on the server itself use.
var kept = []string{"GET /place", "GET /openapi.json"}

type key int

const (
	peerKey key = iota
	pluginKey
)

// Peer remembers which user of the system is at the other end of a connection.
func Peer(ctx context.Context, c net.Conn) context.Context {
	return context.WithValue(ctx, peerKey, uidOf(c))
}

// who finds out who sent a request, and checks that a web page from elsewhere didn't make
// their browser send it.
func (s *Server) who(q *http.Request) (access.Who, error) {
	// First of all: in its container, a plugin may well be root.
	if w, is, err := s.plugin(q); is {
		return w, err
	}
	if uid, ok := q.Context().Value(peerKey).(int); ok && uid == 0 && q.Header.Get(ClientHeader) == "" {
		return access.Who{Name: "root", Role: users.Admin, Local: true}, nil
	}
	if a := q.Header.Get("Authorization"); a != "" {
		t, ok := strings.CutPrefix(a, "Bearer ")
		if !ok {
			return access.Who{}, rest.Fail(http.StatusUnauthorized, "sign-in", "only tokens can be used like this")
		}
		w, err := s.Keeper.Token(t, client(q))
		if m, ok := q.Context().Value(whoKey).(*access.Who); ok {
			*m = w
		}
		return w, err
	}
	name, _ := cookie(q)
	c, err := q.Cookie(name)
	if err != nil {
		return access.Who{}, rest.Fail(http.StatusUnauthorized, "sign-in", "please sign in")
	}
	if err := own(q); err != nil {
		return access.Who{}, err
	}
	return s.Keeper.Session(c.Value)
}

// own checks that a request which may change something comes from our own pages. The cookie
// isn't sent with others anyway; this is for browsers that do it wrong.
func own(q *http.Request) error {
	site, from := q.Header.Get("Sec-Fetch-Site"), q.Header.Get("Origin")
	if q.Method == "GET" && (site == "" || site == "same-origin" || site == "none") {
		return nil
	}
	if site == "" && from != "" {
		if u, err := url.Parse(from); err == nil && u.Host != "" && u.Host == q.Header.Get(HostHeader) {
			site = "same-origin"
		}
	}
	if site == "same-origin" {
		return nil
	}
	return rest.Fail(http.StatusForbidden, "forbidden", "this request didn't come from the server's own pages")
}

func (s *Server) allowed(q *http.Request, r Right) (access.Who, error) {
	if r == Open {
		return access.Who{}, nil
	}
	w, err := s.who(q)
	if err != nil {
		return w, err
	}
	switch {
	case r.Plugin && !strings.HasPrefix(w.Token, pluginMark):
		return w, rest.Fail(http.StatusForbidden, "forbidden", "this is only for plugins")
	case !r.Plugin && r.Group == "" && strings.HasPrefix(w.Token, pluginMark):
		return w, rest.Fail(http.StatusForbidden, "forbidden", "this isn't for plugins")
	case r.Person && w.Token != "":
		return w, rest.Fail(http.StatusForbidden, "forbidden", "a token isn't enough for this")
	case r.Admin && w.Role != users.Admin:
		return w, rest.Fail(http.StatusForbidden, "forbidden", "only an administrator may do this")
	case r.Group != "" && !w.May(r.Group, r.Change):
		return w, rest.Fail(http.StatusForbidden, "forbidden", "%s isn't allowed to do this", w.Name)
	}
	return w, nil
}

// sure asks for the password of whoever changes a user, or somebody who finds a computer on
// which an administrator is signed in could take over the server for good. The rest of the
// request goes on to the storage service.
func (s *Server) sure(q *http.Request, who access.Who) error {
	var x struct {
		api.Person
		Own string `json:"own_password"`
	}
	if err := rest.Read(q, &x); err != nil {
		return err
	}
	if x.Own == "" && !who.Local { // a page asks like this first, and it isn't a wrong guess
		return rest.Fail(http.StatusForbidden, "password", "give your own password too")
	}
	if err := s.Keeper.Again(who, x.Own, client(q)); err != nil {
		return err
	}
	b, err := json.Marshal(x.Person)
	q.Body, q.ContentLength = io.NopCloser(bytes.NewReader(b)), int64(len(b))
	return err
}

// Handler makes the routes into a web server.
func (s *Server) Handler() http.Handler {
	s.api = api.Dial(s.Storage)
	s.proxy = &httputil.ReverseProxy{
		Rewrite: func(p *httputil.ProxyRequest) {
			p.Out.URL.Scheme, p.Out.URL.Host = "http", "arknas"
			for _, h := range []string{"Cookie", "Authorization", ClientHeader, HostHeader, SafeHeader} { // not its business
				p.Out.Header.Del(h)
			}
		},
		Transport:     s.api.HTTP.Transport,
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, q *http.Request, err error) {
			if q.Context().Err() == nil {
				rest.Refuse(w, rest.Fail(http.StatusBadGateway, "failed", "the storage service doesn't answer. The server's log says why"))
			}
		},
	}
	m := http.NewServeMux()
	for _, r := range Routes {
		most := int64(1 << 20)
		if r.Path == "/system/restore" {
			most = settings.Size * 2
		}
		if r.Path == "/system/update/file" || slices.Contains([]string{"/packages/nvidia", "/packages/tailscale", "/packages/intel", "/packages/amd"}, r.Path) {
			most = 3 << 30
		}
		if r.Path == "/users/{name}/picture" {
			most = faceFile
		}
		if r.Path == "/home/background" {
			most = backFile
		}
		if r.Path == "/files/upload" {
			most = 1 << 50
		}
		if r.Path == "/docker/sources/{id}/file" { // a list of apps, brought without the internet
			most = appstore.SourceSize + 1
		}
		m.HandleFunc(r.Method+" "+rest.Base+r.Path, func(w http.ResponseWriter, q *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			q.Body = http.MaxBytesReader(w, q.Body, most)
			who, err := s.allowed(q, r.Right)
			var out any
			if err == nil {
				out, err = r.do(s, w, q, who)
			}
			if r.Path == "/auth/login" && err != nil {
				s.SignIns.Add(SignIn{Time: time.Now(), From: client(q), Problem: err.Error()})
			}
			if err != nil {
				// A browser that is still sending when the connection ends never shows the answer.
				if most > 1<<20 && who.Name != "" {
					io.CopyN(io.Discard, q.Body, 1<<30)
				}
				rest.Refuse(w, err)
			} else if out != nil {
				rest.Send(w, http.StatusOK, out)
			}
		})
	}
	for p, right := range passed {
		method, path, _ := strings.Cut(p, " ")
		m.HandleFunc(method+" "+rest.Base+path, func(w http.ResponseWriter, q *http.Request) {
			q.Body = http.MaxBytesReader(w, q.Body, 1<<20)
			who, err := s.allowed(q, right)
			if err != nil {
				rest.Refuse(w, err)
				return
			}
			if method == "PUT" && path == "/users/{name}" {
				if err := s.sure(q, who); err != nil {
					rest.Refuse(w, err)
					return
				}
			}
			if !right.Change {
				s.proxy.ServeHTTP(w, q)
				return
			}
			t := &tee{ResponseWriter: w}
			s.proxy.ServeHTTP(t, q)
			err = t.result()
			if method == "DELETE" && path == "/users/{name}" && err == nil {
				if m, e := s.Keeper.People(); e == nil {
					s.faces().Only(m.List())
				}
			}
			if who.Name == q.PathValue("name") && method == "PUT" && path == "/users/{name}" && err == nil {
				s.Keeper.Renew(who)
			}
		})
	}
	// For the web part only, which passes nothing on that doesn't begin with /api/.
	m.HandleFunc("GET /certificate", func(w http.ResponseWriter, q *http.Request) {
		if q.Header.Get(ClientHeader) != "" || s.Cert == nil {
			http.NotFound(w, q)
			return
		}
		p, err := s.Cert()
		if s.Public != nil {
			if c, k, ok := s.Public.Cert(q.URL.Query().Get("name")); ok {
				rest.Send(w, http.StatusOK, Pair{c, k})
				return
			}
		}
		if n := q.URL.Query().Get("name"); n != "" && s.CertFor != nil {
			var all []string
			for _, x := range s.Names.Settings().Names {
				all = append(all, x.Host)
			}
			if slices.Contains(all, n) {
				p, err = s.CertFor(n, all)
			}
		}
		if err != nil && p.Cert == "" {
			rest.Refuse(w, err)
			return
		}
		rest.Send(w, http.StatusOK, p)
	})
	m.HandleFunc("POST /letgo", s.letgo)
	m.HandleFunc("DELETE /letgo/{id}", s.letgo)
	m.HandleFunc("GET /names", func(w http.ResponseWriter, q *http.Request) {
		if q.Header.Get(ClientHeader) != "" {
			http.NotFound(w, q)
			return
		}
		ws := s.Names.Ways(s.boxes(q.Context()))
		if s.Public != nil {
			for i := range ws {
				ws[i].Public, ws[i].Only = s.Public.Of(ws[i].Host)
			}
		}
		rest.Send(w, http.StatusOK, ws)
	})
	// Whether names are reached from the internet, and the server's own pages too.
	m.HandleFunc("GET /guard", func(w http.ResponseWriter, q *http.Request) {
		if q.Header.Get(ClientHeader) != "" {
			http.NotFound(w, q)
			return
		}
		var g Guard
		if s.Public != nil {
			g.Public, g.Admin = s.Public.Guard()
		}
		rest.Send(w, http.StatusOK, g)
	})
	// What Let's Encrypt is shown on port 80, to prove a name.
	m.HandleFunc("GET /acme/{token}", func(w http.ResponseWriter, q *http.Request) {
		a, ok := "", false
		if s.Public != nil && q.Header.Get(ClientHeader) == "" {
			a, ok = s.Public.Answer(q.PathValue("token"))
		}
		if !ok {
			http.NotFound(w, q)
			return
		}
		w.Header().Set("Content-Type", "text/plain")
		io.WriteString(w, a)
	})
	m.HandleFunc("GET /ports", func(w http.ResponseWriter, q *http.Request) {
		if q.Header.Get(ClientHeader) != "" {
			http.NotFound(w, q)
			return
		}
		x, _ := s.Book.Load()
		p := Ports{Secure: x.Secure, HTTPS: x.HTTPS, HTTP: x.HTTP}
		if h := s.Home.Settings(); h.On {
			p.Home = h.Port
		}
		rest.Send(w, http.StatusOK, p)
	})
	m.HandleFunc("/", func(w http.ResponseWriter, q *http.Request) {
		rest.Refuse(w, rest.Fail(http.StatusNotFound, "unknown", "there is no %s %s", q.Method, q.URL.Path))
	})
	s.handler = s.count(m)
	return s.handler
}

// Ports are where the pages are offered.
type Ports struct {
	Secure bool `json:"secure"` // with https:// only; otherwise the pages are at HTTP, unencrypted
	HTTPS  int  `json:"https"`
	HTTP   int  `json:"http"`
	Home   int  `json:"home"` // 0 if there is no home page
}

// tee keeps the beginning of an answer for the log.
type tee struct {
	http.ResponseWriter
	code int
	text []byte
}

func (t *tee) WriteHeader(c int) { t.code = c; t.ResponseWriter.WriteHeader(c) }

func (t *tee) Write(b []byte) (int, error) {
	if n := 4096 - len(t.text); n > 0 && t.Header().Get("Content-Type") == "application/json" {
		t.text = append(t.text, b[:min(n, len(b))]...)
	}
	return t.ResponseWriter.Write(b)
}

func (t *tee) Unwrap() http.ResponseWriter { return t.ResponseWriter }

func (t *tee) result() error {
	if t.code < 300 {
		return nil
	}
	var p rest.Problem
	json.Unmarshal(t.text, &p)
	return errors.New(p.Error)
}

func rights(d map[string]any, method, path string, r Right) {
	op, _ := d["paths"].(map[string]map[string]any)[path][strings.ToLower(method)].(map[string]any)
	what := r.Group + ":read"
	switch {
	case op == nil || r == Open:
		return
	case r.Person || r.Plugin || r.Group == "":
		what = "person"
	case r.Change:
		what = r.Group + ":change"
	}
	op["x-right"] = what
}

// OpenAPI describes everything that programs can ask for.
func OpenAPI() map[string]any {
	var all []rest.Route
	for _, r := range Routes {
		all = append(all, r.Route)
	}
	for _, r := range api.Routes {
		if p := r.Method + " " + r.Path; !slices.Contains(kept, p) {
			all = append(all, r.Route)
		}
	}
	d := rest.Describe("ArkNAS", all)
	d["components"].(map[string]any)["securitySchemes"] = map[string]any{"token": map[string]any{"type": "http", "scheme": "bearer"}}
	// What a key needs for a request. "person" means that no key is enough.
	for _, r := range Routes {
		rights(d, r.Method, r.Path, r.Right)
	}
	for k, r := range passed {
		method, path, _ := strings.Cut(k, " ")
		rights(d, method, path, r)
	}
	d["security"] = []any{map[string]any{"token": []string{}}}
	return d
}
