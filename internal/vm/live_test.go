package vm

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitalocean/go-libvirt"
)

// cellar is the server's files and memory as a simulation.
type cellar struct {
	d     *toy
	files map[string]int64
	total int64
	free  int64
	room  int64
	did   []string
	image Image
}

func (c *cellar) Server() (int64, int64) { return c.total, c.free }
func (c *cellar) There(f string) bool    { _, ok := c.files[f]; return ok }
func (c *cellar) Room(string) int64      { return c.room }
func (c *cellar) Touch(f string) error   { c.files[f] = 0; return nil }
func (c *cellar) Drop(f string) error    { delete(c.files, f); return nil }
func (c *cellar) Rename(a, b string) error {
	c.files[b] = c.files[a]
	delete(c.files, a)
	return nil
}
func (c *cellar) Grow(f, format string, gb int) error {
	c.did = append(c.did, fmt.Sprintf("grow %s %s %d", f, format, gb))
	return nil
}
func (c *cellar) Look(_ context.Context, f string) (Image, error) {
	if !c.There(f) {
		return Image{}, errors.New("there is none")
	}
	x := c.image
	x.File = f
	return x, nil
}
func (c *cellar) Convert(_ context.Context, x Image, to, format string, step func(a, b int64)) error {
	c.did = append(c.did, "convert "+x.File+" "+to+" "+format)
	c.files[to] = x.Bytes
	return nil
}
func (c *cellar) List(dir string) map[string]int64 {
	out := map[string]int64{}
	for f, n := range c.files {
		if filepath.Dir(f) == dir {
			out[filepath.Base(f)] = n
		}
	}
	return out
}
func (c *cellar) Write(_ context.Context, f string, r io.Reader) error {
	n, err := io.Copy(io.Discard, r)
	if err == nil {
		c.files[f] = n
	}
	return err
}
func (c *cellar) Log(name string) (string, error) { return "log of " + name, nil }
func (c *cellar) Draws() bool                     { return true }
func (c *cellar) Answers(a string) bool           { return a == "192.168.1.9:3389" }
func (c *cellar) Elsewhere(a, bridge string) bool {
	return a == "192.168.122.2" && bridge != "virbr0"
}

// all is a toy that can do everything.
type all struct {
	*toy
	c       *cellar
	count   map[string]Counted
	found   map[string][]Found
	changes []string
	broken  bool
}

func (f *all) Versions() (string, string, error)    { return "11.3.0", "10.0.2", nil }
func (f *all) Models() ([]string, error)            { return []string{"EPYC"}, nil }
func (f *all) Counted() (map[string]Counted, error) { return f.count, nil }
func (f *all) Addresses(id, whom string) ([]Found, error) {
	return f.found[whom], nil
}
func (f *all) Save(id, file string) error {
	if f.broken {
		return errors.New("the disk is full")
	}
	f.c.files[file] = 5
	f.mu.Lock()
	defer f.mu.Unlock()
	f.doms[id].State = "stopped"
	return nil
}
func (f *all) Restore(file string) error {
	if f.broken {
		return errors.New("it's damaged")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	x := f.doms[strings.TrimSuffix(filepath.Base(file), ".state")]
	x.State = "running"
	f.starts = append(f.starts, x.Name+" again")
	return nil
}
func (f *all) Clock(string) error { return nil }
func (f *all) Device(id, what, text string) error {
	f.changes = append(f.changes, what+" "+strings.Join(strings.Fields(text), " "))
	return nil
}
func (f *all) Resize(id, target string, n int64) error {
	f.changes = append(f.changes, fmt.Sprintf("resize %s %d", target, n/gib))
	return nil
}
func (f *all) Memory(id string, mb int) error {
	f.changes = append(f.changes, fmt.Sprintf("memory %d", mb))
	return nil
}

func whole(t *testing.T) (*Manager, *all, *cellar) {
	m, d := start(t)
	c := &cellar{d: d, files: map[string]int64{}, total: 32 * gib, free: 16 * gib, room: 1 << 50}
	f := &all{toy: d, c: c, count: map[string]Counted{}, found: map[string][]Found{}}
	m.Engine, m.Store = f, c
	return m, f, c
}

func see(t *testing.T, m *Manager, id string) Seen {
	t.Helper()
	v, err := m.Look()
	if err != nil {
		t.Fatal(err)
	}
	return v.Machines[slices.IndexFunc(v.Machines, func(s Seen) bool { return s.ID == id })]
}

func TestHibernate(t *testing.T) {
	m, f, c := whole(t)
	x := add(t, m, machine("one"))
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := m.Do(x.ID, "save"); err == nil {
		t.Error("it doesn't run")
	}
	must(m.Do(x.ID, "start"))
	must(m.Do(x.ID, "save"))
	if s := see(t, m, x.ID); s.State != "saved" || !m.Saved(x.ID) {
		t.Fatal(s.State, c.files)
	}
	// Its memory doesn't fit to another hardware or other disks.
	y := x
	y.Memory = 2048
	if _, err := m.Set(y); err == nil {
		t.Error("it was changed")
	}
	y = x
	y.Comment, y.Start = "only words", false
	if _, err := m.Set(y); err != nil {
		t.Error(err)
	}
	f.broken = true
	if err := m.Do(x.ID, "start"); err == nil || !m.Saved(x.ID) {
		t.Error("it was lost", err)
	}
	f.broken = false
	must(m.Do(x.ID, "start"))
	if s := see(t, m, x.ID); s.State != "running" || m.Saved(x.ID) || f.starts[len(f.starts)-1] != "one again" {
		t.Error(s.State, f.starts)
	}
	must(m.Do(x.ID, "save"))
	must(m.Do(x.ID, "forget"))
	if s := see(t, m, x.ID); s.State != "stopped" {
		t.Error(s.State)
	}
	// There has to be room for it.
	must(m.Do(x.ID, "start"))
	c.room = 100
	if err := m.Do(x.ID, "save"); err == nil || !strings.Contains(err.Error(), "room") {
		t.Error(err)
	}
	if see(t, m, x.ID).State != "running" {
		t.Error("it isn't running any more")
	}
}

func TestEndService(t *testing.T) {
	m, f, c := whole(t)
	s := m.Settings()
	s.End = "save"
	if err := m.SetSettings(s); err != nil {
		t.Fatal(err)
	}
	a, b, e := machine("usual"), machine("card"), machine("own")
	b.PCI, e.End = []string{"0000:01:00.0"}, "stop"
	a, b, e = add(t, m, a), add(t, m, b), add(t, m, e)
	for _, x := range []Machine{a, b, e} {
		if err := m.Do(x.ID, "start"); err != nil {
			t.Fatal(err)
		}
	}
	if err := EndService(m.Dir, f, c, func(s string) { t.Error(s) }); err != nil {
		t.Fatal(err)
	}
	if !m.Saved(a.ID) || m.Saved(b.ID) || m.Saved(e.ID) || f.states() != "card stopped, own stopped, usual stopped" {
		t.Error(c.files, f.states())
	}
	// Only this one goes on by itself.
	n := &Manager{Dir: m.Dir, Run: t.TempDir(), Persist: m.Persist, Host: f.toy, Engine: f, Store: c}
	f.on, f.doms, f.starts = false, map[string]*Dom{}, nil
	n.Load()
	tick(t, n)
	if !slices.Equal(f.starts, []string{"usual again"}) || n.Saved(a.ID) {
		t.Error(f.starts)
	}
	// One that can't be saved is shut down.
	f.broken = true
	var said []string
	if err := EndService(m.Dir, f, c, func(s string) { said = append(said, s) }); err != nil || len(said) != 1 || f.doms[a.ID].State != "stopped" {
		t.Error(err, said)
	}
}

func TestHold(t *testing.T) {
	m, d := start(t)
	x := machine("one")
	x.Start = true
	add(t, m, x)
	s := m.Settings()
	s.Hold = true
	if err := m.SetSettings(s); err != nil {
		t.Fatal(err)
	}
	n := reboot(t, m, d)
	if v, _ := n.Look(); len(d.starts) != 0 || !v.Hold || len(v.Notes) != 1 {
		t.Error(d.starts, v)
	}
}

func TestDisc(t *testing.T) {
	m, f, c := whole(t)
	x := add(t, m, machine("one"))
	m.Do(x.ID, "start")
	tick(t, m)
	if err := m.Disc(x.ID, "sda", "/mnt/user/isos/a.iso"); err != nil {
		t.Fatal(err)
	}
	if s := see(t, m, x.ID); s.Changed || s.Drives[1].File != "/mnt/user/isos/a.iso" || len(f.changes) != 1 || !strings.Contains(f.changes[0], `<source file="/mnt/user/isos/a.iso"/>`) {
		t.Error(s.Changed, s.Drives, f.changes)
	}
	if err := m.Disc(x.ID, "sda", ""); err != nil || see(t, m, x.ID).Drives[1].File != "" {
		t.Error(err)
	}
	for _, bad := range []string{"/etc/shadow", "/mnt/cache/.arknas-vms/x"} {
		if m.Disc(x.ID, "sda", bad) == nil {
			t.Error(bad, "is accepted")
		}
	}
	if m.Disc(x.ID, "vda", "/mnt/user/isos/a.iso") == nil {
		t.Error("a disk isn't a drive for discs")
	}
	// A device for as long as it runs.
	m.Free = func(x Machine) error {
		if slices.Contains(x.USB, "0000:0001") {
			return errors.New("the server needs it")
		}
		return nil
	}
	if err := m.Plug(x.ID, "046d:c52b", true); err != nil || !slices.Equal(see(t, m, x.ID).Plugged, []string{"046d:c52b"}) {
		t.Error(err, see(t, m, x.ID).Plugged)
	}
	if m.Plug(x.ID, "0000:0001", true) == nil {
		t.Error("a device of the server was given away")
	}
	if err := m.Plug(x.ID, "046d:c52b", false); err != nil || len(see(t, m, x.ID).Plugged) != 0 {
		t.Error(err)
	}
	// Larger, while it runs and while it doesn't.
	if err := m.Grow(x.ID, "vda", 100); err != nil || f.changes[len(f.changes)-1] != "resize vda 100" {
		t.Error(err, f.changes)
	}
	m.Do(x.ID, "end")
	if err := m.Grow(x.ID, "vda", 100); err != nil || len(c.did) != 1 {
		t.Error(err, c.did)
	}
	if m.Grow(x.ID, "vda", 0) == nil || m.Grow(x.ID, "sda", 10) == nil {
		t.Error("a disk became smaller")
	}
}

func TestWatching(t *testing.T) {
	m, f, _ := whole(t)
	x := machine("win")
	x.OS = "windows"
	x = add(t, m, x)
	mac := x.Links[0].MAC
	m.Do(x.ID, "start")
	f.found["seen"] = []Found{{mac, "192.168.1.9"}}
	f.count[x.ID] = Counted{CPU: 1e9, Memory: 5, Read: 100}
	tick(t, m)
	if see(t, m, x.ID).Use != nil {
		t.Error("one look isn't enough")
	}
	m.mu.Lock()
	m.eyes[x.ID].at = time.Now().Add(-2 * time.Second)
	m.mu.Unlock()
	f.count[x.ID] = Counted{CPU: 3e9, Memory: 6, Read: 2100}
	tick(t, m)
	if u := see(t, m, x.ID).Use; u == nil || u.CPU < 80 || u.CPU > 101 || u.Memory != 6 || u.Reads < 800 || u.Reads > 1001 {
		t.Errorf("%+v", u)
	}
	for range 100 {
		if see(t, m, x.ID).From != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if s := see(t, m, x.ID); s.From != "seen" || !slices.Equal(s.Cards[0].Addresses, []string{"192.168.1.9"}) || s.Desktop != "192.168.1.9" {
		t.Errorf("%+v", s)
	}
	// Started anew between two looks: what was seen before doesn't count any more.
	f.found["seen"] = nil
	f.count[x.ID] = Counted{CPU: 1e8, Memory: 5}
	tick(t, m)
	if s := see(t, m, x.ID); s.Use != nil || len(s.Cards[0].Addresses) != 0 || s.Desktop != "" {
		t.Errorf("%+v", s)
	}
	m.Do(x.ID, "end")
	tick(t, m)
	if s := see(t, m, x.ID); s.Use != nil || s.Desktop != "" {
		t.Errorf("%+v", s)
	}
	// Ended and started with no look in between: the old address isn't shown for a moment.
	m.Do(x.ID, "start")
	tick(t, m)
	m.mu.Lock()
	m.eyes[x.ID].found, m.eyes[x.ID].from = []Found{{mac, "192.168.1.9"}}, "seen"
	m.mu.Unlock()
	m.Do(x.ID, "end")
	m.Do(x.ID, "start")
	if s := see(t, m, x.ID); s.State != "running" || len(s.Cards[0].Addresses) != 0 {
		t.Errorf("%+v", s)
	}
	if v, _ := m.Look(); v.QEMU != "10.0.2" || v.Libvirt != "11.3.0" {
		t.Log("the versions come with the next start of the service", v.QEMU)
	}
}

func TestBalance(t *testing.T) {
	ps := []part{{"a", 8192, 4096, 8192}, {"b", 4096, 4096, 8192}}
	if got := balance(32768, 10000, ps[:1]); len(got) != 0 {
		t.Error("nothing is missing", got)
	}
	got := balance(32768, 2000, ps)
	if got["b"] != 0 || got["a"] >= 8192 || got["a"] < 4096 {
		t.Error(got)
	}
	if got = balance(32768, 0, ps); got["a"] != 8192-4096 && got["a"] < 4096 {
		t.Error("below its least", got)
	}
	got = balance(32768, 16000, ps)
	if got["b"] <= 4096 || got["b"] > 8192 || got["a"] != 0 {
		t.Error("it doesn't get its memory back", got)
	}
	// In between nothing changes, so that it doesn't swing.
	if got = balance(32768, 5000, ps); len(got) != 0 {
		t.Error(got)
	}
}

func TestCopy(t *testing.T) {
	m, f, _ := whole(t)
	s := &shelf{d: f.toy, files: map[string]string{"/mnt/disk1/domains/a/one.img": "first"}}
	m.Files, m.Patience = s, 5*time.Second
	x := New("windows11")
	x.Name, x.Start, x.Disks = "a", true, []Disk{{File: "/mnt/user/domains/a/one.img", Kind: "disk", Bus: "virtio", Format: "raw"}, {File: "/mnt/user/isos/w.iso", Kind: "disc", Bus: "sata", Format: "raw"}}
	x = add(t, m, x)
	if f.chips == nil {
		f.chips = map[string][]byte{}
	}
	f.chips["/mnt/cache/.arknas-vms/tpm/"+x.ID+"/tpm2/tpm2-00.permall"] = []byte("secret")
	if err := m.Copy(x.ID, "b", false); err != nil {
		t.Fatal(err)
	}
	v, _ := m.Look()
	i := slices.IndexFunc(v.Machines, func(s Seen) bool { return s.Name == "b" })
	if i < 0 {
		t.Fatal(v.Machines)
	}
	text, _ := m.Text(v.Machines[i].ID)
	y, _ := Read(text)
	if y.ID == x.ID || y.Links[0].MAC == x.Links[0].MAC || y.Start || y.Disks[0].File != "/mnt/user/domains/b/one.img" || y.Disks[1].File != "/mnt/user/isos/w.iso" || strings.Contains(text, x.ID) {
		t.Errorf("%+v\n%s", y, text)
	}
	if s.files["/mnt/disk1/domains/b/one.img"] != "first" || string(f.chips["/mnt/cache/.arknas-vms/tpm/"+y.ID+"/tpm2/tpm2-00.permall"]) != "secret" {
		t.Error(s.files, f.chips)
	}
	if m.Copy(x.ID, "b", false) == nil || m.Copy(x.ID, "../b", false) == nil {
		t.Error("the name is taken, or wrong")
	}
	s.dear = true
	if err := m.Copy(x.ID, "c", false); !errors.Is(err, ErrWhole) {
		t.Error(err)
	}
	if err := m.Copy(x.ID, "c", true); err != nil {
		t.Error(err)
	}
	m.Do(x.ID, "start")
	if m.Copy(x.ID, "d", true) == nil {
		t.Error("it was copied while it runs")
	}
}

func TestTemplates(t *testing.T) {
	m, _ := start(t)
	x := machine("one")
	x.Memory, x.PCI, x.Pinned, x.Comment = 3000, []string{"0000:01:00.0"}, "2", "for tests"
	x = add(t, m, x)
	if err := m.Template(x.ID, "Mine"); err != nil {
		t.Fatal(err)
	}
	y, err := m.Fresh("template:Mine")
	if err != nil || y.Memory != 3000 || y.ID != "" || y.Name != "" || len(y.PCI) != 0 || y.Pinned != "" || y.Disks[0].File != "" || y.Disks[0].New < 1 || y.Links[0].MAC != "" {
		t.Errorf("%+v %v", y, err)
	}
	y.Name, y.Disks[0].File = "two", "/mnt/user/domains/two/disk1.img"
	add(t, m, y)
	if err := m.DropTemplate("Mine"); err != nil || len(m.Templates()) != 0 || m.DropTemplate("Mine") == nil {
		t.Error(err)
	}
}

func TestImport(t *testing.T) {
	m, _, c := whole(t)
	c.files["/mnt/user/old/x.vmdk"], c.image = 1, Image{Format: "vmdk", Bytes: 10 * gib}
	x := machine("one")
	x.Disks[0].New = 20
	step := func(string, int64, int64) {}
	if err := m.Import(t.Context(), x, "/mnt/user/old/x.vmdk", step); err != nil {
		t.Fatal(err)
	}
	if f := x.Disks[0].File; !slices.Equal(c.did, []string{"convert /mnt/user/old/x.vmdk " + f + " raw", "grow " + f + " raw 20"}) || !slices.Contains(m.Names(), "one") {
		t.Error(c.did, m.Names())
	}
	for _, bad := range []string{"/etc/shadow", "/mnt/cache/.arknas-vms/tpm", "/mnt/user/../../etc/shadow", "/mnt/user/none"} {
		y := machine("two")
		if m.Import(t.Context(), y, bad, step) == nil {
			t.Error(bad, "is accepted")
		}
	}
}

func TestPacked(t *testing.T) {
	q := func(version uint32, backing, incompatible uint64) []byte {
		b := make([]byte, 512)
		copy(b, "QFI\xfb")
		binary.BigEndian.PutUint32(b[4:], version)
		binary.BigEndian.PutUint64(b[8:], backing)
		binary.BigEndian.PutUint64(b[72:], incompatible)
		return b
	}
	vmdk := append([]byte("KDMV"), make([]byte, 508)...)
	large := slices.Clone(vmdk)
	large[12] = 1
	for i, c := range []struct {
		b    []byte
		kind string
		bad  bool
	}{
		{[]byte("\xfd7zXZ\x00abc"), "xz", false}, {[]byte("\x1f\x8b\x08"), "gz", false}, {[]byte("PK\x03\x04"), "", true}, {make([]byte, 512), "", false},
		{q(3, 0, 0), "", false}, {q(3, 400, 0), "", true}, {q(3, 0, 4), "", true}, {q(2, 0, 0), "", false}, {q(2, 1, 0), "", true},
		{vmdk, "", true}, {large, "", false}, {[]byte("# Disk DescriptorFile\nversion=1"), "", true}, {[]byte("\n # Disk DescriptorFile\n"), "", true},
	} {
		if kind, err := packed(c.b); kind != c.kind || (err != nil) != c.bad {
			t.Error(i, kind, err)
		}
	}
	var got []int64
	p := &percent{total: 1000, step: func(a, b int64) { got = append(got, a) }}
	io.WriteString(p, "    (1.50/100%)\r    (1.50/100%)\r")
	io.WriteString(p, "    (50.00/100%)\r")
	if !slices.Equal(got, []int64{15, 500}) {
		t.Error(got)
	}
}

func TestDrivers(t *testing.T) {
	iso := make([]byte, 3<<20)
	copy(iso[markAt:], "CD001")
	short := 0
	var plain atomic.Int32
	p := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { plain.Add(1) }))
	defer p.Close()
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		switch q.URL.Path {
		case "/stable-virtio/virtio-win.iso": // as the makers do, to plain HTTP
			http.Redirect(w, q, "http://"+q.Host+"/archive-virtio/virtio-win-0.1.285-1/virtio-win-0.1.285.iso", http.StatusMovedPermanently)
		case "/elsewhere.iso":
			http.Redirect(w, q, p.URL+"/x.iso", http.StatusFound)
		case "/archive-virtio/virtio-win-0.1.285-1/virtio-win-0.1.285.iso", "/archive-virtio/virtio-win-0.1.96-1/virtio-win-0.1.96.iso":
			b := iso
			if strings.Contains(q.URL.Path, "0.1.96") {
				b = []byte("<html>nothing</html>")
			}
			http.ServeContent(w, q, "x.iso", time.Time{}, bytes.NewReader(b[:len(b)-short]))
		case "/archive-virtio/":
			io.WriteString(w, `<a href="virtio-win-0.1.96-1/">a</a><a href="/archive-virtio/virtio-win-0.1.285-1/">b</a><a href="virtio-win-0.1.271-2/">c</a><a href="../">up</a>`)
		default:
			http.NotFound(w, q)
		}
	}))
	defer s.Close()
	d := Depot{Base: s.URL + "/", HTTP: s.Client()}
	x, err := d.Newest(t.Context())
	if err != nil || x.Version != "0.1.285-1" || x.Bytes != int64(len(iso)) || !strings.HasPrefix(x.From, "https://") || !strings.HasSuffix(x.From, "0.1.285.iso") {
		t.Fatal(x, err)
	}
	if y, err := d.One(t.Context(), x.Version); err != nil || y != x {
		t.Error("the newest by its version", y, err)
	}
	if _, err := d.head(t.Context(), "elsewhere.iso", ""); err == nil || plain.Load() != 0 {
		t.Error("plain HTTP was used", err, plain.Load())
	}
	if _, err := (Depot{Base: p.URL + "/"}).Newest(t.Context()); err == nil {
		t.Error("plain HTTP was used")
	}
	l, err := d.Older(t.Context())
	if err != nil || len(l) != 3 || l[0].Version != "0.1.285-1" || l[1].Version != "0.1.271-2" || l[2].Version != "0.1.96-1" {
		t.Fatal(l, err)
	}
	if _, err := d.One(t.Context(), "../../x"); err == nil {
		t.Error("that isn't a version")
	}
	m, _, c := whole(t)
	m.Depot = d
	step := func(string, int64, int64) {}
	if err := m.GetDrivers(t.Context(), "", step); err != nil {
		t.Fatal(err)
	}
	if err := m.GetDrivers(t.Context(), "", step); err == nil {
		t.Error("it was loaded twice")
	}
	if err := m.GetDrivers(t.Context(), "0.1.285-1", step); err == nil || !strings.Contains(err.Error(), "there already") {
		t.Error("the newest by its version isn't the same file", err)
	}
	if err := m.GetDrivers(t.Context(), "0.1.96-1", step); err == nil || len(c.files) != 1 {
		t.Error("a page isn't a disc", c.files)
	}
	c.files["/mnt/user/isos/virtio-win-0.1.271.iso"], c.files["/mnt/user/isos/ubuntu.iso"] = 1, 1
	v := m.Drivers()
	if len(v.Here) != 2 || v.Use != "/mnt/user/isos/virtio-win-0.1.285.iso" || v.Here[1].Version != "0.1.271" {
		t.Error(v)
	}
	if y, _ := m.Fresh("windows11"); len(y.Disks) != 3 || y.Disks[2].File != v.Use {
		t.Error(y.Disks)
	}
	if y, _ := m.Fresh("windowsxp"); len(y.Disks) != 2 {
		t.Error("it doesn't know them", y.Disks)
	}
}

func TestParts(t *testing.T) {
	ps := []libvirt.TypedParam{
		{Field: "cpu.time", Value: *libvirt.NewTypedParamValueUllong(7)}, {Field: "balloon.rss", Value: *libvirt.NewTypedParamValueUllong(2)},
		{Field: "block.0.rd.bytes", Value: *libvirt.NewTypedParamValueUllong(10)}, {Field: "block.1.rd.bytes", Value: *libvirt.NewTypedParamValueUllong(5)},
		{Field: "net.0.tx.bytes", Value: *libvirt.NewTypedParamValueUllong(3)}, {Field: "block.1.name", Value: *libvirt.NewTypedParamValueString("vdb")},
	}
	if c := counted(ps); c.CPU != 7 || c.Memory != 2048 || c.Read != 15 || c.Out != 3 {
		t.Errorf("%+v", c)
	}
	l, err := usable(`<domainCapabilities><cpu><mode name="host-model" supported="yes"><model fallback="forbid">EPYC</model></mode><mode name="custom" supported="yes"><model usable="yes">qemu64</model><model usable="no">Denverton</model><model usable="yes">EPYC-Rome</model></mode></cpu></domainCapabilities>`)
	if err != nil || !slices.Equal(l, []string{"EPYC-Rome", "qemu64"}) {
		t.Error(l, err)
	}
	for a, want := range map[string]bool{"192.168.1.5": true, "127.0.0.1": false, "fe80::1": false, "2001:db8::1": true, "x": false} {
		if useful(a) != want {
			t.Error(a)
		}
	}
	if dotted(10000002) != "10.0.2" {
		t.Error(dotted(10000002))
	}
}

func TestFreeDrives(t *testing.T) {
	sys, dev := t.TempDir(), t.TempDir()
	for _, n := range []string{"sda", "sdb", "nvme0n1"} {
		os.MkdirAll(filepath.Join(sys, "class/block", n, "device"), 0o755)
		os.WriteFile(filepath.Join(sys, "class/block", n, "size"), []byte("2048\n"), 0o644)
		os.WriteFile(filepath.Join(sys, "class/block", n, "device/model"), []byte("Disk "+n+"\n"), 0o644)
		os.WriteFile(filepath.Join(dev, n), nil, 0o644)
	}
	os.MkdirAll(filepath.Join(dev, "disk/by-id"), 0o755)
	for l, to := range map[string]string{"ata-A": "sda", "wwn-1": "sda", "ata-B": "sdb", "nvme-eui.1": "nvme0n1", "nvme-C": "nvme0n1"} {
		os.Symlink("../../"+to, filepath.Join(dev, "disk/by-id", l))
	}
	got := FreeDrives(sys, dev, []string{"sdb"})
	if len(got) != 2 || got[0].File != "/dev/disk/by-id/ata-A" || got[0].Bytes != 1<<20 || got[1].File != "/dev/disk/by-id/nvme-C" || got[1].Name != "Disk nvme0n1" {
		t.Errorf("%+v", got)
	}
}

func TestElsewhere(t *testing.T) {
	nets := map[string][]netip.Prefix{"br0": {netip.MustParsePrefix("192.168.1.5/24")}, "virbr0": {netip.MustParsePrefix("192.168.122.1/24")}, "virbr1": {netip.MustParsePrefix("192.168.123.1/24")}}
	for _, x := range []struct {
		address, bridge string
		want            bool
	}{{"192.168.122.2", "virbr1", true}, {"192.168.122.2", "br0", true}, {"192.168.122.2", "virbr0", false}, {"192.168.123.2", "virbr1", false},
		{"192.168.1.9", "virbr0", false}, {"192.168.1.9", "br0", false}, {"10.0.0.2", "virbr1", false}, {"odd", "virbr1", false}} {
		if elsewhere(x.address, x.bridge, nets) != x.want {
			t.Error(x)
		}
	}
}
