package vm

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// toy is libvirt and the server as a simulation.
type toy struct {
	chips  map[string][]byte
	mu     sync.Mutex
	t      *testing.T
	on     bool
	doms   map[string]*Dom
	texts  map[string]string
	away   map[string]bool
	deaf   bool // machines don't end when they're asked
	fails  bool // they don't start
	starts []string
	made   []string
	notes  []string
	dir    string
}

func (d *toy) List() ([]Dom, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.on {
		return nil, errors.New("off")
	}
	out := []Dom{}
	for _, x := range d.doms {
		out = append(out, *x)
	}
	return out, nil
}

func (d *toy) Define(text string) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	n, err := parse(text)
	if err != nil || strings.Contains(text, "refuse") {
		return "", errors.New("libvirt doesn't like it")
	}
	id, name := n.find("uuid").val(), n.find("name").val()
	if o := d.doms[id]; o != nil && o.Name != name {
		return "", errors.New("there is one with this uuid already")
	} else if o == nil {
		d.doms[id] = &Dom{ID: id, Name: name, State: "stopped"}
	}
	n.need("devices/controller").set("added", "by-libvirt")
	d.texts[id] = n.String()
	return d.texts[id], nil
}

func (d *toy) Forget(id string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.doms, id)
	return nil
}
func (d *toy) Live(id string) (string, error) { return d.texts[id], nil }
func (d *toy) Use(string) (Load, error)       { return Load{}, nil }

func (d *toy) Do(id, what string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	x := d.doms[id]
	if x == nil {
		return errors.New("there is none")
	}
	switch what {
	case "start":
		if d.fails {
			return errors.New("no such bridge")
		}
		n, _ := parse(d.texts[id])
		for _, f := range uses(n) {
			if d.away[f] {
				d.t.Errorf("%s was started without %s", x.Name, f)
			}
		}
		x.State, x.Bad = "running", ""
		d.starts = append(d.starts, x.Name)
	case "shutdown":
		if !d.deaf {
			x.State = "stopped"
		}
	case "end":
		x.State = "stopped"
	case "pause":
		x.State = "paused"
	case "resume":
		x.State = "running"
	}
	return nil
}

func (d *toy) Ready(p string) (bool, string) { return !d.away[p], "it's closed" }
func (d *toy) Up(Service) error              { d.on = true; return nil }
func (d *toy) Running() bool                 { return d.on }
func (d *toy) Down() error {
	err := EndAll(d, time.Millisecond)
	d.on, d.doms = false, map[string]*Dom{}
	return err
}
func (d *toy) Give(string) error { return nil }
func (d *toy) Hardware() []string {
	return []string{"pc", "q35", "pc-q35-5.2", "pc-q35-9.2", "pc-q35-11.1", "pc-i440fx-5.2", "pc-i440fx-11.1"}
}
func (d *toy) Note(dir, name string, what func([]byte) ([]byte, error), template string) error {
	b, err := what(empty(528 << 10))
	if err == nil {
		d.notes = append(d.notes, filepath.Join(dir, name)+" "+strconv.Itoa(len(b)))
		if d.chips == nil {
			d.chips = map[string][]byte{}
		}
		d.chips[filepath.Join(dir, name)] = b
	}
	return err
}

func (d *toy) Noted(f string) ([]byte, error) {
	if b, ok := d.chips[f]; ok {
		return b, nil
	}
	return nil, os.ErrNotExist
}

func (d *toy) MakeDisk(f, format string, gb int) error {
	if slices.Contains(d.made, f) {
		return errors.New("it's there already")
	}
	d.made = append(d.made, f)
	return nil
}

func (d *toy) states() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []string
	for _, x := range d.doms {
		out = append(out, x.Name+" "+x.State)
	}
	slices.Sort(out)
	return strings.Join(out, ", ")
}

func start(t *testing.T) (*Manager, *toy) {
	d := &toy{t: t, doms: map[string]*Dom{}, texts: map[string]string{}, away: map[string]bool{}}
	m := &Manager{Dir: t.TempDir(), Run: t.TempDir(), Persist: func() error { return nil }, Host: d, Engine: d}
	m.Load()
	s := Usual
	s.Enabled, s.Pool, s.Wait = true, "cache", 1
	if err := m.SetSettings(s); err != nil {
		t.Fatal(err)
	}
	tick(t, m)
	return m, d
}

func tick(t *testing.T, m *Manager) {
	t.Helper()
	if err := m.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// reboot is the server after a restart, or after a power cut.
func reboot(t *testing.T, m *Manager, d *toy) *Manager {
	d.on, d.doms, d.starts = false, map[string]*Dom{}, nil
	n := &Manager{Dir: m.Dir, Run: t.TempDir(), Persist: m.Persist, Host: d, Engine: d}
	n.Load()
	tick(t, n)
	return n
}

func machine(name string) Machine {
	x := New("linux")
	x.Name, x.Disks[0].File = name, "/mnt/user/domains/"+name+"/disk1.img"
	return x
}

func add(t *testing.T, m *Manager, x Machine) Machine {
	t.Helper()
	x, err := m.Set(x)
	if err != nil {
		t.Fatal(err)
	}
	return x
}

func TestLife(t *testing.T) {
	m, d := start(t)
	x := add(t, m, machine("one"))
	if !slices.Equal(d.made, []string{"/mnt/user/domains/one/disk1.img"}) || d.states() != "one stopped" {
		t.Fatal(d.made, d.states())
	}
	if b, err := os.ReadFile(m.textFile(x.ID)); err != nil || !strings.Contains(string(b), "by-libvirt") {
		t.Error("what libvirt adds isn't kept", err)
	}
	if _, err := m.Set(machine("one")); err == nil {
		t.Error("two with one name")
	}
	if err := m.Do(x.ID, "start"); err != nil || d.states() != "one running" {
		t.Fatal(err, d.states())
	}
	see := func() Seen {
		t.Helper()
		v, err := m.Look()
		if err != nil {
			t.Fatal(err)
		}
		return v.Machines[0]
	}
	if s := see(); s.Changed || s.State != "running" || !s.Screen {
		t.Error(s)
	}
	x.Memory = 2048
	x = add(t, m, x)
	if s := see(); !s.Changed {
		t.Error("it isn't said that it needs a start")
	}
	x.Name = "uno"
	if _, err := m.Set(x); err == nil {
		t.Error("the name was changed while it runs")
	}
	// It switches itself off.
	d.doms[x.ID].State = "stopped"
	tick(t, m)
	tick(t, m)
	if d.states() != "one stopped" {
		t.Error("it was started again")
	}
	if x = add(t, m, x); d.states() != "uno stopped" {
		t.Error(d.states())
	}
	// Its storage goes, and comes back.
	m.Do(x.ID, "start")
	done, err := m.Leave([]string{"/mnt/disk1", "/mnt/user/domains"})
	if err != nil || d.states() != "uno stopped" {
		t.Fatal(err, d.states())
	}
	tick(t, m)
	if s := see(); d.states() != "uno stopped" || s.State != "waiting" {
		t.Error(d.states(), s)
	}
	done()
	tick(t, m)
	if d.states() != "uno running" {
		t.Error(d.states())
	}
	// It doesn't listen, so it's ended after a while.
	d.deaf = true
	if done, err = m.Leave([]string{"/mnt/cache"}); err != nil || d.on {
		t.Error(err, d.on)
	}
	done()
	tick(t, m)
	if d.states() != "uno running" {
		t.Error(d.states())
	}
	m.Do(x.ID, "stop")
	if s := see(); s.State != "stopping" {
		t.Error(s)
	}
	if m.Do(x.ID, "end"); d.states() != "uno stopped" {
		t.Error(d.states())
	}
	tick(t, m)
	d.fails = true
	if err := m.Do(x.ID, "start"); err == nil || see().Why == "" {
		t.Error("it isn't said why it doesn't start")
	}
	// What libvirt refuses isn't kept.
	text, _ := m.Text(x.ID)
	if _, err := m.SetText(x.ID, strings.Replace(text, "</domain>", "<refuse/></domain>", 1)); err == nil {
		t.Error("it was accepted")
	}
	if now, _ := m.Text(x.ID); now != text {
		t.Error("it was kept")
	}
	if left, err := m.Remove(x.ID, false); err != nil || !slices.Equal(left, []string{"/mnt/user/domains/one/disk1.img"}) || d.states() != "" {
		t.Error(left, err, d.states())
	}
	if fs, _ := filepath.Glob(m.Dir + "/machines/*"); len(fs) > 0 {
		t.Error(fs)
	}
}

func TestBoot(t *testing.T) {
	m, d := start(t)
	for i, n := range []string{"c", "a", "b"} {
		x := machine(n)
		x.Start, x.Order = n != "b", 3-i
		if n == "a" {
			x.PCI = []string{"0000:01:00.0"}
		}
		add(t, m, x)
	}
	if m = reboot(t, m, d); !slices.Equal(d.starts, []string{"a", "c"}) {
		t.Error(d.starts)
	}
	// Only this service starts again.
	n := &Manager{Dir: m.Dir, Run: m.Run, Persist: m.Persist, Host: d, Engine: d}
	n.Load()
	tick(t, n)
	if len(d.starts) != 2 {
		t.Error(d.starts)
	}
	// The server is cut off twice soon after that, so it's careful.
	if m = reboot(t, m, d); len(d.starts) != 2 {
		t.Error(d.starts)
	}
	m = reboot(t, m, d)
	if v, _ := m.Look(); !slices.Equal(d.starts, []string{"c"}) || len(v.Notes) != 1 || !strings.Contains(v.Notes[0], ": a.") {
		t.Error(d.starts, v.Notes)
	}
	// After that it tries again, and it's fine after ten minutes.
	if m = reboot(t, m, d); len(d.starts) != 2 {
		t.Error(d.starts)
	}
	m.calm = time.Now().Add(-time.Second)
	tick(t, m)
	if _, err := os.Stat(m.countFile()); err == nil {
		t.Error("it's still counted")
	}
}

func TestWaits(t *testing.T) {
	m, d := start(t)
	x := machine("x")
	x.Start = true
	x = add(t, m, x)
	d.away[x.Disks[0].File] = true
	m = reboot(t, m, d)
	tick(t, m)
	if v, _ := m.Look(); len(d.starts) != 0 || v.Machines[0].State != "waiting" {
		t.Error(d.starts, v)
	}
	delete(d.away, x.Disks[0].File)
	tick(t, m)
	if len(d.starts) != 1 {
		t.Error(d.starts)
	}
	// It goes away without a word.
	d.away[x.Disks[0].File] = true
	tick(t, m)
	if d.states() != "x stopped" {
		t.Error(d.states())
	}
	delete(d.away, x.Disks[0].File)
	if tick(t, m); d.states() != "x running" {
		t.Error(d.states())
	}
}

func TestID(t *testing.T) {
	var h hex
	id := "0a1b2c3d-1111-2222-3333-00ff10203040"
	if n, err := fmt.Sscanf(strings.ReplaceAll(id, "-", ""), "%32x", &h); n != 1 || err != nil || idOf([16]byte(h)) != id {
		t.Error(n, err, idOf([16]byte(h)))
	}
}

func TestToSystem(t *testing.T) {
	was := mntDir
	mntDir = t.TempDir()
	t.Cleanup(func() { mntDir = was })
	old := OldHome("cache")
	for _, d := range []string{old + "/nvram", old + "/tpm", old + "/snapshots/a/s1"} {
		os.MkdirAll(d, 0o711)
	}
	m, d := start(t)
	x := add(t, m, machine("one"))
	text, _ := m.Text(x.ID)
	if !strings.Contains(text, old+"/nvram/") {
		t.Fatal("no firmware settings in the old folder", text)
	}
	os.WriteFile(old+"/nvram/vars.fd", []byte("vars"), 0o600)
	os.WriteFile(old+"/snapshots/a/s1/snapshot.json", []byte(`{"text":"<nvram>`+old+`/nvram/x</nvram>"}`), 0o600)
	os.WriteFile(old+"/snapshots/a/s1/disk1.img", []byte("disk"), 0o600)
	system := mntDir + "/data/system"
	m.System = func() string { return system }
	if err := m.Do(x.ID, "start"); err != nil {
		t.Fatal(err)
	}
	tick(t, m) // a machine runs: nothing moves
	if !isDir(old+"/nvram") || m.Settings().Pool != "cache" || d.states() != "one running" {
		t.Fatal("it moved while a machine ran", m.Settings().Pool, d.states())
	}
	if err := m.Do(x.ID, "stop"); err != nil {
		t.Fatal(err)
	}
	tick(t, m)
	now := Home("data")
	if b, _ := os.ReadFile(now + "/nvram/vars.fd"); string(b) != "vars" || m.Settings().Pool != "data" {
		t.Fatal("not moved", string(b), m.Settings().Pool)
	}
	if t2, _ := m.Text(x.ID); strings.Contains(t2, old) || !strings.Contains(t2, now+"/nvram/") {
		t.Error("the description names the old place", t2)
	}
	if b, _ := os.ReadFile(now + "/snapshots/a/s1/snapshot.json"); !strings.Contains(string(b), now+"/nvram/x") {
		t.Error(string(b))
	}
	if b, _ := os.ReadFile(old + "/snapshots/a/s1/disk1.img"); string(b) != "disk" || isDir(old+"/nvram") || isDir(old+"/tpm") {
		t.Error("the copy of a disk has to stay, and nothing else", string(b))
	}
	if _, err := os.Stat(now + "/snapshots/a/s1/disk1.img"); err == nil {
		t.Error("a copy of a disk was moved")
	}
	if HomeOf("data") != now {
		t.Error(HomeOf("data"))
	}
}
