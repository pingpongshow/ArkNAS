package web

import (
	"arrayinspect/internal/bundle"
	"arrayinspect/internal/extra"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"arrayinspect/internal/about"
	"arrayinspect/internal/access"
	"arrayinspect/internal/api"
	"arrayinspect/internal/bootopt"
	"arrayinspect/internal/clock"
	"arrayinspect/internal/docker"
	"arrayinspect/internal/files"
	"arrayinspect/internal/firewall"
	"arrayinspect/internal/home"
	"arrayinspect/internal/journal"
	"arrayinspect/internal/manage"
	"arrayinspect/internal/names"
	"arrayinspect/internal/network"
	"arrayinspect/internal/notify"
	"arrayinspect/internal/outgoing"
	"arrayinspect/internal/programs"
	"arrayinspect/internal/python"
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

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

type fakeHost struct {
	name, did string
	set       manage.Machine
}

func (h *fakeHost) Name() string          { return h.name }
func (h *fakeHost) Rename(n string) error { h.name = n; return nil }
func (h *fakeHost) System(v string) (manage.System, error) {
	return manage.System{Name: h.name, Version: v}, nil
}
func (h *fakeHost) Power(what string) error { h.did = what; return nil }
func (h *fakeHost) Free(p int) error {
	if p == 8000 {
		return errors.New("another program uses it")
	}
	return nil
}
func (h *fakeHost) Opened(context.Context) []manage.Opened { return nil }
func (h *fakeHost) Sharing(context.Context) manage.Sharing { return manage.Sharing{} }
func (h *fakeHost) Traffic() []manage.Traffic              { return []manage.Traffic{} }

func (h *fakeHost) About() about.Info {
	return about.Info{Board: about.Board{Model: "B1", Serial: "EX-1"}}
}
func (h *fakeHost) Clocks() manage.Clocks      { return manage.Clocks{} }
func (h *fakeHost) SetClock(t time.Time) error { return nil }
func (h *fakeHost) Clock(_ context.Context, x manage.Machine) clock.Seen {
	return clock.Seen{Now: time.Now(), Zone: x.Zone, Hand: x.Hand, Right: !x.Hand, Usual: []string{}}
}
func (h *fakeHost) Apply(_, x manage.Machine) error { h.set = x; return nil }

// noDocker is a server on which Docker is switched off.
type noDocker struct{}

func (noDocker) Ready(string) (bool, string) { return false, "" }
func (noDocker) Up(docker.Daemon) error      { return errors.New("not here") }
func (noDocker) Down() error                 { return nil }
func (noDocker) Running() (bool, string)     { return false, "" }
func (noDocker) Folder(string) error         { return nil }
func (noDocker) Look(context.Context, string, string) error {
	return nil
}
func (noDocker) Zone() string              { return "Etc/UTC" }
func (noDocker) Lans() []docker.Lan        { return nil }
func (noDocker) Reach([]docker.Way) error  { return nil }
func (noDocker) Reached([]docker.Way) bool { return true }
func (noDocker) Files(string, []string) (map[string]string, error) {
	return nil, errors.New("not here")
}
func (noDocker) Compose(context.Context, string, func(string), ...string) (string, error) {
	return "", errors.New("not here")
}

type noVPN struct{}

func (noVPN) Up(vpn.Config, []netip.Prefix, []netip.Prefix) (map[string]string, error) {
	return nil, nil
}
func (noVPN) Dump(string) (string, error) { return "", nil }
func (noVPN) Near() []netip.Prefix        { return nil }
func (noVPN) Home() []netip.Prefix        { return nil }
func (noVPN) DNS() string                 { return "" }
func (noVPN) Hold(vpn.Config) error       { return nil }
func (noVPN) Call(vpn.Card) error         { return nil }
func (noVPN) Outside(context.Context) (string, string, error) {
	return "", "", errors.New("not here")
}
func (noVPN) Find(context.Context, string) ([]string, error) { return nil, errors.New("not here") }

type noUPS struct{}

func (noUPS) Serve(ups.Settings) error { return nil }
func (noUPS) Off(bool, string) error   { return errors.New("not here") }
func (noUPS) Ask(string, int, string) (map[string]string, error) {
	return nil, errors.New("not here")
}
func (noUPS) Find() []ups.Found { return []ups.Found{} }
func (noUPS) Drivers() []string { return nil }
func (noUPS) AskAPC(string, int) (map[string]string, error) {
	return nil, errors.New("not here")
}
func (noUPS) CanTest() bool { return false }
func (noUPS) Test() error   { return errors.New("not here") }

type noScripts struct{}

func (noScripts) Start(string, string, string) error        { return errors.New("not here") }
func (noScripts) Running(string) bool                       { return false }
func (noScripts) Stop(string) error                         { return nil }
func (noScripts) Log(string, string, time.Time, int) []byte { return nil }

type noPython struct{}

func (noPython) Pip() string                                              { return "" }
func (noPython) Version() string                                          { return "3.13.5" }
func (noPython) Tool() bool                                               { return true }
func (noPython) Make(context.Context, string, []string, bool) error       { return nil }
func (noPython) Newer(context.Context, string) (map[string]string, error) { return nil, nil }
func (noPython) Place() (string, error)                                   { return "", errors.New("storage is closed") }
func (noPython) Pool(string) string                                       { return "" }

type noVMs struct{ noDocker }

func (noVMs) Running() bool { return false }

func (noVMs) Up(vm.Service) error          { return errors.New("not here") }
func (noVMs) Give(string) error            { return nil }
func (noVMs) Hardware() []string           { return nil }
func (noVMs) Noted(string) ([]byte, error) { return nil, os.ErrNotExist }
func (noVMs) Note(string, string, func([]byte) ([]byte, error), string) error {
	return errors.New("not here")
}
func (noVMs) MakeDisk(string, string, int) error { return errors.New("not here") }

type noCards struct{}

func (noCards) Cards() []network.Card                    { return []network.Card{} }
func (noCards) Join([]string)                            {}
func (noCards) Scan(string) ([]network.Air, error)       { return nil, nil }
func (noCards) Addresses() []string                      { return []string{} }
func (noCards) Reload([]string) error                    { return nil }
func (noCards) State(string) network.State               { return network.State{} }
func (noCards) Details(network.Card) (d network.Details) { return d }
func (noCards) Routes() []byte                           { return nil }
func (noCards) Servers() []string                        { return []string{} }
func (noCards) Answer(string) error                      { return nil }
func (noCards) Ask(s, _ string) network.Asked            { return network.Asked{Server: s} }

type noNames struct{}

func (noNames) Announce([]string, []netip.Addr) {}
func (noNames) Heard() map[string]string        { return nil }
func (noNames) Addresses() []netip.Addr         { return nil }

type world struct {
	sent   int // the size of an update that arrived
	sock   string
	t      *testing.T
	url    string
	host   *fakeHost
	people *users.Manager
	got    chan *http.Request // what reached the storage daemon
	m      *manage.Server
	new    bool // the screen says that the server is new
	plain  string
}

// begin runs all three services: the web part, the management, and a storage daemon that
// only knows users.
func begin(t *testing.T) *world {
	dir, err := os.MkdirTemp("/tmp", "ark") // a socket's path must be short
	must(t, err)
	t.Cleanup(func() { os.RemoveAll(dir) })
	w := &world{t: t, host: &fakeHost{name: "tower"}, got: make(chan *http.Request, 100)}
	w.people = &users.Manager{Dir: dir}
	must(t, w.people.Load())
	storage := (&api.Server{Users: w.people}).Handler()
	sock := func(name string, h http.Handler) string {
		f := filepath.Join(dir, name)
		l, err := net.Listen("unix", f)
		must(t, err)
		s := &http.Server{Handler: h, ConnContext: manage.Peer}
		go s.Serve(l)
		t.Cleanup(func() { s.Close() })
		return f
	}
	sp := sock("s", http.HandlerFunc(func(rw http.ResponseWriter, q *http.Request) {
		w.got <- q
		switch {
		case strings.Contains(q.URL.Path, "/users"):
			storage.ServeHTTP(rw, q)
		case strings.HasSuffix(q.URL.Path, "/array/plans/abc"):
			rest.Send(rw, 202, api.Operation{ID: "1", Command: "array stop"})
		case strings.HasSuffix(q.URL.Path, "/array/plans"):
			rest.Refuse(rw, rest.Fail(409, "refused", "the array is stopped"))
		default:
			rest.Send(rw, 200, api.Array{State: "started"})
		}
	}))
	people := func() (*users.Manager, error) { m := &users.Manager{Dir: dir}; return m, m.Load() }
	k := &access.Keeper{File: dir + "/access.toml", Run: dir, People: people, Idle: time.Hour}
	must(t, k.Load())
	c := manage.Certificate{Dir: dir + "/tls", Persist: func() error { return nil }}
	setup := &manage.Setup{Failed: dir + "/failed", People: people, Show: func(new bool) { w.new = new }}
	must(t, setup.Tick())
	w.m = &manage.Server{Keeper: k, Setup: setup, Host: w.host, Storage: sp, Version: "1.2.3", Cert: func() (manage.Pair, error) { return c.Get(w.host.name, time.Now()) },
		Own: func(p manage.Pair) error { return c.SetOwn(p, time.Now()) }, Book: &manage.Book{File: dir + "/manage.toml", Persist: func() error { return nil }}, Config: dir, Persist: func() error { return nil }}
	w.m.Tasks = &task.Runner{}
	w.m.Extra = &extra.Manager{Run: dir + "/extra", Trust: func() (t bundle.Trust, err error) { return t, errors.New("no keys") }, Host: noExtra{}, From: func() string { return "" }}
	w.m.Tail = &extra.Manager{Run: dir + "/extra", Trust: func() (t bundle.Trust, err error) { return t, errors.New("no keys") }, Host: noExtra{}, From: func() string { return "" }}
	w.m.Docker = &docker.Manager{Dir: dir + "/docker", Run: dir + "/run", Persist: func() error { return nil }, Host: noDocker{}, Engine: docker.Dial(dir + "/none"), Tasks: w.m.Tasks}
	w.m.Docker.Load()
	w.m.VMs = &vm.Manager{Dir: dir + "/vms", Run: dir + "/run", Persist: func() error { return nil }, Host: noVMs{}}
	w.m.VMs.Load()
	w.m.Scripts = &script.Manager{Dir: dir + "/scripts", Run: dir + "/own", Persist: func() error { return nil }, Host: noScripts{}, Open: func() bool { return false }}
	w.m.Scripts.Load()
	w.m.Python = &python.Manager{File: dir + "/python.toml", Persist: func() error { return nil }, Host: noPython{}, Scripts: w.m.Scripts.List}
	w.m.Python.Load()
	w.m.UPS = &ups.Manager{File: dir + "/ups.toml", Host: noUPS{}, Persist: func() error { return nil }, Log: func(string) {}}
	w.m.UPS.Load()
	w.m.Firewall = &firewall.Manager{File: dir + "/firewall.toml", Host: noWall{}, Persist: func() error { return nil }, Log: func(string) {}}
	w.m.Firewall.Load()
	w.m.SSH = &sshd.Manager{File: dir + "/ssh.toml", Dir: dir + "/ssh", Host: noSSH{}, Persist: func() error { return nil }}
	w.m.SSH.Load()
	w.m.Shell = func(string, int, int) (terminal.Line, error) { return newEcho(), nil }
	w.m.Lines.Grace = time.Minute
	w.m.Tailnet = &tailnet.Manager{File: dir + "/tailscale.toml", Host: noTail{}, Persist: func() error { return nil }, Log: func(string) {}}
	w.m.Themes = &theme.Book{File: dir + "/themes.toml", Built: theme.Built, Persist: func() error { return nil }}
	w.m.Home = &home.Book{File: dir + "/home.toml", Persist: func() error { return nil }}
	w.m.Home.Load()
	w.m.Names = &names.Manager{File: dir + "/names.toml", Host: noNames{}, Persist: func() error { return nil }, Server: func() string { return "box" }}
	w.m.Names.Load()
	w.m.Journal = &journal.Manager{File: dir + "/log.toml", Place: func() (string, error) { return dir, nil }, Server: func() string { return "box" }, Log: func(string) {}}
	w.m.Journal.Load()
	w.m.ZFS = &zfs.Manager{File: filepath.Join(dir, "snapshots.toml"), Root: "/mnt", Persist: func() error { return nil }, Log: func(string) {}, Now: time.Now, Run: func(context.Context, string, ...string) (string, error) { return "", exec.ErrNotFound }}
	w.m.ZFS.Load()
	w.m.Outgoing = &outgoing.Manager{File: filepath.Join(dir, "proxy.toml"), Env: filepath.Join(dir, "proxy.env"), Persist: func() error { return nil }}
	w.m.Starter = &manage.Starter{Log: func(string) {}, Call: func(context.Context, func(string), ...string) error { return errors.New("no stick") }}
	w.m.Boot = &bootopt.Manager{File: filepath.Join(dir, "boot.toml"), Sys: dir, Cmdline: dir + "/cmdline", Persist: func() error { return nil }, Run: func(context.Context, ...string) ([]byte, error) { return nil, errors.New("no stick") }}
	w.m.Programs = &programs.Viewer{Proc: dir, Cores: 1}
	w.m.Files = &files.Manager{Root: dir, Shares: "user", Log: func(string) {}}
	w.m.Update = &update.Manager{Client: http.DefaultClient, From: func() string { x, _ := w.m.Book.Load(); return x.Updates }, Run: func(_ context.Context, in io.Reader, args ...string) ([]byte, error) {
		if in != nil {
			b, _ := io.ReadAll(in)
			w.sent = len(b)
		}
		return []byte(`{"running":{"version":"1","build":5,"kernel":"6"},"slot":"a","confirmed":true}`), nil
	}}
	w.m.VPN = &vpn.Manager{File: dir + "/vpn.toml", Host: noVPN{}, Persist: func() error { return nil }, Log: func(string) {}}
	w.m.VPN.Load()
	w.m.Notices = &notify.Manager{File: dir + "/notify.toml", Run: dir + "/notices", Persist: func() error { return nil }, Server: func() string { return "box" }}
	w.m.Notices.Load()
	w.m.Network = &network.Manager{File: dir + "/network.toml", Files: dir + "/net", Run: dir, Persist: func() error { return nil }, Host: noCards{}}
	mp := sock("m", w.m.Handler())
	w.sock = mp
	safe, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	plain, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	_, port, _ := net.SplitHostPort(safe.Addr().String())
	ctx, stop := context.WithCancel(context.Background())
	t.Cleanup(stop)
	s := &Server{Manager: mp, Port: port, Files: fstest.MapFS{"index.html": {Data: []byte("the page")}, "lasting/a.js": {Data: []byte("x")}}}
	go s.Serve(ctx, safe, plain)
	w.url, w.plain = "https://"+safe.Addr().String(), "http://"+plain.Addr().String()
	return w
}

type browser struct {
	*http.Client
	w *world
	h map[string]string
}

func (w *world) browser() *browser {
	j, _ := cookiejar.New(nil)
	return &browser{&http.Client{Jar: j, Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}, w, map[string]string{"Sec-Fetch-Site": "same-origin"}}
}

func (b *browser) do(method, path string, in any, out any) (int, string) {
	b.w.t.Helper()
	var body io.Reader
	if in != nil {
		x, _ := json.Marshal(in)
		body = bytes.NewReader(x)
	}
	q, _ := http.NewRequest(method, b.w.url+"/api/v1"+path, body)
	for k, v := range b.h {
		q.Header.Set(k, v)
	}
	r, err := b.Do(q)
	must(b.w.t, err)
	defer r.Body.Close()
	x, _ := io.ReadAll(r.Body)
	var p rest.Problem
	if r.StatusCode >= 300 {
		json.Unmarshal(x, &p)
	} else if out != nil {
		must(b.w.t, json.Unmarshal(x, out))
	}
	return r.StatusCode, p.Code
}

func (b *browser) wants(status int, code, method, path string, in any) {
	b.w.t.Helper()
	if s, c := b.do(method, path, in, nil); s != status || c != code {
		b.w.t.Errorf("%s %s: %d %q, not %d %q", method, path, s, c, status, code)
	}
}

// seen empties the list of what reached the storage daemon.
func (w *world) seen() (out []*http.Request) {
	for {
		select {
		case q := <-w.got:
			out = append(out, q)
		default:
			return out
		}
	}
}

func TestFirst(t *testing.T) {
	w := begin(t)
	b := w.browser()
	var me manage.Me
	b.do("GET", "/auth", nil, &me)
	if !me.Setup || me.User != "" || me.Version != "" || me.Server != "tower" {
		t.Errorf("%+v", me)
	}
	if !w.new {
		t.Fatal("the screen doesn't say that the server is new")
	}
	b.wants(409, "refused", "POST", "/auth/setup", manage.First{Name: "anna", Password: "short"})
	b.wants(409, "refused", "POST", "/auth/setup", manage.First{Name: "root", Password: "long enough"})
	if s, c := b.do("POST", "/auth/setup", manage.First{Name: "anna", Password: "long enough"}, &me); s != 200 || me.User != "anna" || me.Role != "admin" || !slices.Contains(me.Can, "users:change") || me.Version != "1.2.3" {
		t.Fatal(s, c, me)
	}
	b.wants(200, "", "GET", "/system", nil)
	if w.new {
		t.Error("the screen still says that the server is new")
	}
	w.browser().wants(409, "refused", "POST", "/auth/setup", manage.First{Name: "eve", Password: "long enough"})
	if l := w.people.List(); len(l) != 1 || l[0].Shares {
		t.Error(l)
	}
}

// A forgotten password needs the menu at the start and the code on the server's screen.
func TestForgotten(t *testing.T) {
	w := begin(t)
	old := w.sign("anna", users.Admin)
	w.sign("vera", users.Viewer)
	dir, shown, now := t.TempDir(), "", time.Now()
	line := filepath.Join(dir, "cmdline")
	way := func(text string) {
		os.WriteFile(line, []byte(text), 0o600)
		w.m.Way = &manage.WayIn{Cmdline: line, Run: dir, Show: func(s string) { shown = s }}
		must(t, w.m.Way.Begin(now))
	}
	x := manage.Forgotten{Code: "AAAAA-AAAAA", Name: "anna", Password: "quite a new one"}
	way("quiet arknas.safe=1")
	w.browser().wants(409, "refused", "POST", "/auth/forgotten", x)
	way("quiet arknas.help=password")
	first := shown
	way("quiet arknas.help=password") // the service was started again
	m := regexp.MustCompile(`is  (\S{5}-\S{5})`).FindStringSubmatch(shown)
	if m == nil || first != shown {
		t.Fatal(first, shown)
	}
	var me manage.Me
	if w.browser().do("GET", "/auth", nil, &me); !me.Forgotten {
		t.Error(me)
	}
	w.browser().wants(403, "forbidden", "POST", "/auth/forgotten", x)
	x.Code = strings.ToLower(m[1])
	x.Name = "vera"
	w.browser().wants(400, "invalid", "POST", "/auth/forgotten", x)
	x.Name, x.Password = "anna", "short"
	w.browser().wants(409, "refused", "POST", "/auth/forgotten", x)
	x.Password = "quite a new one"
	b := w.browser()
	if s, c := b.do("POST", "/auth/forgotten", x, &me); s != 200 || me.User != "anna" || me.Role != "admin" {
		t.Fatal(s, c, me)
	}
	b.wants(200, "", "GET", "/system", nil)
	old.wants(401, "sign-in", "GET", "/system", nil)
	if shown != "" {
		t.Error("the code is still on the screen")
	}
	w.browser().wants(409, "refused", "POST", "/auth/forgotten", x)
	way("quiet arknas.help=password") // it stays used, until the next start
	w.browser().wants(409, "refused", "POST", "/auth/forgotten", x)
	dir, now = t.TempDir(), now.Add(-2*time.Hour)
	way("arknas.help=password")
	if w.m.Way.Open(time.Now()) {
		t.Error("the code is too old")
	}
	if w.m.WayTick(time.Now()); shown != "" {
		t.Error(shown)
	}
}

func (w *world) sign(name, role string) *browser {
	w.t.Helper()
	must(w.t, w.people.Set(name, users.Change{Role: role, Password: "password of " + name}))
	b := w.browser()
	if s, c := b.do("POST", "/auth/login", manage.Login{Name: name, Password: "password of " + name}, nil); s != 200 {
		w.t.Fatal(s, c)
	}
	return b
}

// Every route is tried with no login, with too few rights, and with the right ones.
func TestAbout(t *testing.T) {
	w := begin(t)
	admin, viewer := w.sign("anna", "admin"), w.sign("vera", "viewer")
	var tok manage.NewToken
	admin.do("POST", "/auth/tokens", manage.TokenWish{Password: "password of anna", Name: "x", Can: []string{"system:read"}, Days: 7}, &tok)
	key := w.browser()
	key.h = map[string]string{"Authorization": "Bearer " + tok.Text}
	for b, want := range map[*browser]string{admin: "EX-1", viewer: "", key: ""} {
		var x about.Info
		if s, c := b.do("GET", "/system/about", nil, &x); s != 200 || x.Board.Model != "B1" || x.Board.Serial != want {
			t.Error(s, c, x.Board, want)
		}
	}
}

func TestRights(t *testing.T) {
	w := begin(t)
	admin, viewer, stranger := w.sign("anna", "admin"), w.sign("vera", "viewer"), w.browser()
	var tok manage.NewToken
	token := func(can ...string) *browser {
		if s, c := admin.do("POST", "/auth/tokens", manage.TokenWish{Password: "password of anna", Name: "x", Can: can, Days: 7}, &tok); s != 200 {
			t.Fatal(s, c)
		}
		b := w.browser()
		b.h = map[string]string{"Authorization": "Bearer " + tok.Text}
		return b
	}
	var all, none []string
	for _, g := range access.Groups {
		if g != "users" {
			all = append(all, g+":change")
		}
	}
	none = []string{"vms:read"}
	every, little, other := token(append(all, "users:read")...), token(none...), token("storage:read")
	open := map[string]bool{"GET /auth": true, "POST /auth/setup": true, "POST /auth/forgotten": true, "POST /auth/login": true, "POST /network/keep": true, "GET /auth/look": true, "GET /home": true, "GET /home/icon/{name}": true, "GET /home/background": true, "GET /home/widgets": true}
	own := func(p string) bool {
		return strings.HasPrefix(p, "/auth") || p == "/logs" || p == "/logs/parts" || p == "/logs/view" || p == "/folders" || p == "/plan"
	}
	fill := strings.NewReplacer("{id}", "x", "{name}", "x", "{slot}", "x", "{drive}", "x", "{user}", "x", "{token}", "abc")
	n := 0
	try := func(method, p string) {
		n++
		path := fill.Replace(p)
		if open[method+" "+p] {
			return
		}
		w.seen()
		stranger.wants(401, "sign-in", method, path, nil)
		if strings.HasPrefix(p, "/vms") {
			other.wants(403, "forbidden", method, path, nil)
		} else {
			little.wants(403, "forbidden", method, path, nil)
		}
		bad := *admin
		bad.h = map[string]string{"Sec-Fetch-Site": "cross-site"}
		bad.wants(403, "forbidden", method, path, nil)
		bad.h = map[string]string{"Origin": "https://elsewhere.example"}
		if method != "GET" {
			bad.wants(403, "forbidden", method, path, nil)
		}
		change := method != "GET" || p == "/assistant" || p == "/system/config" || p == "/logs/runs" || strings.Contains(p, "header") || strings.Contains(p, "diagnostics") || p == "/docker/stacks/{name}" || p == "/vms/machines/{id}" || p == "/vms/files" || p == "/vms/image" || strings.HasPrefix(p, "/vms/drivers/") || strings.HasSuffix(p, "/screen") || strings.HasSuffix(p, "/outside") || p == "/network/wifi" || strings.HasPrefix(p, "/terminals") || p == "/home/all" || p == "/system/report" || strings.HasPrefix(p, "/takeover") || strings.HasPrefix(p, "/scripts") || strings.HasPrefix(p, "/python") || p == "/network/smb-extra" || p == "/docker/store/{id}" || p == "/docker/gone" || p == "/docker/compose/folder" || p == "/docker/stacks/{name}/versions" || p == "/docker/stacks/{name}/said" || strings.HasPrefix(p, "/files") || strings.HasPrefix(p, "/backup") && p != "/backup/shares" // its file may have passwords
		if change && !own(p) || p == "/folders" && method == "POST" {
			viewer.wants(403, "forbidden", method, path, nil)
		}
		if own(p) || strings.HasPrefix(p, "/users") && change || strings.HasSuffix(p, "/import") || strings.HasPrefix(p, "/takeover") || strings.HasPrefix(p, "/scripts") || strings.HasPrefix(p, "/python") || (strings.HasPrefix(p, "/vpn") || p == "/firewall" || strings.HasPrefix(p, "/tailscale") || strings.HasPrefix(p, "/ssh")) && change || strings.HasPrefix(p, "/terminals") || strings.HasSuffix(p, "/terminal") || method == "PUT" && (p == "/system/certificate" || p == "/network/smb-extra" || p == "/vms/text") || p == "/system/backup" || p == "/system/restore" || strings.HasPrefix(p, "/backup/drives/") || p == "/backup/places/{id}/key" || p == "/backup/jobs/{id}/file" || p == "/assistant" || p == "/system/config" || strings.HasPrefix(p, "/system/config/") {
			every.wants(403, "forbidden", method, path, nil)
		}
		if q := w.seen(); len(q) > 0 {
			t.Errorf("%s %s: reached the storage daemon without a right", method, p)
		}
		if p == "/plugin" || strings.HasPrefix(p, "/plugin/") { // these are only for plugins, and come through their own sockets
			admin.wants(403, "forbidden", method, path, nil)
			return
		}
		if p == "/auth/logout" || strings.HasPrefix(p, "/system/") {
			return
		}
		if s, c := admin.do(method, path, nil, nil); s == 401 || s == 403 {
			t.Errorf("%s %s: the administrator gets %d %s", method, p, s, c)
		}
		if !change && !own(p) {
			if s, c := viewer.do(method, path, nil, nil); s == 401 || s == 403 {
				t.Errorf("%s %s: the viewer gets %d %s", method, p, s, c)
			}
		}
	}
	for _, r := range manage.Routes {
		try(r.Method, r.Path)
	}
	kept := []string{"GET /place", "GET /openapi.json", "GET /upkeep", "POST /unlock/try"} // only for the manager
	for _, r := range api.Routes {
		if p := r.Method + " " + r.Path; !slices.Contains(kept, p) {
			if strings.HasSuffix(r.Path, "events") {
				continue // it never ends
			}
			try(r.Method, r.Path)
		}
	}
	if n < 50 {
		t.Error(n)
	}
	admin.wants(404, "unknown", "GET", "/place?path=/mnt", nil) // isn't for outside
	every.wants(200, "", "GET", "/array", nil)
	for _, q := range w.seen() {
		for _, h := range []string{"Cookie", "Authorization", manage.ClientHeader} {
			if q.Header.Get(h) != "" {
				t.Errorf("the storage daemon gets %s", h)
			}
		}
	}
}

func TestSessions(t *testing.T) {
	w := begin(t)
	a, b := w.sign("anna", "admin"), w.sign("vera", "viewer")
	// Pretending to be the server itself, or another computer, changes nothing.
	s := w.browser()
	for _, h := range []string{"X-Arknas-Client", "x-arknas-client", "X-ArkNAS-Host"} {
		s.h[h] = ""
	}
	s.wants(401, "sign-in", "GET", "/system", nil)
	a.wants(403, "forbidden", "PUT", "/auth/password", manage.NewPassword{Old: "wrong", New: "a new password"})
	a.wants(200, "", "PUT", "/auth/password", manage.NewPassword{Old: "password of anna", New: "a new password"})
	a.wants(200, "", "GET", "/system", nil) // the own session goes on
	type person struct {
		api.Person
		Own string `json:"own_password"`
	}
	a.wants(403, "password", "PUT", "/users/vera", api.Person{Password: "another password"}) // without the own password
	b.wants(200, "", "GET", "/system", nil)
	a.wants(200, "", "PUT", "/users/vera", person{api.Person{Password: "another password"}, "a new password"})
	b.wants(401, "sign-in", "GET", "/system", nil)
	a.wants(200, "", "PUT", "/users/anna", person{api.Person{Password: "and one more password"}, "a new password"})
	a.wants(200, "", "GET", "/system", nil)
	a.wants(409, "refused", "DELETE", "/users/anna", nil)
	a.wants(200, "", "DELETE", "/users/vera", nil)
	a.wants(409, "refused", "POST", "/array/plans", api.Ask{Command: "array stop"})
	a.wants(202, "", "POST", "/array/plans/abc", nil)
	a.wants(202, "", "POST", "/system/restart", nil)
	if w.host.did != "reboot" {
		t.Error(w.host.did)
	}
	a.wants(400, "invalid", "PUT", "/system/name", manage.ServerName{Name: "a b"})
	a.wants(200, "", "PUT", "/system/name", manage.ServerName{Name: "Attic"})
	a.wants(200, "", "POST", "/auth/logout", nil)
	a.wants(401, "sign-in", "GET", "/system", nil)
}

func TestPages(t *testing.T) {
	w := begin(t)
	b := w.browser()
	get := func(u string) (*http.Response, string) {
		r, err := b.Get(u)
		must(t, err)
		defer r.Body.Close()
		x, _ := io.ReadAll(r.Body)
		return r, string(x)
	}
	for p, want := range map[string]string{"/": "the page", "/shares/Films": "the page", "/docker/apps/web.1": "the page", "/lasting/none.js": "404 page not found\n", "/shares/Films%20%26%20more%2020.5": "the page", "/favicon.ico": "404 page not found\n", "/lasting/a.js": "x", "/../../etc/passwd": "invalid URL path\n"} {
		r, s := get(w.url + p)
		if s != want || !strings.Contains(r.Header.Get("Content-Security-Policy"), "frame-ancestors 'none'") {
			t.Errorf("%s: %q", p, s)
		}
	}
	if r, _ := get(w.url + "/missing.js"); r.StatusCode != 404 {
		t.Error(r.Status)
	}
	if r, _ := get(w.url + "/certificate"); r.Header.Get("Content-Type") != "text/html; charset=utf-8" {
		t.Error("the key can be had from outside")
	}
	if _, s := get(w.url + "/api/../certificate"); strings.Contains(s, "PRIVATE") {
		t.Error("the key can be had from outside")
	}
	b.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if r, _ := get(w.plain + "/shares?x=1"); r.StatusCode != 307 || r.Header.Get("Location") != w.url+"/shares?x=1" {
		t.Error(r.Status, r.Header)
	}
	c, err := tls.Dial("tcp", strings.TrimPrefix(w.url, "https://"), &tls.Config{InsecureSkipVerify: true, ServerName: "tower"})
	must(t, err)
	x := c.ConnectionState().PeerCertificates[0]
	if x.VerifyHostname("tower.local") != nil || x.NotAfter.Sub(x.NotBefore) > 825*24*time.Hour {
		t.Error(x.DNSNames, x.NotAfter)
	}
}

// Descriptions of both services have to fit together.
func TestDescription(t *testing.T) {
	b, err := json.Marshal(manage.OpenAPI())
	must(t, err)
	for _, s := range []string{`"/auth/login"`, `"/array"`, `"/shares/{name}"`, `"bearer"`} {
		if !bytes.Contains(b, []byte(s)) {
			t.Errorf("%s is missing", s)
		}
	}
	if bytes.Contains(b, []byte(`"/place"`)) {
		t.Error("/place is only for the server itself")
	}
}

func TestSettings(t *testing.T) {
	w := begin(t)
	b := w.sign("anna", "admin")
	var x manage.Machine
	// What isn't given stays, also in the settings of messages.
	var told notify.Settings
	if s, c := b.do("PUT", "/notices/settings", map[string]any{"ways": []any{map[string]any{"name": "a", "kind": "bark", "on": true, "takes": []string{"report"}, "secret": "k"}}}, &told); s != 200 || !told.Over || len(told.PopUps.Takes) != 2 {
		t.Error(s, c, told)
	}
	if s, c := b.do("PUT", "/notices/settings", map[string]any{"pop_ups": map[string]any{"takes": []string{}, "place": "top-left", "seconds": 4}, "report": map[string]any{"every": "weekly"}}, &told); s != 200 || len(told.Ways) != 1 || !told.Ways[0].Has || told.Ways[0].Takes[0] != "report" || len(told.PopUps.Takes) != 0 || told.Report.At != "08:00" {
		t.Error(s, c, told)
	}
	if s, c := b.do("PUT", "/notices/settings", map[string]any{"ways": []any{map[string]any{"name": "a", "kind": "bark", "on": true, "takes": []string{"all"}}}}, nil); s != 409 && s != 400 {
		t.Error(s, c)
	}
	if s, c := b.do("PUT", "/system/clock", map[string]any{"time": "2027-01-01T00:00:00Z"}, nil); s != 409 {
		t.Error("the clock was set although servers set it", s, c)
	}
	if s, c := b.do("PUT", "/system/settings", map[string]any{"clock_by_hand": true}, nil); s != 200 {
		t.Error(s, c)
	}
	var now clock.Seen
	if s, c := b.do("PUT", "/system/clock", map[string]any{"time": "2027-01-01T00:00:00Z"}, &now); s != 200 || !now.Hand {
		t.Error(s, c, now)
	}
	if s, _ := b.do("PUT", "/system/clock", map[string]any{"time": "1970-01-01T00:00:00Z"}, nil); s != 400 {
		t.Error("1970 was taken", s)
	}
	if s, c := b.do("PUT", "/system/settings", map[string]any{"https": true, "https_port": 8443, "idle_minutes": 30, "time_zone": "Europe/Berlin"}, &x); s != 200 || !x.Secure || x.HTTPS != 8443 || x.HTTP != 80 || x.Zone != "Europe/Berlin" {
		t.Fatal(s, c, x)
	}
	if w.host.set.HTTPS != 8443 || w.m.Keeper.Idle != 30*time.Minute {
		t.Error("it isn't in effect")
	}
	if b.do("GET", "/system/settings", nil, &x); x.Idle != 30 {
		t.Error("it wasn't kept")
	}
	// The new port has to be confirmed there, by somebody who isn't signed in at it yet.
	var seen manage.Machine
	if b.do("GET", "/system/settings", nil, &seen); seen.Trial != nil || seen.HTTPS != 8443 {
		t.Error("everybody gets the key")
	}
	if s, _ := b.do("PUT", "/system/settings", map[string]any{"https_port": 9443}, nil); s != 409 {
		t.Error("a second change before the first one is confirmed", s)
	}
	if back, err := w.m.TickPorts(time.Now()); back || err != nil {
		t.Error("it's undone too early", err)
	}
	if back, err := w.m.TickPorts(time.Now().Add(3 * time.Minute)); !back || err != nil || w.host.set.HTTPS != 443 || w.host.set.Secure {
		t.Error("it isn't undone", back, err, w.host.set.HTTPS)
	}
	b.do("PUT", "/system/settings", map[string]any{"https": true, "https_port": 8443}, &x)
	if x.Trial == nil {
		t.Fatal("there is no key")
	}
	if s, c := w.browser().do("POST", "/network/keep", manage.Confirm{Key: x.Trial.Key}, nil); s != 200 {
		t.Error(s, c)
	}
	if back, _ := w.m.TickPorts(time.Now().Add(time.Hour)); back {
		t.Error("a confirmed one is undone")
	}
	for _, bad := range []map[string]any{{"https_port": 445}, {"https_port": 0}, {"https_port": 80}, {"http_port": 70000}, {"http_port": 8000}, {"idle_minutes": 1}, {"time_zone": "../../etc/passwd"}, {"time_zone": "Mars/Base"}, {"time_zone": "Europe"}, {"time_servers": []string{"a b"}}, {"time_servers": []string{"x\nNTP=y"}}} {
		if s, _ := b.do("PUT", "/system/settings", bad, nil); s < 400 {
			t.Error("accepted:", bad)
		}
	}
	var z []string
	if s, _ := b.do("GET", "/system/zones", nil, &z); s != 200 || len(z) < 100 {
		t.Skip("no list of time zones here")
	}
}

func TestCertificate(t *testing.T) {
	w := begin(t)
	b := w.sign("anna", "admin")
	var x manage.CertSeen
	if s, c := b.do("GET", "/system/certificate", nil, &x); s != 200 || x.Own || x.Fingerprint == "" {
		t.Fatal(s, c)
	}
	other := manage.Certificate{Dir: t.TempDir(), Persist: func() error { return nil }}
	p, err := other.Get("nas", time.Now())
	must(t, err)
	if s, c := b.do("PUT", "/system/certificate", p, &x); s != 200 || !x.Own || x.Names[0] != "nas" {
		t.Fatal(s, c, x)
	}
	q, _ := other.Get("another", time.Now())
	if s, _ := b.do("PUT", "/system/certificate", manage.Pair{Cert: p.Cert, Key: q.Key}, nil); s != 422 && s != 400 {
		t.Error("a key that doesn't fit was accepted", s)
	}
	if b.do("PUT", "/system/certificate", manage.Pair{}, &x); x.Own {
		t.Error("the server's own isn't back")
	}
}

func TestBackup(t *testing.T) {
	w := begin(t)
	b := w.sign("anna", "admin")
	dir := w.m.Config
	put := func(n, s string) {
		must(t, os.MkdirAll(filepath.Dir(filepath.Join(dir, n)), 0o755))
		must(t, os.WriteFile(filepath.Join(dir, n), []byte(s), 0o600))
	}
	put("machine-id", "abc")
	put("shares/films.toml", "then")
	put("array/array.dat", "then")
	put("array/reports/long", "not needed")
	get := func(x manage.BackupWish) []byte {
		j, _ := json.Marshal(x)
		q, _ := http.NewRequest("POST", w.url+"/api/v1/system/backup", bytes.NewReader(j))
		q.Header.Set("Sec-Fetch-Site", "same-origin")
		r, err := b.Do(q)
		must(t, err)
		defer r.Body.Close()
		o, _ := io.ReadAll(r.Body)
		if r.StatusCode != 200 {
			return nil
		}
		return o
	}
	if get(manage.BackupWish{Password: "wrong"}) != nil {
		t.Fatal("a backup without the password")
	}
	plain, crypt := get(manage.BackupWish{Password: "password of anna"}), get(manage.BackupWish{Password: "password of anna", Passphrase: "secret words"})
	if len(plain) == 0 || len(crypt) == 0 {
		t.Fatal("no backup")
	}
	ask := func(x manage.Restoring) (manage.Restored, int, string) {
		x.Password = "password of anna"
		var o manage.Restored
		s, c := b.do("POST", "/system/restore", x, &o)
		return o, s, c
	}
	if _, _, c := ask(manage.Restoring{Backup: crypt}); c != "passphrase" {
		t.Error("an encrypted one without its passphrase:", c)
	}
	if _, _, c := ask(manage.Restoring{Backup: crypt, Passphrase: "other"}); c != "passphrase" {
		t.Error("with a wrong one:", c)
	}
	cut := slices.Clone(crypt)
	cut[len(cut)-30] ^= 1
	if _, _, c := ask(manage.Restoring{Backup: cut, Passphrase: "secret words"}); c != "passphrase" {
		t.Error("a damaged one:", c)
	}
	if _, s, _ := ask(manage.Restoring{Backup: []byte("something")}); s < 400 {
		t.Error("something else was accepted")
	}
	w.m.Version = "1.2.2"
	if _, _, c := ask(manage.Restoring{Backup: plain}); c != "refused" {
		t.Error("a newer one was accepted:", c)
	}
	w.m.Version = "1.10.0"
	put("shares/films.toml", "now")
	put("array/array.dat", "now")
	if o, s, _ := ask(manage.Restoring{Backup: crypt, Passphrase: "secret words"}); s != 200 || o.Server != "tower" || len(o.Steps) != 4 || w.host.did != "" {
		t.Fatal("it isn't explained:", o, s)
	}
	after := func(x manage.Restoring) string {
		t.Helper()
		x.Take = true
		w.host.did = ""
		if _, s, c := ask(x); s != 200 || w.host.did != "reboot" {
			t.Fatal(s, c, w.host.did)
		}
		whole, err := settings.Pack(dir)
		must(t, err)
		next := filepath.Join(t.TempDir(), "etc")
		must(t, errors.Join(os.Mkdir(next, 0o755), settings.Unpack(whole, next)))
		if did, err := settings.Swap(next); !did || err != nil {
			t.Fatal(did, err)
		}
		return next
	}
	read := func(d, n string) string { b, _ := os.ReadFile(filepath.Join(d, n)); return string(b) }
	d := after(manage.Restoring{Backup: crypt, Passphrase: "secret words"})
	if read(d, "shares/films.toml") != "then" || read(d, "array/array.dat") != "now" || read(d, "array/reports/long") == "" || read(d, "restored") != "" {
		t.Error("with an array:", read(d, "shares/films.toml"), read(d, "array/array.dat"))
	}
	must(t, os.RemoveAll(filepath.Join(dir, "array")))
	d = after(manage.Restoring{Backup: plain})
	if read(d, "array/array.dat") != "then" || read(d, "array/reports/long") != "" || read(d, "restored") == "" {
		t.Error("on a new stick:", read(d, "array/array.dat"), read(d, "restored"))
	}
}

type noWall struct{}

func (noWall) Apply(string) error                        { return nil }
func (noWall) There() bool                               { return true }
func (noWall) Paused() bool                              { return false }
func (noWall) Resume()                                   {}
func (noWall) World() ([]netip.Prefix, []string, string) { return nil, nil, "" }

type noTail struct{}

func (noTail) Here() bool                     { return true }
func (noTail) Start(tailnet.Needs) error      { return nil }
func (noTail) Lock() ([]byte, error)          { return nil, nil }
func (noTail) Tell([]string) error            { return nil }
func (noTail) Receive(string) error           { return nil }
func (noTail) Ping(string) string             { return "" }
func (noTail) Forget() error                  { return nil }
func (noTail) Stop() error                    { return nil }
func (noTail) Running() (bool, tailnet.Needs) { return false, tailnet.Needs{} }
func (noTail) Status() ([]byte, error)        { return []byte("{}"), nil }
func (noTail) Up([]string) error              { return nil }
func (noTail) SignOut() error                 { return nil }
func (noTail) Home() []netip.Prefix           { return nil }
func (noTail) State() string                  { return "" }
func (noTail) Forward(bool) error             { return nil }

type noExtra struct{}

func (noExtra) Kernel() string                    { return "test" }
func (noExtra) Cards() []string                   { return nil }
func (noExtra) Open(bundle.Package, string) error { return nil }
func (noExtra) Close(bundle.Package) error        { return nil }
func (noExtra) Place() (string, error)            { return "", errors.New("storage is closed") }
