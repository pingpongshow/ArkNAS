package extra

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"arrayinspect/internal/bundle"
	"arrayinspect/internal/update"
)

type pc struct {
	dir    string
	closed bool
	open   string
	used   bool
	cards  []string
}

func (p *pc) Cards() []string { return p.cards }
func (p *pc) Kernel() string  { return "6.18-test" }
func (p *pc) Place() (string, error) {
	if p.closed {
		return "", errors.New("storage is closed")
	}
	return p.dir, nil
}
func (p *pc) Open(_ bundle.Package, f string) error {
	b, err := os.ReadFile(f)
	p.open = string(b)
	return err
}
func (p *pc) Close(bundle.Package) error {
	if p.used {
		return errors.New("in use")
	}
	p.open = ""
	return nil
}

func TestPackage(t *testing.T) {
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root, rel, other := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{1}, 32)), ed25519.NewKeyFromSeed(bytes.Repeat([]byte{2}, 32)), ed25519.NewKeyFromSeed(bytes.Repeat([]byte{3}, 32))
	cert := bundle.Certify(root, 1, rel.Public().(ed25519.PublicKey))
	trust := func() (bundle.Trust, error) {
		return bundle.Trust{Root: root.Public().(ed25519.PublicKey), MinSerial: 1}, nil
	}
	make := func(kernel, text string, key ed25519.PrivateKey) []byte {
		b, err := pkg(bundle.Package{Name: "nvidia", Title: "Nvidia's driver", Version: "1", Kernel: kernel, Modules: []string{"x"}}, func(p bundle.Package) ([]byte, error) { return bundle.SignPackage(p, key, 1, cert) }, []byte(text))
		must(err)
		return b
	}
	good := make("6.18-test", "the files", rel)
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		switch q.URL.Path {
		case "/arknas/packages/nvidia-6.18-test.json":
			w.Write([]byte(`[{"version":"1","file":"one.pkg"},{"version":"5","file":"../secret.pkg"}]`))
		case "/arknas/packages/nvidia-6.19-next.json":
			w.Write([]byte(`[{"version":"1","file":"next.pkg"}]`))
		case "/arknas/packages/one.pkg":
			w.Write(good)
		case "/arknas/packages/next.pkg":
			w.Write(make("6.19-next", "for later", rel))
		default:
			http.NotFound(w, q)
		}
	}))
	defer web.Close()
	h := &pc{dir: t.TempDir(), closed: true}
	fresh := func() *Manager {
		return &Manager{Name: Nvidia, What: "the driver", Run: filepath.Join(h.dir, "run"), Trust: trust, Host: h, File: filepath.Join(h.dir, "extra.toml"), Persist: func() error { return nil }, From: func() string { return web.URL + "/arknas/" }, Client: web.Client()}
	}
	m := fresh()
	if m.Tick(); m.View().State != "none" {
		t.Error(m.View())
	}
	h.closed = false
	for what, b := range map[string][]byte{"another version": nil, "for the kernel": make("6.12", "x", rel), "doesn't match": make("6.18-test", "x", other), "damaged": append(bytes.Clone(good[:len(good)-1]), 'X'), "isn't a package": []byte("hello, this is something else")} {
		if b == nil {
			continue
		}
		if err := m.Install(bytes.NewReader(b)); err == nil || !strings.Contains(err.Error(), what) && what != "doesn't match" {
			t.Error(what, err)
		}
	}
	if l, _ := filepath.Glob(h.dir + "/*.pkg*"); len(l) > 0 || m.Loaded() {
		t.Error("something bad was kept", l)
	}
	must(m.Fetch(context.Background()))
	if m.Tick(); m.View().State != "loaded" || h.open != "the files" {
		t.Error(m.View(), h.open)
	}

	if m.Choose("7; rm", false) == nil || m.Choose("580", true) != nil || m.Fetch(context.Background()) == nil {
		t.Error("another version than the chosen one was taken")
	}
	if m = fresh(); m.Load() != nil || m.View().Choice != "580" || !m.View().Auto {
		t.Error("the choice was forgotten")
	}
	must(m.Choose("", false))
	// An update is ready on the stick.
	m.Tick()
	if m.Prepare(context.Background(), "6.19-next"); m.View().Ahead == nil || m.View().Ahead.State != "ready" || m.View().State != "loaded" {
		t.Error(m.View(), m.View().Ahead)
	}
	if m.Prepare(context.Background(), "6.20-none"); m.View().Ahead.State != "failed" || m.View().State != "loaded" {
		t.Error(m.View(), m.View().Ahead)
	}
	if l, _ := filepath.Glob(h.dir + "/*.pkg"); len(l) != 2 {
		t.Error(l)
	}

	// The server starts again: first storage is closed.
	h.open, h.closed = "", true
	m = fresh()
	m.Tick()
	if m.Loaded() {
		t.Error("loaded from nowhere")
	}
	h.closed = false
	if m.Tick(); !m.Loaded() || h.open != "the files" {
		t.Error(m.View())
	}
	h.used = true
	must(m.Remove())
	if v := m.View(); v.State != "loaded" || v.Package != nil || !strings.Contains(v.Why, "restart") {
		t.Error(v)
	}

	// Somebody changes the file on the share.
	if l, _ := filepath.Glob(h.dir + "/*.pkg"); len(l) != 0 {
		t.Error("left over", l)
	}
	f := filepath.Join(h.dir, "nvidia-6.18-test.pkg")
	must(os.WriteFile(f, append(bytes.Clone(good[:len(good)-1]), 'X'), 0o600))
	m, h.open = fresh(), ""
	if m.Tick(); m.View().State != "failed" || h.open != "" {
		t.Error(m.View())
	}
	// The system was updated.
	os.Remove(f)
	must(os.WriteFile(filepath.Join(h.dir, "nvidia-6.12.pkg"), make("6.12", "old", rel), 0o600))
	m = fresh()
	if m.Tick(); m.View().State != "other" {
		t.Error(m.View())
	}
	m.Refresh(context.Background())
	for range 200 {
		if v := m.View(); v.State != "other" && v.State != "working" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if m.Tick(); m.View().State != "loaded" {
		t.Error(m.View())
	}
}

func TestPick(t *testing.T) {
	l := sorted([]Offer{{Version: "580.95.05", Kind: "closed", Devices: []string{"1b80", "2b85"}}, {Version: "620.70.06", Kind: "open", Devices: []string{"2b85"}}, {Version: "620.8", Kind: "open", Devices: []string{"2b85"}}})
	for _, x := range []struct{ choice, card, want string }{{"", "2b85", "620.70.06"}, {"", "1b80", "580.95.05"}, {"580", "2b85", "580.95.05"}, {"620", "1b80", ""}, {"58", "2b85", ""}, {"", "ffff", ""}, {"620.8", "2b85", "620.8"}, {Newest, "1b80", "580.95.05"}} {
		if o, err := pick(l, x.choice, []string{x.card}); o.Version != x.want || (err == nil) != (x.want != "") {
			t.Error(x, o.Version, err)
		}
	}
	if o, _ := pick(l, "", nil); o.Version != "620.70.06" {
		t.Error(o)
	}
	l[2].Stable = true // the oldest one is recommended
	if o, _ := pick(l, "", []string{"2b85"}); o.Version != "580.95.05" {
		t.Error(o)
	}
	if o, _ := pick(l, Newest, []string{"2b85"}); o.Version != "620.70.06" {
		t.Error(o)
	}
	l[2].Devices = []string{"1b80"}
	if o, _ := pick(l, "", []string{"2b85"}); o.Version != "620.70.06" {
		t.Error("the recommended one doesn't know the card", o)
	}
}

func TestInject(t *testing.T) {
	top, box := t.TempDir(), t.TempDir()
	os.MkdirAll(top+"/lib", 0o755)
	os.WriteFile(top+"/lib/libcuda.so.5", nil, 0o644)
	os.WriteFile(top+"/smi", nil, 0o755)
	os.WriteFile(top+"/lib/libGL.so.5", nil, 0o644)
	os.WriteFile(top+"/icd.json", nil, 0o644)
	os.WriteFile(top+"/inject.json", []byte(`{"libraries":[{"file":"lib/libcuda.so.5","names":["libcuda.so.1"]},{"file":"lib/libGL.so.5","names":[],"draws":true}],"programs":["smi"],"files":[{"file":"icd.json","to":"/usr/share/vulkan/icd.d/nvidia_icd.json","draws":true},{"file":"icd.json","to":"/etc/OpenCL/vendors/nvidia.icd"}]}`), 0o644)
	os.MkdirAll(box+"/rootfs/usr/lib/x86_64-linux-gnu", 0o755)
	all := []Node{{Path: "/dev/nvidia0", Major: 195, Card: "0"}, {Path: "/dev/nvidia1", Major: 195, Minor: 1, Card: "1"}, {Path: "/dev/nvidiactl", Major: 195, Minor: 255}, {Path: "/dev/dri/renderD128", Major: 226, Minor: 128, Card: "1", Draws: true}, {Path: "/dev/dri/renderD129", Major: 226, Minor: 129, Card: "0", Draws: true}}
	read := func(s string) (c map[string]any) {
		if err := json.Unmarshal([]byte(s), &c); err != nil {
			t.Fatal(err)
		}
		return c
	}
	if w := Wanted(read(`{"process":{"env":["A=1"]}}`), false); w != "" {
		t.Error(w)
	}
	if w := Wanted(read(`{"process":{"env":["NVIDIA_VISIBLE_DEVICES=all","NVIDIA_VISIBLE_DEVICES=void"]}}`), true); w != "" {
		t.Error(w)
	}
	c := read(`{"process":{"env":["NVIDIA_VISIBLE_DEVICES=GPU-b"]},"root":{"path":"rootfs"},"mounts":[{"destination":"/a"}],"linux":{"resources":{"devices":[{"allow":false}]}},
		"hooks":{"prestart":[{"path":"/usr/bin/nvidia-container-runtime-hook"},{"path":"/usr/bin/other"}]}}`)
	w := Wanted(c, false)
	if w != "GPU-b" || len(c["hooks"].(map[string]any)["prestart"].([]any)) != 1 {
		t.Error(w, c["hooks"])
	}
	if err := Inject(c, box, top, w, all, map[string]string{"GPU-b": "1"}); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(c)
	for _, want := range []string{`"destination":"/usr/lib/x86_64-linux-gnu/libcuda.so.1"`, `"destination":"/usr/lib/x86_64-linux-gnu/libcuda.so.5"`, `"destination":"/usr/bin/smi"`, `"destination":"/etc/OpenCL/vendors/nvidia.icd"`, `"path":"/dev/nvidia1"`, `"path":"/dev/nvidiactl"`, `"minor":255`} {
		if !strings.Contains(string(b), want) {
			t.Error("missing:", want)
		}
	}
	if strings.Contains(string(b), "/dev/nvidia0") {
		t.Error("it got another card")
	}
	if strings.Contains(string(b), "libGL") || strings.Contains(string(b), "vulkan") || strings.Contains(string(b), "/dev/dri") {
		t.Error("it got what it didn't ask for")
	}
	c = read(`{"process":{"env":["NVIDIA_VISIBLE_DEVICES=1","NVIDIA_DRIVER_CAPABILITIES=all"]},"root":{"path":"rootfs"},"linux":{}}`)
	if err := Inject(c, box, top, "1", all, nil); err != nil {
		t.Fatal(err)
	}
	if b, _ = json.Marshal(c); !strings.Contains(string(b), "libGL.so.5") || !strings.Contains(string(b), "renderD128") || strings.Contains(string(b), "renderD129") || !strings.Contains(string(b), "nvidia_icd.json") {
		t.Error("graphics:", string(b))
	}
	if Inject(c, box, top, "7", all, nil) == nil || Inject(c, box, top, "all", nil, nil) == nil || Inject(c, box, box, "all", all, nil) == nil {
		t.Error("a container started without its card")
	}
}

func TestSmi(t *testing.T) {
	c := readSmi(asks[:7], "00000000:01:00.0, NVIDIA Example 4000, 37, 61, 1024, 16384, 70.31\n00000000:02:00.0, B, [N/A], 40, 1, 2, [N/A]\n\n")
	if len(c) != 2 || c[0].Address != "0000:01:00.0" || *c[0].Percent != 37 || c[0].Used != 1<<30 || c[0].Watts != 70 || c[1].Percent != nil || c[0].Fan != nil {
		t.Errorf("%+v", c)
	}
	// An older one doesn't know everything that is asked, and says only the first one.
	top := t.TempDir()
	os.MkdirAll(top+"/usr/bin", 0o755)
	os.WriteFile(top+"/usr/bin/nvidia-smi", []byte(`#!/bin/sh
echo "$*" >> `+top+`/said
case "$1" in
*encoder.stats*) echo 'Field "encoder.stats.sessionCount" is not a valid field to query.'; exit 2;;
*utilization.decoder*) echo 'Field "utilization.decoder" is not a valid field to query.'; exit 2;;
-i) [ "$4" = 9000 ] && { echo "out of range"; exit 4; }; exit 0;;
esac
echo "00000000:01:00.0, NVIDIA Example 4000, 99, 80, 1024, 16384, 120.5, 12, 1800, 7000, 45, P2, 0x0000000000000024, 3, 8, 4, 16, 120.00, 60.00, 140.00, 130.00"
`), 0o755)
	s := &Smi{Top: top, Used: func() bool { return true }}
	c, err := s.ask(context.Background())
	if err != nil || len(c) != 1 {
		t.Fatal(c, err)
	}
	if x := c[0]; *x.Encode != 12 || x.Decode != nil || x.Sessions != nil || x.Clock != 1800 || *x.Fan != 45 || x.State != "P2" || strings.Join(x.Slow, " ") != "power heat" || x.Gen != 3 || x.Width != 8 || x.MostWide != 16 || x.Limit != 120 || x.Least != 60 || x.Most != 140 || x.Usual != 130 {
		t.Errorf("%+v", x)
	}
	if err := s.Limit(context.Background(), "0000:01:00.0", 100); err != nil {
		t.Error(err)
	}
	if err := s.Limit(context.Background(), "0000:01:00.0", 9000); err == nil || !strings.Contains(err.Error(), "out of range") {
		t.Error(err)
	}
}

func TestFrom(t *testing.T) {
	own := ""
	from := From(func() string { return own })
	if from() != Usual {
		t.Error(from())
	}
	if own = update.Usual; from() != Usual { // what the manager says without an address of the owner's
		t.Error("packages are looked for where the system's releases are: ", from())
	}
	if own = "http://attic/arknas"; from() != own {
		t.Error("the owner's address doesn't count: ", from())
	}
}

// Right after a start with a new kernel there may be no internet yet.
func TestAgain(t *testing.T) {
	code := http.StatusBadGateway
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) }))
	defer web.Close()
	for _, c := range []struct {
		state string
		code  int
		wait  time.Duration
	}{{"other", 502, 2 * time.Minute}, {"loaded", 502, time.Hour}, {"other", 404, 24 * time.Hour}} {
		code = c.code
		m := &Manager{Name: Nvidia, What: "the driver", Host: &pc{dir: t.TempDir()}, From: func() string { return web.URL }, Client: web.Client(), state: c.state, seen: &bundle.Package{}}
		m.Refresh(context.Background())
		for busy := true; busy; time.Sleep(time.Millisecond) {
			m.mu.Lock()
			busy = m.busy
			m.mu.Unlock()
		}
		if left := 24*time.Hour - time.Since(m.asked); left > c.wait || left < c.wait-time.Minute {
			t.Errorf("%s after %d: it looks again in %s", c.state, c.code, left)
		}
	}
}

// Without an answer it tries again soon, and writes that down only if it goes on.
func TestQuiet(t *testing.T) {
	up := false
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) }))
	defer web.Close()
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	var said []string
	m := &Manager{Name: "tailscale", What: "the package", Host: &pc{dir: t.TempDir()}, Client: web.Client(), state: "loaded", seen: &bundle.Package{}, Log: func(s string) { said = append(said, s) },
		From: func() string {
			if up {
				return web.URL
			}
			return gone.URL
		}}
	try := func() time.Duration {
		m.mu.Lock()
		m.asked = time.Time{}
		m.mu.Unlock()
		m.Refresh(context.Background())
		for busy := true; busy; time.Sleep(time.Millisecond) {
			m.mu.Lock()
			busy = m.busy
			m.mu.Unlock()
		}
		return (24*time.Hour - time.Since(m.asked)).Round(time.Minute)
	}
	for i, want := range []time.Duration{1, 2, 4, 8, 16, 32, 60, 60} {
		if got := try(); got != want*time.Minute {
			t.Errorf("after %d without an answer it tries again in %s", i+1, got)
		}
		if n := max(0, i+1-4); len(said) != n {
			t.Errorf("after %d: %q", i+1, said)
		}
	}
	up, said = true, nil
	if got := try(); got != 24*time.Hour || m.missed != 0 || len(said) != 1 {
		t.Error(got, m.missed, said)
	}
}
