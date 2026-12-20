package docker

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"arrayinspect/internal/task"
)

// toy is Docker and the server as a simulation.
type toy struct {
	run      int
	mu       sync.Mutex
	t        *testing.T
	boxes    map[string]*toyBox // by ID
	images   map[string]string  // what is here, by name
	homemade map[string]bool    // images that were made here, so they come from nowhere
	there    map[string]string  // what is where images come from
	ids      int
	on       bool
	away     map[string]bool // folders that can't be used
	made     []string
	at       string   // the pool with Docker's files, while they aren't in the system folder
	dropped  []string // what Drop deleted
	fails    string   // containers with this image don't start
	calls    int
	cut      int // after so many calls that change something, everything fails: a power cut
	starts   []string
	stops    []string
	saves    int

	lans    []Lan
	ways    []Way // as they are on the server
	bare    bool  // the server has no address of its own yet
	reaches int
	files   map[string]string
	nets    []Net
	compose func(dir string, args ...string) (string, error)
	ran     []string                      // Docker's program, with this
	offline bool                          // where images come from can't be reached
	dfs     atomic.Int32                  // how often Docker added up its space
	gate    atomic.Pointer[chan struct{}] // if there, that waits for it
}

type toyBox struct {
	ID, Name, Image, Ref, State string
	Labels                      map[string]string
	Mounts                      []Mount
	Code                        int
	Pids                        *int64
	Nets                        map[string]string
	Spec                        Spec // as it was made
	Started                     time.Time
	Ports                       []map[string]any // as Docker lists them
}

func (d *toy) ServeHTTP(w http.ResponseWriter, q *http.Request) {
	if strings.HasSuffix(q.URL.Path, "/system/df") {
		n := d.dfs.Add(1)
		if g := d.gate.Load(); g != nil {
			<-*g
		}
		json.NewEncoder(w).Encode(map[string]any{"LayersSize": 100 * n, "Volumes": []map[string]any{{"Name": "data", "UsageData": map[string]any{"Size": 7, "RefCount": 1}}}})
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	no := func(code int, f string, a ...any) {
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(map[string]string{"message": fmt.Sprintf(f, a...)})
	}
	if q.Method != "GET" {
		if d.calls++; d.cut > 0 && d.calls >= d.cut {
			no(500, "the power is off")
			return
		}
	}
	p := strings.TrimPrefix(q.URL.Path, "/v1.43")
	box := func(n string) *toyBox {
		for _, b := range d.boxes {
			if b.ID == n || b.Name == n {
				return b
			}
		}
		return nil
	}
	send := func(v any) { json.NewEncoder(w).Encode(v) }
	parts := strings.Split(strings.Trim(p, "/"), "/")
	switch {
	case p == "/_ping":
	case p == "/images/json":
		out := []map[string]any{}
		for n, i := range d.images {
			out = append(out, map[string]any{"Id": i, "RepoTags": []string{n}, "RepoDigests": []string{"x@" + i}})
		}
		for _, b := range d.boxes { // an image without a name stays while it's used
			out = append(out, map[string]any{"Id": b.Image, "RepoDigests": []string{"x@" + b.Image}})
		}
		send(out)
	case parts[0] == "distribution" && d.offline:
		no(500, "lookup registry: no such host")
	case parts[0] == "distribution":
		n := strings.TrimSuffix(strings.TrimPrefix(p, "/distribution/"), "/json")
		send(map[string]any{"Descriptor": map[string]string{"Digest": d.there[n]}})
	case p == "/networks/create":
		var n Net
		json.NewDecoder(q.Body).Decode(&n)
		d.nets = append(d.nets, n)
	case p == "/volumes":
		send(map[string]any{"Volumes": []map[string]any{{"Name": "data"}, {"Name": "new"}}})
	case p == "/networks":
		send(append([]Net{}, d.nets...))
	case p == "/containers/json":
		out := []map[string]any{}
		for _, b := range d.boxes {
			ms := []map[string]any{}
			for _, m := range b.Mounts {
				ms = append(ms, map[string]any{"Type": m.Type, "Source": m.Source, "Destination": m.Target})
			}
			out = append(out, map[string]any{"Id": b.ID, "Names": []string{"/" + b.Name}, "State": b.State, "Image": b.Ref, "ImageID": b.Image, "Labels": b.Labels, "Mounts": ms, "Ports": b.Ports, "NetworkSettings": map[string]any{"Networks": nets(b.Nets)}})
		}
		send(out)
	case p == "/containers/create":
		n := q.URL.Query().Get("name")
		if box(n) != nil {
			no(409, "the name %s is used", n)
			return
		}
		var s Spec
		json.NewDecoder(q.Body).Decode(&s)
		if d.images[s.Image] == "" {
			no(404, "no such image")
			return
		}
		for _, m := range s.HostConfig.Mounts {
			if !slices.Contains(d.made, m.Source) || d.away[m.Source] {
				no(400, "bind source path does not exist: %s", m.Source)
				return
			}
		}
		d.ids++
		b := &toyBox{ID: fmt.Sprint("id", d.ids), Name: n, Image: d.images[s.Image], Ref: s.Image, State: "created", Labels: s.Labels, Mounts: s.HostConfig.Mounts, Pids: s.HostConfig.PidsLimit, Spec: s}
		d.boxes[b.ID] = b
		send(map[string]string{"Id": b.ID})
	case parts[0] == "images" && parts[1] == "create":
		n := q.URL.Query().Get("fromImage") + ":" + q.URL.Query().Get("tag")
		if d.there[n] == "" {
			no(404, "no such image")
			return
		}
		d.images[n] = d.there[n]
		send(map[string]string{"status": "Pull complete", "id": "x"})
	case parts[0] == "images":
		n := strings.TrimSuffix(strings.TrimPrefix(p, "/images/"), "/json")
		if d.images[n] == "" {
			no(404, "no such image")
			return
		}
		x := map[string]any{"Id": d.images[n], "RepoTags": []string{n}, "RepoDigests": []string{"x@" + d.images[n]}}
		if d.homemade[n] {
			delete(x, "RepoDigests")
		}
		send(x)
	case parts[0] == "containers":
		b := box(parts[1])
		if b == nil {
			no(404, "no such container")
			return
		}
		what := q.Method
		if len(parts) > 2 {
			what = parts[2]
		}
		switch what {
		case "json":
			send(map[string]any{"Id": b.ID, "Name": "/" + b.Name, "Image": b.Image, "State": map[string]any{"Status": b.State, "Running": b.State == "running", "ExitCode": b.Code, "StartedAt": b.Started}, "Config": map[string]any{"Labels": b.Labels, "Image": b.Ref, "Env": b.Spec.Env}, "HostConfig": map[string]any{"PidsLimit": b.Pids, "PortBindings": b.Spec.HostConfig.PortBindings, "Runtime": b.Spec.HostConfig.Runtime, "DeviceRequests": b.Spec.HostConfig.DeviceRequests, "Devices": b.Spec.HostConfig.Devices}})
		case "update":
			var x struct{ PidsLimit int64 }
			json.NewDecoder(q.Body).Decode(&x)
			b.Pids = &x.PidsLimit
		case "start":
			for _, m := range b.Mounts {
				if d.away[m.Source] {
					d.t.Errorf("%s was started without %s", b.Name, m.Source)
				}
			}
			if b.Image == d.fails {
				no(500, "it doesn't start")
				return
			}
			for _, o := range d.boxes {
				if o != b && o.State == "running" && o.Labels[ours] == b.Labels[ours] {
					d.t.Errorf("two of %s run", b.Labels[ours])
				}
			}
			b.State, b.Started = "running", time.Now()
			d.starts = append(d.starts, b.Name)
		case "stop":
			b.State, b.Code = "exited", 143
			d.stops = append(d.stops, b.Name)
		case "rename":
			n := q.URL.Query().Get("name")
			if box(n) != nil {
				no(409, "the name %s is used", n)
				return
			}
			b.Name = n
		case "DELETE":
			delete(d.boxes, b.ID)
		}
	default:
		no(404, "what is %s", p)
	}
}

func (d *toy) Ready(p string) (bool, string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.away[p] {
		return false, "it's closed"
	}
	return true, ""
}
func (d *toy) Up(Daemon) error { d.on = true; d.run++; return nil }
func (d *toy) Down() error     { d.on = false; return nil }
func (d *toy) Moving(was, to string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.at != "" && d.at != to
}
func (d *toy) Carry(_ context.Context, was, to string) (Leftover, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.on {
		return Leftover{}, errors.New("it runs")
	}
	left := Leftover{Home: "/mnt/" + d.at + "/.arknas-docker"}
	d.at = to
	return left, nil
}
func (d *toy) Drop(l Leftover) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.dropped = append(d.dropped, l.Home)
	return nil
}
func (d *toy) Running() (bool, string) { return d.on, strconv.Itoa(d.run) }
func (d *toy) Folder(p string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.made = append(d.made, p)
	return nil
}
func (d *toy) Zone() string                               { return "Europe/Berlin" }
func (d *toy) Look(context.Context, string, string) error { return nil }

func (d *toy) Lans() []Lan { return d.lans }
func (d *toy) Reach(w []Way) error {
	d.reaches++
	if !d.bare {
		d.ways = w
	}
	return nil
}
func (d *toy) Reached(w []Way) bool { return d.bare || fmt.Sprint(d.ways) == fmt.Sprint(w) }

func (d *toy) Files(dir string, names []string) (map[string]string, error) {
	out := map[string]string{}
	for _, n := range names {
		if s, ok := d.files[dir+"/"+n]; ok {
			out[n] = s
		}
	}
	return out, nil
}

func (d *toy) Compose(_ context.Context, dir string, say func(string), args ...string) (string, error) {
	if d.compose == nil {
		return "", errors.New("not here")
	}
	d.mu.Lock()
	d.ran = append(d.ran, strings.Join(args, " "))
	d.mu.Unlock()
	if say != nil {
		say("working")
	}
	return d.compose(dir, args...)
}

func nets(m map[string]string) map[string]any {
	out := map[string]any{}
	for n, a := range m {
		out[n] = map[string]string{"IPAddress": a}
	}
	return out
}

func start(t *testing.T) (*Manager, *toy) {
	lookUp = func(context.Context, string) error { return nil } // no names are looked for in the tests
	d := &toy{t: t, boxes: map[string]*toyBox{}, images: map[string]string{}, there: map[string]string{"a/b:latest": "one", "c/d:latest": "two"}, away: map[string]bool{}}
	sock := filepath.Join(t.TempDir(), "s")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	s := &http.Server{Handler: d}
	go s.Serve(l)
	t.Cleanup(func() { s.Close() })
	m := &Manager{Dir: t.TempDir(), Run: t.TempDir(), Persist: func() error { return nil }, Host: d, Engine: Dial(sock), Tasks: &task.Runner{}}
	m.Load()
	m.handle()
	m.Tasks.Start(t.Context())
	if err := m.SetSettings(Daemon{Enabled: true, Pool: "cache", LogSize: 10, StopTime: 5}); err != nil {
		t.Fatal(err)
	}
	return m, d
}

// handle does what the service does with tasks.
func (m *Manager) handle() {
	m.Tasks.Handle("docker app", func(ctx context.Context, t task.Task, s task.Step) error {
		var j Job
		json.Unmarshal(t.Args, &j)
		return m.Make(ctx, j, s)
	})
}

func (m *Manager) done(t *testing.T, x task.Task, err error) task.Task {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	for range 1000 {
		if y, _ := m.Tasks.Get(x.ID); y.State == task.Done || y.State == task.Failed {
			return y
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("it takes too long")
	return x
}

func (d *toy) states() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []string
	for _, b := range d.boxes {
		out = append(out, b.Name+" "+b.State+" "+b.Image)
	}
	slices.Sort(out)
	return strings.Join(out, ", ")
}

func tick(t *testing.T, m *Manager) {
	t.Helper()
	if err := m.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func app(name string) App {
	a := New(name)
	a.Image = "a/b:latest"
	a.Folders = []Folder{{Outside: "/mnt/cache/" + url.PathEscape(name), Inside: "/config"}}
	return a
}

func TestLife(t *testing.T) {
	m, d := start(t)
	d.away["/mnt/cache"] = true
	tick(t, m)
	if v, _ := m.Look(t.Context(), "x"); v.State != "waiting" || d.on {
		t.Fatal(v)
	}
	x, err := m.SetApp("", app("one"), "anna") // it's made as soon as Docker runs
	if err != nil || x.ID != "" {
		t.Fatal(x, err)
	}
	delete(d.away, "/mnt/cache")
	tick(t, m)
	tick(t, m)
	ts := m.Tasks.List()
	if y := m.done(t, ts[0], nil); y.Error != "" || d.states() != "one running one" {
		t.Fatal(y, d.states())
	}
	if !slices.Contains(d.made, "/mnt/cache/one") {
		t.Error("its folder wasn't made")
	}
	// Nothing changes, so nothing is made anew.
	x, err = m.SetApp("one", app("one"), "anna")
	if y := m.done(t, x, err); y.Error != "" || d.ids != 1 {
		t.Error(y, d.ids)
	}
	// A new image, and a new name.
	d.there["a/b:latest"] = "newer"
	x, err = m.Do(t.Context(), "one", "update", "anna")
	if y := m.done(t, x, err); y.Error != "" || d.states() != "one running newer" {
		t.Error(y, d.states())
	}
	b := app("uno")
	x, err = m.SetApp("one", b, "anna")
	if y := m.done(t, x, err); y.Error != "" || d.states() != "uno running newer" {
		t.Error(y, d.states())
	}
	// One that doesn't start is replaced by the old one again.
	d.fails, b.Image = "two", "c/d:latest"
	x, err = m.SetApp("uno", b, "anna")
	if y := m.done(t, x, err); !strings.Contains(y.Error, "the old one is used") || d.states() != "uno running newer" {
		t.Error(y, d.states())
	}
	if v, _ := m.Look(t.Context(), "x"); len(v.Apps) != 1 || !v.Apps[0].Changed || v.Apps[0].State != "running" {
		t.Error(v)
	}
	// Its storage goes away, and comes back.
	done, err := m.Leave(t.Context(), []string{"/mnt/cache/uno"})
	if err != nil || d.states() != "uno exited newer" {
		t.Fatal(err, d.states())
	}
	tick(t, m)
	if d.states() != "uno exited newer" {
		t.Error("it was started while its storage is closed")
	}
	d.away["/mnt/cache/uno"] = true
	done()
	tick(t, m)
	if v, _ := m.Look(t.Context(), "x"); v.Apps[0].State != "waiting" {
		t.Error(v.Apps[0])
	}
	delete(d.away, "/mnt/cache/uno")
	tick(t, m)
	if d.states() != "uno running newer" {
		t.Error(d.states())
	}
	// The whole pool.
	if done, err = m.Leave(t.Context(), []string{"/mnt/cache"}); err != nil || d.on {
		t.Error(err, "Docker still runs")
	}
	done()
	tick(t, m)
	if !d.on || d.states() != "uno running newer" {
		t.Error(d.on, d.states())
	}
	// Somebody stops it with Docker's own program.
	say := func(a string) {
		h := Happened{Action: a}
		h.Actor.Attributes = map[string]string{"name": "uno", ours: "uno"}
		m.heard(h)
	}
	end := func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		for _, b := range d.boxes {
			b.State, b.Code = "exited", 143
		}
	}
	// Docker itself is restarted, which looks like that too. Nobody wanted the app to end.
	for range 2 {
		say("start")
		end()
		say("kill")
		say("die")
		if d.run++; d.run%2 == 0 { // it can also be seen while it's away
			d.on = false
		}
		tick(t, m)
		if !d.on || d.states() != "uno running newer" {
			t.Error("it isn't started again after a restart of Docker", d.states())
		}
	}
	say("start")
	for _, b := range d.boxes {
		b.State, b.Code = "exited", 143
	}
	say("kill")
	say("die")
	tick(t, m)
	if d.states() != "uno exited newer" {
		t.Error("it was started against somebody's will")
	}
	if _, err := m.Do(t.Context(), "uno", "start", ""); err != nil || d.states() != "uno running newer" {
		t.Error(err, d.states())
	}
	if _, err := m.Do(t.Context(), "uno", "stop", ""); err != nil {
		t.Error(err)
	}
	tick(t, m)
	if d.states() != "uno exited newer" {
		t.Error("it was started although it was stopped")
	}
	if _, err := m.Do(t.Context(), "uno", "remove", ""); err != nil || d.states() != "" {
		t.Error(err, d.states())
	}
	if _, ok := m.App("uno"); ok {
		t.Error("its description is still there")
	}
}

// A container that was never made waits for its folders, and is made when they're there.
func TestNotYet(t *testing.T) {
	m, d := start(t)
	tick(t, m)
	d.away["/mnt/cache/xx"] = true
	x, err := m.SetApp("", app("xx"), "")
	if y := m.done(t, x, err); y.Error != "" || d.states() != "" {
		t.Fatal(y, d.states())
	}
	for range 3 {
		tick(t, m)
	}
	if v, _ := m.Look(t.Context(), "x"); v.Apps[0].State != "waiting" || len(m.Tasks.List()) != 1 {
		t.Error(v.Apps[0], len(m.Tasks.List()))
	}
	delete(d.away, "/mnt/cache/xx")
	tick(t, m)
	for range 500 {
		if d.states() == "xx running one" {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Error(d.states())
}

func TestCrash(t *testing.T) {
	m, d := start(t)
	tick(t, m)
	for how, code := range map[string]int{"crash": 1, "always": 0, "never": 1} {
		a := app(how)
		a.Restart = how
		x, err := m.SetApp("", a, "")
		m.done(t, x, err)
		for _, b := range d.boxes {
			if b.Name == how {
				b.State, b.Code = "exited", code
			}
		}
	}
	m.tries["crash"].next, m.tries["always"].next = time.Time{}, time.Time{}
	tick(t, m)
	if s := d.states(); s != "always running one, crash running one, never exited one" {
		t.Error(s)
	}
	for _, b := range d.boxes {
		b.State = "exited" // again at once, so it waits longer
	}
	tick(t, m)
	if s := d.states(); strings.Contains(s, "running") {
		t.Error(s)
	}
}

func TestBundle(t *testing.T) {
	m, _ := start(t)
	tick(t, m)
	for _, n := range []string{"photos", "photos-db", "films"} {
		x, err := m.SetApp("", app(n), "")
		m.done(t, x, err)
	}
	groups := func() string {
		v, _ := m.Look(t.Context(), "")
		out := ""
		for _, a := range v.Apps {
			if a.Changed {
				t.Error(a.Name, "would have to be made again")
			}
			out += a.Name + "=" + a.Group + " "
		}
		return out
	}
	for _, x := range []struct {
		was, name string
		apps      []string
		ok        bool
		want      string
	}{
		{"", " My photos ", []string{"photos", "photos-db"}, true, "films= photos=My photos photos-db=My photos "},
		{"", "my Photos", []string{"films"}, false, ""},
		{"", "x", []string{"nothing"}, false, ""},
		{"", "a\nb", []string{"films"}, false, ""},
		{"", "", []string{"films"}, false, ""},
		{"My photos", "Pictures", []string{"photos", "films"}, true, "films=Pictures photos=Pictures photos-db= "},
		{"Pictures", "", nil, true, "films= photos= photos-db= "},
	} {
		before := groups()
		err := m.Bundle(x.was, x.name, x.apps)
		if x.want == "" {
			x.want = before
		}
		if got := groups(); (err == nil) != x.ok || got != x.want {
			t.Errorf("%+v: %v %s", x, err, got)
		}
	}
	// It stays when the container is changed, and after a restart.
	if err := m.Bundle("", "Films", []string{"films"}); err != nil {
		t.Fatal(err)
	}
	a, _ := m.App("films")
	a.Vars = append(a.Vars, Variable{Name: "A", Value: "b"})
	x, err := m.SetApp("films", a, "")
	m.done(t, x, err)
	n := &Manager{Dir: m.Dir, Run: t.TempDir(), Persist: m.Persist, Host: m.Host, Engine: m.Engine, Tasks: m.Tasks}
	n.Load()
	if a, _ := n.App("films"); a.Group != "Films" {
		t.Error(a.Group)
	}
}

func TestOrder(t *testing.T) {
	m, d := start(t)
	tick(t, m)
	for i, n := range []string{"cc", "aa", "bb"} {
		a := app(n)
		a.Start, a.Order = n != "bb", 3-i
		x, err := m.SetApp("", a, "")
		m.done(t, x, err)
	}
	// The server restarts.
	for _, b := range d.boxes {
		b.State = "exited"
	}
	d.on, d.starts = false, nil
	n := &Manager{Dir: m.Dir, Run: t.TempDir(), Persist: m.Persist, Host: d, Engine: m.Engine, Tasks: m.Tasks}
	n.Load()
	tick(t, n)
	if !slices.Equal(d.starts, []string{"aa", "cc"}) {
		t.Error(d.starts)
	}
	// Only this service restarts. What runs goes on, and nothing else starts.
	d.starts = nil
	o := &Manager{Dir: m.Dir, Run: n.Run, Persist: m.Persist, Host: d, Engine: m.Engine, Tasks: m.Tasks}
	o.Load()
	tick(t, o)
	if len(d.starts) > 0 {
		t.Error(d.starts)
	}
}

// A container's waiting time ends with it.
func TestWait(t *testing.T) {
	m, d := start(t)
	tick(t, m)
	for _, n := range []string{"bb", "aa"} {
		a := app(n)
		a.Start, a.Wait = true, 600
		x, err := m.SetApp("", a, "")
		m.done(t, x, err)
	}
	again := func() {
		t.Helper()
		bs, _ := m.Engine.Boxes(t.Context())
		for _, b := range bs { // as when their pool is closed
			if b.State == "running" {
				m.drop(t.Context(), b)
			}
		}
		for _, b := range d.boxes {
			b.State = "exited"
		}
		d.starts = nil
		tick(t, m)
		if !slices.Equal(d.starts, []string{"aa"}) {
			t.Error("started:", d.starts)
		}
		tick(t, m)
		if len(d.starts) != 1 || !strings.Contains(m.waits["bb"], "seconds") {
			t.Error("it doesn't wait:", d.starts, m.waits)
		}
	}
	again()
	again() // all ended, such as with their pool
}

// Wherever the power fails while a container is replaced, exactly one is left, and it runs
// after the next start.
func TestCuts(t *testing.T) {
	for cut := 1; ; cut++ {
		m, d := start(t)
		tick(t, m)
		a := app("xx")
		a.Start = true
		x, err := m.SetApp("", a, "")
		m.done(t, x, err)
		d.there["a/b:latest"] = "newer"
		d.mu.Lock()
		d.calls, d.cut = 0, cut
		d.mu.Unlock()
		x, err = m.Do(t.Context(), "xx", "update", "")
		y := m.done(t, x, err)
		d.mu.Lock()
		hit := d.calls >= cut
		d.cut = 0
		for _, b := range d.boxes {
			if b.State == "running" {
				b.State, b.Code = "exited", 255
			}
		}
		d.on = false
		d.mu.Unlock()
		n := &Manager{Dir: m.Dir, Run: t.TempDir(), Persist: m.Persist, Host: d, Engine: m.Engine, Tasks: m.Tasks}
		n.Load()
		tick(t, n)
		if s := d.states(); s != "xx running one" && s != "xx running newer" {
			t.Errorf("cut %d: %s", cut, cmp.Or(s, "nothing"))
		}
		if !hit {
			if y.Error != "" || cut < 6 {
				t.Error(cut, y.Error)
			}
			return
		}
	}
}

func TestToSystem(t *testing.T) {
	m, d := start(t)
	tick(t, m)
	if !d.on || m.Settings().Pool != "cache" {
		t.Fatal("it doesn't run")
	}
	d.mu.Lock()
	d.at = "cache"
	d.mu.Unlock()
	system := ""
	m.System = func() string { return system }
	tick(t, m) // the system folder isn't known yet: nothing moves
	if d.at != "cache" || !d.on {
		t.Fatal("it moved without a system folder")
	}
	system = "/mnt/data/system"
	d.away["/mnt/data"] = true
	m.Tick(t.Context()) // the pool isn't there: it waits, and keeps running
	if d.at != "cache" || !d.on || m.State() != "waiting" {
		t.Fatal(d.at, d.on, m.State())
	}
	delete(d.away, "/mnt/data")
	tick(t, m)
	if d.at != "data" || !d.on || m.Settings().Pool != "data" || m.State() != "running" {
		t.Fatal(d.at, d.on, m.Settings().Pool, m.State())
	}
	if !slices.Equal(d.dropped, []string{"/mnt/cache/.arknas-docker"}) {
		t.Error(d.dropped)
	}
	tick(t, m)
	if len(d.dropped) != 1 {
		t.Error("it was deleted twice")
	}
}
