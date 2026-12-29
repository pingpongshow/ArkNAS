package pool

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"arrayinspect/internal/fsprobe"
	"arrayinspect/internal/luks"
	"arrayinspect/internal/unraidcfg"
)

// toy is a computer with pools. Whatever changes a drive while it shouldn't is an error.
type toy struct {
	rejoined     int
	t            *testing.T
	drives       []Drive
	cfg          []unraidcfg.Pool
	opened       map[string]string // folder by pool ID
	looking      string
	unlocked     string // "", "ro" or "rw"
	inner        fsprobe.Info
	ours         bool
	stored       []Saved
	inUse        bool
	stuck        int   // how often something still holds the drives after unmounting
	broken       error // opening fails
	full         error // the stick can't be written
	damaged      error
	plugged      int
	log          []string
	fuse         int            // calls until everything stops
	in           map[int]uint64 // which drives have a label, and their numbers
	files        map[int]bool   // which drives hold files
	job          *job
	profile      string
	used         uint64
	ill          Condition
	keys         map[string][]string // by drive
	vault        map[string]bool     // every drive is encrypted, and these partitions are unlocked
	room         Room
	pass         Pass
	ssd          bool
	hide, hidden bool
	dirty        bool // shows only when it's looked into
	copying      int  // looks until the copying of a move has ended; -1 when it was stopped
}

const toyKey = "the right key"

func (w *toy) Drives() ([]Drive, func(), error) {
	out := slices.Clone(w.drives)
	for i, d := range out {
		out[i].On = slices.Clone(d.On)
		for k, x := range out[i].On {
			if w.vault != nil {
				if x.Vault = true; !w.vault[x.Node] {
					x.Info = fsprobe.Info{Type: "luks", State: fsprobe.Locked, UUID: "l" + x.Node}
				}
				out[i].On[k] = x
			} else if x.Vault && w.unlocked != "" {
				out[i].On[k].Info = w.inner
			}
		}
	}
	return out, func() {}, nil
}
func (w *toy) Connected() string                       { return fmt.Sprint(w.plugged) }
func (w *toy) Config(string) ([]unraidcfg.Pool, error) { return w.cfg, nil }
func (w *toy) Peek(p *Pool, degraded bool) (*View, error) {
	if p.Locked || p.Degraded && !degraded || w.unlocked == "rw" {
		w.t.Error("looked too early")
	}
	if w.dirty {
		p.Clean = false
	}
	w.looking = p.UUID
	return &View{Bytes: 2e12, Used: 5e11, Folders: []string{"appdata", "system"}}, nil
}
func (w *toy) Opens(d Device, k luks.Secret) error {
	if slices.Contains(w.keys[d.Drive], string(k)) {
		return nil
	}
	return luks.ErrKey
}
func (w *toy) AddKey(d Device, old, k luks.Secret) error {
	w.step()
	must(w.t, w.Opens(d, old))
	w.keys[d.Drive] = append(w.keys[d.Drive], string(k))
	return nil
}
func (w *toy) DropKey(d Device, k luks.Secret) error {
	w.step()
	w.keys[d.Drive] = slices.DeleteFunc(w.keys[d.Drive], func(s string) bool { return s == string(k) })
	if len(w.keys[d.Drive]) == 0 {
		w.t.Error("nobody can open it any more")
	}
	return nil
}
func (w *toy) Header(d Device) ([]byte, error) { return []byte(d.ID), nil }
func (w *toy) PutHeader(id string, b []byte, k luks.Secret) (string, func() error, error) {
	if string(b) != id {
		return "", nil, nil
	}
	return "btrfs", func() error { w.log = append(w.log, "header "+id); return nil }, nil
}
func (w *toy) Room(*Pool) Room { return w.room }
func (w *toy) Scrub(*Pool) error {
	w.log = append(w.log, "scrub")
	w.pass.Running = true
	return w.broken
}
func (w *toy) ScrubStop(*Pool) error {
	w.log = append(w.log, "scrub stop")
	w.pass.Running = false
	return nil
}
func (w *toy) Pass(*Pool) (Pass, error) { return w.pass, nil }
func (w *toy) Forget(*Pool) error       { w.log = append(w.log, "forget"); return nil }
func (w *toy) CanTrim(*Pool) bool       { return w.ssd }
func (w *toy) Hide(on bool)             { w.hide = on }
func (w *toy) Hidden(*Pool) bool        { return w.hidden }
func (w *toy) Trim(*Pool) error         { w.log = append(w.log, "trim"); return nil }
func (w *toy) Rejoin(*Pool) error       { w.rejoined++; return nil }
func (w *toy) Watch(*Pool) Condition    { return w.ill }
func (w *toy) Close(*Pool) error        { w.looking = ""; return nil }
func (w *toy) Unlock(p *Pool, k luks.Secret, ro bool) error {
	if string(k) != toyKey {
		return luks.ErrKey
	}
	w.unlocked = map[bool]string{true: "ro", false: "rw"}[ro]
	for _, d := range p.Devices {
		if w.vault != nil {
			w.vault[d.Node] = true
		}
	}
	return nil
}
func (w *toy) Lock(p *Pool) error {
	for _, d := range p.Devices {
		if w.vault != nil && !w.uses(d.Node) {
			delete(w.vault, d.Node)
		}
	}
	w.unlocked = ""
	return nil
}

// uses reports whether an open pool uses a partition, which can't be locked then.
func (w *toy) uses(node string) bool {
	for i := range w.in {
		if len(w.opened) > 0 && w.drives[i].Name+"1" == node {
			return true
		}
	}
	return false
}
func (w *toy) Open(p *Pool, degraded, force bool) ([]string, error) {
	if w.looking != "" || p.Vault && w.unlocked != "rw" || p.Degraded && !degraded || !p.Clean && !force && !w.ours {
		w.t.Errorf("opened too early: %+v", p)
	}
	if w.broken != nil {
		return nil, w.broken
	}
	w.opened[p.UUID] = "/mnt/" + p.Name
	w.log = append(w.log, "open "+p.Name)
	return nil, nil
}
func (w *toy) Shut(p *Pool) error {
	if w.inUse {
		return errors.New("in use by a program")
	}
	delete(w.opened, p.UUID)
	w.log = append(w.log, "shut "+p.Name)
	return w.Lock(p)
}
func (w *toy) Where(p *Pool) string { return w.opened[p.UUID] }
func (w *toy) Usage(p *Pool) (*View, error) {
	return &View{Root: w.opened[p.UUID], Profile: w.profile, Used: w.used}, nil
}
func (w *toy) Ours(*Pool) bool        { return w.ours }
func (w *toy) Load() ([]Saved, error) { return slices.Clone(w.stored), w.damaged }
func (w *toy) Store(s []Saved) error {
	w.step()
	if w.fuse > 0 {
		defer w.step()
	}
	if w.full == nil {
		w.stored = s
	}
	return w.full
}

func newToy(t *testing.T) (*toy, *Manager) {
	w := &toy{t: t, opened: map[string]string{}, drives: []Drive{drive(1, btr("u", 2)), drive(2, btr("u", 2))},
		cfg: []unraidcfg.Pool{{Name: "cache", FSType: "btrfs", DiskIDs: ids(1, 2)}}}
	return w, New(w)
}

func do(m *Manager, c Command, a Args) error {
	p, err := m.Plan(c, a)
	if err != nil {
		return err
	}
	return m.Confirm(p.Token)
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func refuses(t *testing.T, err error, says string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), says) {
		t.Errorf("want %q, got %v", says, err)
	}
}

func TestLife(t *testing.T) {
	w, m := newToy(t)
	must(t, m.Boot(true))
	refuses(t, do(m, CmdImport, Args{}), "config folder")
	refuses(t, do(m, CmdImport, Args{From: "x", Name: "other"}), "no pool named")
	p, err := m.Plan(CmdImport, Args{From: "x"})
	must(t, err)
	if len(w.log) != 0 || len(w.stored) != 0 || len(p.Steps) != 2 || !strings.Contains(p.Steps[0], "btrfs on 2 drives, 500.0 GB used of 2.0 TB, with appdata, system") {
		t.Errorf("%+v", p)
	}
	if c, err := m.Planned(p.Token); err != nil || c != CmdImport {
		t.Error(c, err)
	}
	must(t, m.Confirm(p.Token))
	refuses(t, m.Confirm(p.Token), "isn't known")
	ss, err := m.List()
	if err != nil || len(ss) != 1 || ss[0].Where != "/mnt/cache" || !ss[0].Start || ss[0].Use == nil || len(w.stored) != 1 || len(w.stored[0].Drives) != 2 {
		t.Fatalf("%v %+v", err, ss)
	}
	refuses(t, do(m, CmdImport, Args{From: "x"}), "already")
	refuses(t, do(m, CmdImport, Args{From: "x", Name: "cache"}), "in use here already")
	refuses(t, do(m, CmdOpen, Args{Name: "cache"}), "open already")
	refuses(t, do(m, CmdForget, Args{Name: "cache"}), "Close it first")
	refuses(t, do(m, CmdClose, Args{Name: "nope"}), "no pool named")
	w.inUse = true
	refuses(t, do(m, CmdClose, Args{Name: "cache"}), "in use by")
	w.inUse = false
	must(t, do(m, CmdClose, Args{Name: "cache"}))
	refuses(t, do(m, CmdClose, Args{Name: "cache"}), "isn't open")
	m = New(w) // the computer is started again
	must(t, m.Boot(false))
	if len(w.opened) != 0 {
		t.Error("opened although nothing should")
	}
	must(t, m.Boot(true))
	must(t, m.Boot(true)) // only the daemon was restarted
	if strings.Join(w.log, ", ") != "open cache, shut cache, open cache" {
		t.Error(w.log)
	}
	must(t, m.Stop())
	must(t, do(m, CmdForget, Args{Name: "cache"}))
	if ss, _ := m.List(); len(ss) != 1 || ss[0].Listed || len(w.stored) != 0 {
		t.Errorf("%+v", ss)
	}
}

// A pool with a missing drive, or one that wasn't closed, is never opened by itself.
// A drive that comes back is offered to its pool once, also if somebody asked for the list first.
func TestRejoin(t *testing.T) {
	w, m := newToy(t)
	must(t, m.Boot(true))
	must(t, do(m, CmdImport, Args{From: "x"}))
	tick := func(n int) {
		t.Helper()
		if _, err := m.Tick(); err != nil || w.rejoined != n {
			t.Fatal(err, w.rejoined, n)
		}
	}
	tick(1) // after a start, for those that came meanwhile
	tick(1)
	w.plugged++
	if _, err := m.List(); err != nil {
		t.Fatal(err)
	}
	tick(2)
	tick(2)
	w.plugged++
	tick(3)
}

func TestNotByItself(t *testing.T) {
	w, m := newToy(t)
	must(t, do(m, CmdImport, Args{From: "x"}))
	must(t, m.Stop())
	w.log = nil
	all := w.drives
	for name, change := range map[string]func() string{
		"missing":  func() string { w.drives = all[:1]; return "SER0002 is missing" },
		"gone":     func() string { w.drives = nil; return "none of its drives" },
		"swapped":  func() string { w.drives = []Drive{drive(1, btr("v", 2)), drive(2, btr("v", 2))}; return "another pool" },
		"settings": func() string { w.damaged = errors.New("torn"); return "torn" },
	} {
		w.drives, w.damaged = all, nil
		says := change()
		m := New(w)
		refuses(t, m.Boot(true), says)
		if len(w.log) != 0 {
			t.Errorf("%s: %v", name, w.log)
		}
		if ss, err := m.List(); w.damaged == nil && (err != nil || len(ss) == 0 || !strings.Contains(ss[0].Why, says)) {
			t.Errorf("%s: %v %+v", name, err, ss)
		}
	}
	w.drives, w.damaged = all[:1], nil
	refuses(t, do(m, CmdOpen, Args{Name: "cache"}), "on purpose")
	p, err := m.Plan(CmdOpen, Args{Name: "cache", Degraded: true})
	if err != nil || len(p.Risks) == 0 || !strings.Contains(p.Risks[0], "another drive fails") {
		t.Fatalf("%v %+v", err, p)
	}
	w.drives = all // it's plugged in again before anyone confirms
	if err := m.Confirm(p.Token); !errors.Is(err, ErrMoved) {
		t.Error(err)
	}
	must(t, do(m, CmdOpen, Args{Name: "cache"}))
}

func TestNotClosed(t *testing.T) {
	for _, hidden := range []bool{false, true} {
		w, m := newToy(t)
		one := btr("u", 1)
		if w.dirty = hidden; !hidden {
			one.State = fsprobe.NeedsReplay
		}
		w.drives, w.cfg[0].DiskIDs = []Drive{drive(1, one)}, ids(1)
		refuses(t, do(m, CmdImport, Args{From: "x"}), "didn't close it")
		if w.looking != "" {
			t.Error("still being looked into")
		}
		p, err := m.Plan(CmdImport, Args{From: "x", Force: true})
		if err != nil || !strings.Contains(strings.Join(p.Risks, " "), "isn't running now") {
			t.Fatalf("%v %+v", err, p)
		}
		must(t, m.Confirm(p.Token))
		w.ours = true // after our own power cut nobody has to decide anything
		clear(w.opened)
		m = New(w)
		must(t, m.Boot(true))
	}
}

func TestVault(t *testing.T) {
	w, m := newToy(t)
	w.drives = []Drive{drive(1, fsprobe.Info{Type: "luks", State: fsprobe.Locked, UUID: "l"})}
	w.cfg = []unraidcfg.Pool{{Name: "safe", FSType: "luks:xfs", DiskIDs: ids(1)}}
	w.inner = fsprobe.Info{Type: "xfs", State: fsprobe.Unknown, UUID: "x"}
	refuses(t, do(m, CmdImport, Args{From: "x"}), "key is needed")
	refuses(t, do(m, CmdImport, Args{From: "x", Key: luks.Secret("wrong")}), "doesn't open")
	p, err := m.Plan(CmdImport, Args{From: "x", Key: luks.Secret(toyKey)})
	must(t, err)
	if w.unlocked != "" || strings.Contains(fmt.Sprintf("%+v", p), toyKey) {
		t.Errorf("%+v", p)
	}
	w.broken = errors.New("no")
	refuses(t, m.Confirm(p.Token), "no")
	if w.unlocked != "" || len(w.stored) != 0 {
		t.Error("left unlocked or stored after a failure")
	}
	w.broken = nil
	must(t, do(m, CmdImport, Args{From: "x", Key: luks.Secret(toyKey)}))
	if !w.stored[0].Vault || w.stored[0].UUID != "x" {
		t.Errorf("%+v", w.stored)
	}
	must(t, m.Stop())
	m = New(w)
	refuses(t, m.Boot(true), "waits for its key")
	refuses(t, do(m, CmdOpen, Args{Name: "safe"}), "key is needed")
	must(t, do(m, CmdOpen, Args{Name: "safe", Key: luks.Secret(toyKey)}))
}

func TestStickIsFull(t *testing.T) {
	w, m := newToy(t)
	w.full = errors.New("the stick is gone")
	refuses(t, do(m, CmdImport, Args{From: "x"}), "stick is gone")
	if ss, _ := m.List(); ss[0].Listed || len(w.opened) != 0 {
		t.Errorf("%+v", ss)
	}
}

func TestPlansEnd(t *testing.T) {
	_, m := newToy(t)
	now := time.Now()
	m.Now = func() time.Time { return now }
	p, err := m.Plan(CmdImport, Args{From: "x"})
	must(t, err)
	now = now.Add(PlanLife + time.Second)
	if err := m.Confirm(p.Token); !errors.Is(err, ErrExpired) {
		t.Error(err)
	}
	m.change.Lock()
	defer func(d time.Duration) { patience = d }(patience)
	patience = 50 * time.Millisecond
	if _, err := m.Plan(CmdImport, Args{From: "x"}); !errors.Is(err, ErrBusy) {
		t.Error(err)
	}
	m.change.Unlock()
	for name, ok := range map[string]bool{"cache": true, "nvme-2": true, "Cache": false, "disk1": false, "user": false, "../x": false, "": false, "a b": false, "1st": false} {
		if (valid(name) == nil) != ok {
			t.Error(name)
		}
	}
	for text, says := range map[string]string{"schema = 2": "another version", "schema = 1\nx = 1": "isn't a setting", "schema = 1\n[[pool]]\nname = \"user\"": "something else", "schema = 1\n[[pool]]\nname = \"a\"": "no drives"} {
		_, err := decode([]byte(text))
		refuses(t, err, says)
	}
}

func (w *toy) Shrink(*Pool) error                      { return w.broken }
func (w *toy) Grow(*Pool) error                        { return nil }
func (w *toy) Save(*Pool, *Change) error               { return nil }
func (w *toy) Turn(*Pool, *Change, luks.Secret) error  { return nil }
func (w *toy) Undo([]string, *Change) error            { return nil }
func (w *toy) Work(*Pool, *Change, luks.Secret) error  { return nil }
func (w *toy) Clean(*Pool) error                       { return nil }
func (w *toy) Fit(*Pool) error                         { return nil }
func (w *toy) Rest(*Pool, string) bool                 { return true }
func (w *toy) Clear(*Pool, []string) (Progress, error) { return Progress{State: Done}, nil }
func (w *toy) Renew(*Pool, *Change, luks.Secret) error { return nil }
func (w *toy) Fill(*Pool, *Change, luks.Secret) error  { return nil }

// A pool that is only found on the drives can be used without Unraid's settings.
func TestFound(t *testing.T) {
	w, m := newToy(t)
	w.cfg = nil
	tank := func(n int) Drive {
		return drive(n, zfs(uint64(n), 9, fsprobe.Vdev{Type: "mirror", GUID: 9, Children: leaves(1, 2)}, 1, ""))
	}
	w.drives = []Drive{tank(1), tank(2)}
	must(t, m.Boot(true))
	refuses(t, do(m, CmdImport, Args{}), "Found: tank")
	refuses(t, do(m, CmdImport, Args{Name: "other"}), `no pool named "other" was found on the drives. Found: tank`)
	p, err := m.Plan(CmdImport, Args{Name: "tank"})
	must(t, err)
	if len(p.Steps) != 2 || !strings.Contains(p.Steps[0], "Open the pool tank at /mnt/tank (zfs on 2 drives") || !slices.ContainsFunc(p.Risks, func(r string) bool { return strings.Contains(r, "Nothing is upgraded") }) {
		t.Errorf("%+v", p)
	}
	must(t, m.Confirm(p.Token))
	if len(w.stored) != 1 || w.stored[0].Name != "tank" || w.opened["77"] != "/mnt/tank" {
		t.Errorf("%+v %v", w.stored, w.opened)
	}
	refuses(t, do(m, CmdImport, Args{Name: "tank"}), "in use here already")
	refuses(t, do(m, CmdImport, Args{}), "No other pool was found")

	w, m = newToy(t) // its own encryption is opened by dataset, later
	w.cfg = nil
	w.drives = []Drive{tank(1), tank(2)}
	for _, d := range w.drives {
		d.On[0].Info.ZFS.Features = []string{"com.datto:encryption"}
	}
	p, err = m.Plan(CmdImport, Args{Name: "tank"})
	must(t, err)
	if !slices.ContainsFunc(p.Risks, func(r string) bool { return strings.Contains(r, "encrypted datasets stay locked") }) {
		t.Errorf("%+v", p)
	}

	w, m = newToy(t)
	w.cfg = nil
	l := fsprobe.Info{Type: "luks", State: fsprobe.Locked, UUID: "l", Label: "safe"}
	w.drives = []Drive{drive(1, l)}
	refuses(t, do(m, CmdImport, Args{Name: "safe"}), "encrypted with LUKS")
}
