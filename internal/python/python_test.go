package python

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"arrayinspect/internal/script"
)

type toy struct {
	at     string
	closed bool
	fail   error
	made   []string
	slow   bool
	ver    string
}

func (h *toy) Version() string { return h.ver }
func (h *toy) Tool() bool      { return true }
func (h *toy) Pip() string     { return "25.1.1" }
func (h *toy) Make(ctx context.Context, dir string, l []string, up bool) error {
	h.made = append(h.made, filepath.Base(dir)+": "+strings.Join(l, " "))
	if h.slow {
		<-ctx.Done()
		return ctx.Err()
	}
	os.MkdirAll(dir+"/lib/python3.13/site-packages/ruamel_yaml-0.1.dist-info", 0o755)
	os.MkdirAll(dir+"/lib/python3.13/site-packages/pip-25.dist-info", 0o755)
	return h.fail
}
func (h *toy) Newer(context.Context, string) (map[string]string, error) {
	return map[string]string{"ruamel-yaml": "0.2"}, nil
}
func (h *toy) Place() (string, error) {
	if h.closed {
		return h.at, errors.New("storage isn't open")
	}
	return h.at, nil
}
func (h *toy) Pool(string) string { return "cache" }

func TestSets(t *testing.T) {
	h := &toy{at: t.TempDir(), ver: "3.13.5", closed: true}
	ss := []script.Seen{{ID: "0011223344556677", Script: script.Script{Name: "weather", Libraries: []string{"requests"}}}, {ID: "x", Script: script.Script{Name: "uses", Set: "shared"}}}
	file := filepath.Join(t.TempDir(), "python.toml")
	fresh := func() *Manager {
		m := &Manager{File: file, Persist: func() error { return nil }, Host: h, Scripts: func() []script.Seen { return ss }}
		if err := m.Load(); err != nil {
			t.Fatal(err)
		}
		return m
	}
	m := fresh()
	go1 := func() {
		m.Tick()
		for range 500 {
			m.mu.Lock()
			now := m.now
			m.mu.Unlock()
			if now == "" {
				return
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatal("it doesn't end")
	}
	for _, s := range []Set{{"script-x", []string{"a"}}, {"../x", []string{"a"}}, {"x", nil}, {"x", []string{"--pre"}}} {
		if m.Put(s) == nil {
			t.Error(s, "was taken")
		}
	}
	if err := m.Put(Set{"shared", []string{"rich"}}); err != nil {
		t.Fatal(err)
	}
	if go1(); len(h.made) > 0 || m.View().Why == "" || m.View().Sets[0].State != "waiting" {
		t.Error(h.made, m.View())
	}
	if _, err := m.Ready("x", ss[1].Script); err == nil {
		t.Error("it's ready without storage")
	}
	h.closed = false
	go1()
	go1()
	go1()
	if len(h.made) != 2 || h.made[0] != "shared: rich" || h.made[1] != "script-0011223344556677: requests" {
		t.Error(h.made)
	}
	if p, err := m.Ready("0011223344556677", ss[0].Script); err != nil || p != h.at+"/script-0011223344556677/bin/python3" {
		t.Error(p, err)
	}
	if err := m.Look(context.Background(), "shared"); err != nil {
		t.Error(err)
	}
	v := m.View()
	if x := v.Sets[0]; x.State != "ready" || len(x.Has) != 1 || x.Has[0] != (Library{"ruamel-yaml", "0.1", "0.2"}) || x.Pool != "cache" || len(x.Users) != 1 || x.Looked.IsZero() || x.Size == 0 {
		t.Errorf("%+v", x)
	}
	if m.Remove("shared") == nil {
		t.Error("a script needs it")
	}
	// Others of the owner's stay, and what nobody wants goes.
	os.MkdirAll(h.at+"/mine/lib", 0o755)
	ss = ss[1:]
	h.fail = errors.New("no")
	if err := m.Put(Set{"shared", []string{"rich", "x"}}); err != nil {
		t.Error(err)
	}
	n := len(h.made)
	go1()
	go1()
	if _, err := os.Stat(h.at + "/mine"); err != nil || len(h.made) != n+1 || len(m.Broken()) != 1 {
		t.Error(err, h.made, m.Broken())
	}
	if _, err := os.Stat(h.at + "/script-0011223344556677"); err == nil {
		t.Error("the folder of a script that is gone is still there")
	}
	if _, err := m.Ready("x", ss[0].Script); err == nil || !strings.Contains(err.Error(), "no") {
		t.Error(err)
	}
	h.fail = nil
	if m.Again("shared"); len(m.Broken()) != 0 {
		t.Error(m.Broken())
	}
	// Storage is closed in the middle.
	h.slow = true
	m.Tick()
	m.Leave()
	if h.slow = false; len(m.Broken()) != 0 {
		t.Error("being interrupted counts as a fault")
	}
	go1()
	if m.View().Sets[0].State != "ready" {
		t.Error(m.View())
	}
	// The system has a newer Python.
	h.ver, n = "3.14.0", len(h.made)
	m = fresh()
	if go1(); len(h.made) != n+1 {
		t.Error("it isn't made anew", h.made)
	}
	ss = nil
	if err := m.Remove("shared"); err != nil {
		t.Error(err)
	}
	go1()
	if _, err := os.Stat(h.at + "/shared"); err == nil {
		t.Error("its folder is still there")
	}
}

func TestReason(t *testing.T) {
	for said, want := range map[string]string{
		"ERROR: Could not find a version\nERROR: No matching distribution found for requets": "requets",
		"NewConnectionError: Failed to establish a new connection: x":                        "pypi.org",
		"ERROR: something odd\n": "something odd",
		"":                       "exit 1",
	} {
		if r := reason(said, errors.New("exit 1")); !strings.Contains(r, want) {
			t.Error(said, r)
		}
	}
}
