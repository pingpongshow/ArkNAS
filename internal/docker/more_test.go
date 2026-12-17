package docker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"arrayinspect/internal/task"
)

func TestLine(t *testing.T) {
	a, notes, err := FromLine(`$ docker run -dit --name=films \
  -p 8096:8096/tcp -p 1900:1900/udp -p 127.0.0.1:99:99 \
  -e TZ=Europe/Berlin -e "GREETING=two words" --env DB_PASSWORD=hush \
  -v $(pwd)/config:/config -v /mnt/user/films:/films:ro \
  --mount type=bind,source=/mnt/user/more,target=/more,readonly \
  --device /dev/dri --restart unless-stopped --memory 2g --pids-limit=500 \
  --cap-add NET_ADMIN --shm-size=64m --nonsense=1 \
  jellyfin/jellyfin:10 --flag 'a b'`, Data)
	if err != nil {
		t.Fatal(err)
	}
	if a.Name != "films" || a.Image != "jellyfin/jellyfin:10" || a.Restart != "always" || a.Memory != 2048 || a.Pids != 500 || len(a.Folders) != 3 || len(a.Devices) != 1 {
		t.Errorf("%+v", a)
	}
	if a.Folders[0].Outside != "/mnt/user/appdata/films/config" || !a.Folders[1].ReadOnly || !a.Folders[2].ReadOnly {
		t.Errorf("%+v", a.Folders)
	}
	if a.Options != "--cap-add=NET_ADMIN --shm-size=64m" || len(a.Ports) != 3 || !a.Ports[2].Local || a.Command != "--flag 'a b'" {
		t.Errorf("%s | %s", a.Options, a.Command)
	}
	if !a.Vars[2].Secret || a.Vars[1].Value != "two words" {
		t.Errorf("%+v", a.Vars)
	}
	if s := strings.Join(notes, "\n"); !strings.Contains(s, "$(pwd)/config") || !strings.Contains(s, "--nonsense=1") {
		t.Error(s)
	}
	// What is written out means the same again.
	b, _, err := FromLine(a.Line(), Data)
	if err != nil {
		t.Fatal(err)
	}
	x, _ := a.spec()
	y, _ := b.spec()
	if !reflect.DeepEqual(x, y) {
		t.Errorf("%s\n%+v\n%+v", a.Line(), x, y)
	}
	f, err := a.File()
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"  films:\n", "image: jellyfin/jellyfin:10", `- "8096:8096"`, `- "1900:1900/udp"`, "127.0.0.1:99:99", "/mnt/user/films:/films:ro", "pids_limit: 500", "- NET_ADMIN", "restart: unless-stopped", "/dev/dri:/dev/dri", `"GREETING=two words"`} {
		if !strings.Contains(f, w) {
			t.Errorf("%q isn't in\n%s", w, f)
		}
	}
	for _, l := range []string{"", "docker ps", "docker run", "docker run -p", "docker run -d --name x", "docker run 'x"} {
		if _, _, err := FromLine(l, Data); err == nil {
			t.Errorf("%q was taken", l)
		}
	}
	c := New("x")
	c.Image, c.Command = "a/b", "$(reboot); 'it''s'"
	if l := c.Line(); !strings.Contains(l, "'$(reboot);'") {
		t.Error("a shell would run this:", l)
	}
	c.Network, c.Links = "home", []Link{{Network: "db"}}
	if f, err := c.File(); err != nil || !strings.Contains(f, "networks:\n  home:\n    external: true\n  db:") {
		t.Error(f, err)
	}
}

func TestMACAndPids(t *testing.T) {
	for m, ok := range map[string]bool{"": true, "02:42:AC:11:00:02": true, "02-42-ac-11-00-02": true, "01:00:00:00:00:01": false, "x": false, "02:42:ac:11:00:02:03:04": false} {
		a := app("xx")
		a.MAC = m
		a.clean()
		if err := a.Valid(); (err == nil) != ok {
			t.Error(m, err)
		}
	}
	a := app("xx")
	a.MAC, a.Network = "02:42:ac:11:00:02", "host"
	if a.Valid() == nil {
		t.Error("the server's own network has no such address")
	}
	a = app("xx")
	v := a.Version()
	a.Needs, a.From, a.Recipe, a.Vars = "a lot", "arknas/xx", "1", nil
	if a.Version() != v {
		t.Error("it would be made anew")
	}
	if a.Pids = 5; a.Valid() == nil {
		t.Error("nothing runs with five")
	}
}

func TestLimits(t *testing.T) {
	m, d := start(t)
	tick(t, m)
	one, own := app("one"), app("own")
	own.Pids = -1
	for _, a := range []App{one, own} {
		x, err := m.SetApp("", a, "")
		m.done(t, x, err)
	}
	most := func(n string) int64 {
		d.mu.Lock()
		defer d.mu.Unlock()
		for _, b := range d.boxes {
			if b.Name == n && b.Pids != nil {
				return *b.Pids
			}
		}
		return 0
	}
	if most("one") != 0 { // these settings say nothing
		t.Error(most("one"))
	}
	s := m.Settings()
	s.Pids = 300
	if err := m.SetSettings(s); err != nil || most("one") != 300 || most("own") != -1 {
		t.Error(err, most("one"), most("own"))
	}
	two := app("two")
	x, err := m.SetApp("", two, "")
	m.done(t, x, err)
	if most("two") != 300 {
		t.Error(most("two"))
	}
	if d.run != 1 {
		t.Error("Docker was restarted")
	}
}

func TestLans(t *testing.T) {
	m, d := start(t)
	d.lans = []Lan{{Name: "br0", Address: "192.168.1.10/24", Gateway: "192.168.1.1", Near: []string{"192.168.1.230"}}, {Name: "wlan0", Address: "10.0.4.5/22", Gateway: "10.0.4.1", Air: true}, {Name: "eth7", Address: "10.0.0.1/30"}}
	o := m.Offers()
	if len(o) != 2 || o[0].Network.Range != "192.168.1.208/28" || o[0].Network.Name != "home-br0" || o[0].Network.Driver != "macvlan" || o[1].Network.Driver != "ipvlan" || o[1].Network.Subnet != "10.0.4.0/22" {
		t.Fatalf("%+v", o)
	}
	s := m.Settings()
	s.Networks, s.Reach = []Network{o[0].Network}, true
	if err := m.SetSettings(s); err != nil {
		t.Fatal(err)
	}
	if !m.Offers()[0].Have {
		t.Error("it's offered again")
	}
	tick(t, m)
	x, err := m.SetApp("", app("one"), "")
	m.done(t, x, err)
	tick(t, m)
	x, err = m.SetApp("", app("two"), "")
	m.done(t, x, err)
	for _, b := range d.boxes {
		b.Nets = map[string]string{"home-br0": "192.168.1.209"}
	}
	tick(t, m)
	if len(d.ways) != 1 || d.ways[0].Parent != "br0" || !slices.Equal(d.ways[0].To, []string{"192.168.1.209"}) {
		t.Errorf("%+v", d.ways)
	}
	s.Reach = false
	if err := m.SetSettings(s); err != nil {
		t.Fatal(err)
	}
	tick(t, m)
	if len(d.ways) != 0 {
		t.Error("the way is still there")
	}
}

func TestNetworks(t *testing.T) {
	m, d := start(t)
	tick(t, m)
	d.nets = []Net{{Name: "web_default", Driver: "bridge", Labels: map[string]string{project: "web"}}, {Name: "bridge", Driver: "bridge"}, {Name: "old", Driver: "bridge"}}
	l, err := m.Networks(t.Context())
	if err != nil || len(l) != 3 || l[0].Kind != "usual" || l[1].Kind != "compose" || l[1].Stack != "web" || l[2].Kind != "other" {
		t.Errorf("%+v %v", l, err)
	}
	if m.DropNetwork(t.Context(), "bridge") == nil || m.DropNetwork(t.Context(), "nothing") == nil {
		t.Error("it was removed")
	}
}

func TestHushed(t *testing.T) {
	in := "services:\n  db:\n    environment:\n      POSTGRES_PASSWORD: hush1\n      POSTGRES_USER: anna\n      - DB_PASS=hush2\n      - \"API_KEY=hush3\"\n      SECRET: ${GIVEN}\n      URL: postgres://anna:hush4@db/x\n"
	out := hushed(in, true)
	if strings.Contains(out, "hush") || !strings.Contains(out, "POSTGRES_USER: anna") || !strings.Contains(out, "${GIVEN}") || !strings.Contains(out, `- "API_KEY=${API_KEY}"`) {
		t.Error(out)
	}
	if e := hushed("PORT=80\nADMIN_TOKEN=hush\nKEY='hush'", false); e != "PORT=80\nADMIN_TOKEN=\nKEY=" {
		t.Error(e)
	}
	if l := wipe("--env=DB_PASSWORD=hush --cap-add=X --requirepass=hush"); l != "--env=DB_PASSWORD= --cap-add=X --requirepass=" {
		t.Error(l)
	}
}

func TestRemoved(t *testing.T) {
	m, _ := start(t)
	tick(t, m)
	a := app("one")
	a.Vars = []Variable{{Name: "PASSWORD", Value: "hush"}, {Name: "COLOR", Value: "red"}}
	x, err := m.SetApp("", a, "")
	m.done(t, x, err)
	if _, err := m.Do(t.Context(), "one", "remove", ""); err != nil {
		t.Fatal(err)
	}
	n := &Manager{Dir: m.Dir, Run: t.TempDir(), Persist: m.Persist, Host: m.Host, Engine: m.Engine, Tasks: m.Tasks}
	n.Load()
	for _, m := range []*Manager{m, n} {
		g := m.Removed()
		if len(g) != 1 || g[0].App.Vars[0].Value != "" || g[0].App.Vars[1].Value != "red" || g[0].App.Folders[0].Outside != "/mnt/cache/one" {
			t.Fatalf("%+v", g)
		}
	}
	x, err = m.SetApp("", app("one"), "")
	m.done(t, x, err)
	if len(m.Removed()) != 0 {
		t.Error("it's there again")
	}
	if err := m.Settle("one", false, "arknas/one", "abc"); err != nil {
		t.Error(err)
	}
	if a, _ := m.App("one"); a.Recipe != "abc" {
		t.Error(a)
	}
}

func TestAsks(t *testing.T) {
	x := Stack{Compose: "services:\n  a:\n    image: x:${TAG:-latest}\n    environment:\n      A: $NAME\n      B: ${DB_PASSWORD:?must}\n      C: $$NOT\n      # ${NEITHER}\n", Env: "NAME=anna\nTAG=\n"}
	l := asks(x)
	want := []LookValue{{Name: "TAG", Usual: "latest"}, {Name: "NAME", Given: true}, {Name: "DB_PASSWORD", Must: true, Secret: true}}
	if !slices.Equal(l, want) {
		t.Errorf("%+v", l)
	}
}

func TestMistake(t *testing.T) {
	x := Stack{Compose: "name: x\nservices:\n  # one\n  web:\n    image: a\n    port:\n    - 80\n    volumes:\n      - a:/b\n      - c:/d\n  db:\n    image: b\n"}
	for text, want := range map[string]Mistake{
		"yaml: line 4: did not find expected key":                                        {"compose", 4, "did not find expected key"},
		"parsing /x/y/compose.yaml: yaml: line 7: mapping values are not allowed":        {"compose", 7, "mapping values are not allowed"},
		"validating compose.yaml: services.web Additional property port is not allowed":  {"compose", 6, "“port” isn't known here"},
		"validating compose.yaml: services.web additional properties 'port' not allowed": {"compose", 4, "services.web additional properties 'port' not allowed"},
		"services.web.volumes.1 must be a string":                                        {"compose", 10, "services.web.volumes.1 must be a string"},
		"services.db.image must be a string":                                             {"compose", 12, "services.db.image must be a string"},
		"something else":                                                                 {"compose", 0, "something else"},
	} {
		if m := mistake(text, x); m != want {
			t.Errorf("%s: %+v", text, m)
		}
	}
}

const config = `{"services":{
 "web":{"image":"a/web","ports":[{"target":80,"published":"8080","protocol":"tcp"}],"volumes":[{"type":"bind","source":"%s/data","target":"/data"},{"type":"bind","source":"/mnt/user/x","target":"/x"}],"networks":{"default":null,"front":null}},
 "db":{"image":"a/db","pids_limit":100,"volumes":[{"type":"volume","source":"db","target":"/db"}],"networks":{"default":null}}},
 "networks":{"default":{"name":"web_default"},"front":{"name":"front","external":true}}}`

func TestStackLook(t *testing.T) {
	m, d := start(t)
	tick(t, m)
	d.compose = func(dir string, args ...string) (string, error) { return fmt.Sprintf(config, dir), nil }
	v, err := m.StackLook(t.Context(), Looking{Stack: Stack{Compose: "name: web\nservices:\n  web: {}\n"}}, map[string]string{"tcp 8080": "films", "tcp 8081": "x"})
	if err != nil || len(v.Problems) > 0 || v.Name != "web" || len(v.Boxes) != 2 {
		t.Fatalf("%+v %v", v, err)
	}
	w := v.Boxes[1]
	if w.Ports[0].By != "films" || w.Ports[0].Free != 8082 {
		t.Errorf("%+v", w.Ports)
	}
	if w.Folders[0].Outside != "./data" || w.Folders[0].Instead != "/mnt/user/appdata/web/data" || !w.Folders[1].Missing {
		t.Errorf("%+v", w.Folders)
	}
	if len(v.Networks) != 2 || !v.Networks[1].Missing {
		t.Errorf("%+v", v.Networks)
	}
	d.compose = func(string, ...string) (string, error) { return "", errors.New("yaml: line 2: oh") }
	if v, _ = m.StackLook(t.Context(), Looking{Stack: Stack{Compose: "x\ny\n"}}, nil); len(v.Problems) != 1 || v.Problems[0].Line != 2 {
		t.Errorf("%+v", v)
	}
	if fs, _ := os.ReadDir(m.Run); slices.ContainsFunc(fs, func(f os.DirEntry) bool { return strings.HasPrefix(f.Name(), "look") }) {
		t.Error("files are left")
	}
}

func TestStackVersions(t *testing.T) {
	m, d := start(t)
	tick(t, m)
	s := m.Settings()
	s.Keep = 10
	if err := m.SetSettings(s); err != nil {
		t.Fatal(err)
	}
	plain := `{"services":{"web":{"image":"a/web"}}}`
	d.compose = func(string, ...string) (string, error) { return plain, nil }
	no, yes := false, true
	x := Stack{Name: "web", Compose: "one", Env: "DB_PASSWORD=hush\n", Go: &no}
	if j, err := m.SetStack(t.Context(), x, "anna"); err != nil || j.ID != "" {
		t.Fatal(j, err)
	}
	if v, _ := m.Look(t.Context(), ""); v.Stacks[0].State == "running" {
		t.Error("it was started")
	}
	for i := range 12 {
		x.Compose = fmt.Sprint("version ", i)
		if _, err := m.SetStack(t.Context(), x, "anna"); err != nil {
			t.Fatal(err)
		}
	}
	m.SetStack(t.Context(), x, "anna") // nothing new
	l, err := m.Versions("web")
	if err != nil || len(l) != 10 || l[0].Compose != "version 10" || l[0].By != "anna" {
		t.Errorf("%+v %v", l, err)
	}
	m.Tasks.Handle("docker stack", func(ctx context.Context, x task.Task, s task.Step) error {
		var j StackJob
		json.Unmarshal(x.Args, &j)
		return m.MakeStack(ctx, j, s)
	})
	x.Go = &yes
	j, err := m.SetStack(t.Context(), x, "anna")
	if y := m.done(t, j, err); y.Error != "" {
		t.Fatal(y)
	}
	if s, err := m.Said(t.Context(), "web"); err != nil || s.Lines[len(s.Lines)-1] != "Done." || s.Goes {
		t.Error(s, err)
	}
	// One whose network others have to make isn't started without it.
	plain = `{"services":{"web":{"image":"a/web"}},"networks":{"f":{"name":"front","external":true}}}`
	x.Compose = "other"
	j, err = m.SetStack(t.Context(), x, "")
	if y := m.done(t, j, err); !strings.Contains(y.Error, "the network front isn't there") {
		t.Error(y)
	}
	j, err = m.DoStack("web", "remove", "")
	if y := m.done(t, j, err); y.Error != "" {
		t.Error(y)
	}
	if g := m.Removed(); len(g) != 1 || g[0].Stack.Env != "DB_PASSWORD=\n" {
		t.Errorf("%+v", g)
	}
}

func TestBuild(t *testing.T) {
	m, _ := start(t)
	s := m.Settings()
	s.Build = true
	if err := m.SetSettings(s); err != nil {
		t.Fatal(err)
	}
	for at, ok := range map[string]bool{"/mnt/user/code/x": true, "/mnt/user": false, "/etc": false, "/run/look/x": false, "https://example.com/x.git": false, "git@example.com:x": false} {
		if err := m.makes("web", "web", "/run/look", at, "", nil); (err == nil) != ok {
			t.Error(at, err)
		}
	}
	if m.makes("web", "web", "/run/look", "/mnt/user/code/x", "/etc/shadow", nil) == nil || m.makes("web", "web", "/run/look", "/mnt/user/code/x", "../../y", nil) == nil {
		t.Error("the Dockerfile is elsewhere")
	}
	s.Build = false
	m.SetSettings(s)
	if m.makes("web", "web", "/run/look", "/mnt/user/code/x", "", nil) == nil {
		t.Error("it's switched off")
	}
}

func TestFolder(t *testing.T) {
	m, d := start(t)
	d.files = map[string]string{"/mnt/user/code/My Web/docker-compose.yml": "services: {}", "/mnt/user/code/My Web/.env": "A=b"}
	x, err := m.Folder("/mnt/user/code/My Web/")
	if err != nil || x.Name != "my-web" || x.Env != "A=b" || x.Base != "/mnt/user/code/My Web" {
		t.Errorf("%+v %v", x, err)
	}
	if _, err := m.Folder("/mnt/user/code"); err == nil {
		t.Error("there is none")
	}
}

func TestLookUp(t *testing.T) {
	s := httptest.NewUnstartedServer(nil)
	s.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if q.URL.Path == "/token" {
			if q.URL.Query().Get("scope") != "repository:a/b:pull" {
				t.Error(q.URL)
			}
			fmt.Fprint(w, `{"token":"all"}`)
			return
		}
		if q.Header.Get("Authorization") != "Bearer all" {
			w.Header().Set("WWW-Authenticate", `Bearer realm="`+s.URL+`/token",service="x",scope="repository:a/b:pull"`)
			w.WriteHeader(401)
			return
		}
		switch q.URL.Path {
		case "/v2/a/b/manifests/3":
			fmt.Fprint(w, `{"manifests":[{"digest":"sha256:arm","platform":{"os":"linux","architecture":"arm64"}},{"digest":"sha256:pc","platform":{"os":"linux","architecture":"amd64"}}]}`)
		case "/v2/a/b/manifests/sha256:pc":
			fmt.Fprint(w, `{"config":{"digest":"sha256:cfg"},"layers":[{"size":10},{"size":32}]}`)
		case "/v2/a/b/blobs/sha256:cfg":
			fmt.Fprint(w, `{"config":{"ExposedPorts":{"8080/tcp":{},"53/udp":{}},"Volumes":{"/config":{},"/var/lib/config":{}},"Env":["PATH=/bin","MODE=fast","ADMIN_PASSWORD=x","NODE_VERSION=3"],"Labels":{"org.opencontainers.image.title":"B","org.opencontainers.image.url":"https://example.com"}}}`)
		default:
			w.WriteHeader(404)
		}
	})
	s.StartTLS()
	defer s.Close()
	m, _ := start(t)
	tick(t, m)
	ref := strings.TrimPrefix(s.URL, "https://") + "/a/b"
	f, err := m.LookUp(t.Context(), ref+":3", "", s.Client())
	if err != nil {
		t.Fatal(err)
	}
	if f.Bytes != 42 || f.Here || f.Title != "B" || len(f.Ports) != 2 || f.Ports[0].Protocol != "udp" || len(f.Vars) != 2 || !f.Vars[1].Secret || f.Folders[0].Outside != "/mnt/user/appdata/b/config" || f.Folders[1].Outside != "/mnt/user/appdata/b/var-lib-config" {
		t.Errorf("%+v", f)
	}
	if _, err := m.LookUp(t.Context(), ref+":4", "", s.Client()); err == nil || !strings.Contains(err.Error(), "no such image") {
		t.Error(err)
	}
	if h, r, g := home("jellyfin/jellyfin"); h+r+g != "registry-1.docker.iojellyfin/jellyfinlatest" {
		t.Error(h, r, g)
	}
	if _, r, _ := home("redis:7"); r != "library/redis" {
		t.Error(r)
	}
}

func TestGoneYear(t *testing.T) {
	m, _ := start(t)
	a := app("old")
	m.gone["old"] = Gone{Name: "old", When: time.Now().Add(-2 * year), App: &a}
	if len(m.Removed()) != 0 {
		t.Error("it's kept for too long")
	}
}

func TestGoneKeepsTheNewest(t *testing.T) {
	m, _ := start(t)
	os.MkdirAll(filepath.Join(m.Dir, "gone"), 0o755)
	for i := range keptGone + 5 {
		a := app(fmt.Sprintf("app%03d", i))
		if err := m.bury(Gone{Name: a.Name, App: &a}); err != nil {
			t.Fatal(err)
		}
		m.mu.Lock() // one second apart, the first one oldest
		g := m.gone[a.Name]
		g.When = time.Now().Add(time.Duration(i-1000) * time.Second)
		m.gone[a.Name] = g
		m.mu.Unlock()
	}
	r := m.Removed()
	fs, _ := filepath.Glob(filepath.Join(m.Dir, "gone", "*.json"))
	if len(r) != keptGone || len(fs) != keptGone || r[0].Name != fmt.Sprintf("app%03d", keptGone+4) || r[len(r)-1].Name != "app005" {
		t.Fatalf("%d kept, %d files, newest %s, oldest %s", len(r), len(fs), r[0].Name, r[len(r)-1].Name)
	}
	a := app("app100") // again: it replaces its own, and nothing else goes
	if m.bury(Gone{Name: a.Name, App: &a}); len(m.Removed()) != keptGone || m.Removed()[0].Name != "app100" {
		t.Fatal("burying one that is there took another one away")
	}
	n := &Manager{Dir: m.Dir}
	n.loadGone()
	if len(n.gone) != keptGone {
		t.Fatalf("loaded %d", len(n.gone))
	}
}

func TestFault(t *testing.T) {
	m, _ := start(t)
	a := app("once")
	a.Restart = "never"
	for status, want := range map[string]string{"Exited (3) 2 minutes ago": "it ended with the error 3", "Exited (0) 2 minutes ago": "", "Exited (137) 2 minutes ago": "", "Up 2 minutes": ""} {
		s := Seen{Name: "once", State: "stopped", Status: status}
		m.about(&s, a, "attic")
		if s.Fault != want {
			t.Errorf("%s: %q", status, s.Fault)
		}
	}
}
