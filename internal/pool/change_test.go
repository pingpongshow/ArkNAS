package pool

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"arrayinspect/internal/fsprobe"
	"arrayinspect/internal/luks"
)

// The toy computer has one Btrfs filesystem whose drives can change.

type job struct {
	c    Change
	left int // looks until it has ended
	stop bool
}

func (w *toy) step() {
	if w.fuse > 0 {
		if w.fuse--; w.fuse == 0 {
			panic("cut")
		}
	}
}

func (w *toy) index(id string) int {
	return slices.IndexFunc(w.drives, func(d Drive) bool {
		return strings.Join(strings.Fields(d.Model+" "+d.Serial), "_") == id || d.Serial == id
	})
}

func (w *toy) Find(q string) (*Blank, error) {
	i := w.index(q)
	if i < 0 {
		return nil, fmt.Errorf("no connected disk has the serial number %q", q)
	}
	d := w.drives[i]
	b := &Blank{ID: strings.Join(strings.Fields(d.Model+" "+d.Serial), "_"), Serial: d.Serial, Name: d.Name, Bytes: 1e12}
	if len(d.On) > 0 {
		b.Holds = []string{d.On[0].Info.Type}
	}
	return b, nil
}

func (w *toy) Erase(b *Blank, key luks.Secret) (Device, error) {
	w.step()
	i := w.index(b.ID)
	if len(w.drives[i].On) > 0 && w.files[i] {
		w.t.Fatal("erased a drive with files")
	}
	w.drives[i].On = nil
	delete(w.in, i)
	if w.vault != nil { // an encrypted partition with nothing inside
		w.vault[b.Name+"1"] = true
		w.drives[i].On = []Device{{Drive: b.Name, Node: b.Name + "1", Vault: true, Info: fsprobe.Info{State: fsprobe.Empty, Detail: "No filesystem was found."}}}
	}
	w.step()
	return Device{ID: b.ID, Drive: b.Name, Node: b.Name + "1", Bytes: b.Bytes, Vault: len(key) > 0}, w.broken
}

// label writes the labels of the filesystem, as Btrfs does on every member at once.
func (w *toy) label(ns map[int]uint64) {
	n := uint64(0)
	for _, k := range ns {
		if k > 0 {
			n++
		}
	}
	for i := range w.drives {
		k, in := ns[i]
		if w.vault != nil && len(w.drives[i].On) > 0 { // the encryption around it stays
			w.drives[i].On = []Device{{Drive: w.drives[i].Name, Node: w.drives[i].Name + "1", Vault: true, Info: fsprobe.Info{State: fsprobe.Empty, Detail: "No filesystem was found."}}}
		} else {
			w.drives[i].On = nil
		}
		if in {
			x := btr("u", n)
			x.Number = k
			w.drives[i].On = []Device{{Drive: w.drives[i].Name, Node: w.drives[i].Name + "1", Info: x, Bytes: 1e12}}
		}
	}
	w.in = ns
}

func (w *toy) Make(p *Pool) error {
	w.step()
	if p.FS == "xfs" {
		i := w.index(p.Devices[0].ID)
		w.drives[i].On = []Device{{Drive: w.drives[i].Name, Node: w.drives[i].Name + "1", Info: xfs("new"), Bytes: 1e12}}
		return w.broken
	}
	ns := map[int]uint64{}
	for k, d := range p.Devices {
		ns[w.index(d.ID)] = uint64(k + 1)
	}
	w.label(ns)
	w.step()
	return w.broken
}
func (w *toy) Fits(_ *Pool, k luks.Secret) error {
	if string(k) != toyKey {
		return luks.ErrKey
	}
	return nil
}
func (w *toy) Number(p *Pool, d *Device) (string, error) {
	if d == nil { // the missing one
		return fmt.Sprint(w.in[w.index(p.Missing[0])]), nil
	}
	return fmt.Sprint(d.Info.Number), nil
}

func (w *toy) Begin(p *Pool, c *Change) error {
	w.step()
	if c.moves() {
		return w.beginMove(c)
	}
	if len(w.stored) == 0 || w.stored[0].Change == nil {
		w.t.Error("a change began that isn't in the settings")
	}
	if w.broken != nil {
		return w.broken
	}
	if w.job != nil && w.job.left > 0 {
		w.t.Error("began twice")
	}
	ns := map[int]uint64{}
	for k, v := range w.in {
		ns[k] = v
	}
	for k, id := range c.New {
		if i := w.index(id); c.What == "replace" {
			ns[i] = 0
		} else if _, in := ns[i]; !in {
			ns[i] = uint64(len(ns) + 1 + k)
		}
	}
	w.label(ns)
	w.job = &job{*c, 2, false}
	w.step()
	return nil
}

func (w *toy) Progress(p *Pool, c *Change) (Progress, error) {
	w.step()
	if c.moves() {
		return w.progressMove(), nil
	}
	in := 0
	for _, id := range c.New {
		if _, ok := w.in[w.index(id)]; ok {
			in++
		}
	}
	if w.job == nil {
		switch {
		case c.What != "remove" && c.What != "convert" && in == 0:
			return Progress{State: Never}, nil
		case c.What == "remove" && !slices.ContainsFunc(p.Devices, func(d Device) bool { return d.ID == c.Old }):
			return Progress{State: Done}, nil
		case c.What == "replace" && w.in[w.index(c.New[0])] > 0:
			return Progress{State: Done}, nil
		}
		return Progress{State: Waiting}, nil
	}
	if w.job.stop {
		w.job = nil
		return Progress{State: Failed, Why: "there is no space"}, nil
	}
	if w.job.left > 0 {
		w.job.left--
		return Progress{State: Running, Percent: 50}, nil
	}
	var n uint64
	ns := map[int]uint64{}
	for k, v := range w.in {
		ns[k] = v
	}
	if c.Old != "" {
		if i := w.index(c.Old); c.What == "replace" {
			delete(ns, i)
			fmt.Sscan(c.Device, &n)
			ns[w.index(c.New[0])] = n
		} else {
			delete(ns, i)
		}
	}
	w.label(ns)
	w.files = map[int]bool{}
	for k := range ns {
		w.files[k] = true
	}
	return Progress{State: Done}, nil
}
func (w *toy) End(*Pool, *Change) error { w.step(); return nil }

// members are the drives with a label, by their IDs.
func (w *toy) members() (out []string) {
	for i, d := range w.drives {
		if _, in := w.in[i]; in {
			out = append(out, strings.Join(strings.Fields(d.Model+" "+d.Serial), "_"))
		}
	}
	slices.Sort(out)
	return out
}

func changing(t *testing.T, vault ...bool) (*toy, *Manager) {
	w, m := newToy(t)
	w.drives = []Drive{drive(0), drive(1), drive(2), drive(3), drive(4)}
	w.label(map[int]uint64{1: 1, 2: 2})
	w.files = map[int]bool{1: true, 2: true}
	w.profile = "raid1"
	a := Args{From: "x"}
	if len(vault) > 0 {
		w.vault = map[string]bool{}
		w.cfg[0].FSType = "luks:btrfs"
		a.Key = luks.Secret(toyKey)
	}
	must(t, do(m, CmdImport, a))
	return w, m
}

// finish lets every change reach its end.
func finish(t *testing.T, m *Manager) (news []string) {
	t.Helper()
	for range 60 {
		n, err := m.Tick()
		must(t, err)
		news = append(news, n...)
		if m.changing("cache") == nil {
			return news
		}
	}
	t.Fatal("it never ends")
	return nil
}

// Every change, cut short at every single step, by a crash of the daemon or a power cut.
func TestChangeCut(t *testing.T) {
	want := map[Command][]string{CmdAdd: ids(1, 2, 3, 4), CmdReplace: ids(2, 3), CmdRemove: ids(1), CmdConvert: ids(1, 2)}
	args := map[Command]Args{
		CmdAdd: {Disks: []string{"SER0003", "SER0004"}}, CmdReplace: {Old: "SER0001", Disks: []string{"SER0003"}},
		CmdRemove: {Old: "SER0002", Profile: "single"}, CmdConvert: {Profile: "single"}}
	cuts, undone := 0, 0
	for c, a := range args {
		a.Name = "cache"
		for at := 1; ; at++ {
			ended := true
			for _, how := range []string{"crash", "crash, encrypted", "power cut", "power cut, encrypted"} {
				power := strings.HasPrefix(how, "power")
				w, m := changing(t)
				a := a
				if strings.Contains(how, "encrypted") {
					w, m = changing(t, true)
					a.Key = luks.Secret(toyKey)
				}
				p, err := m.Plan(c, a)
				must(t, err)
				func() {
					defer func() {
						if x := recover(); x != nil {
							if x != "cut" {
								panic(x)
							}
							ended = false
						}
					}()
					w.fuse = at
					must(t, m.Confirm(p.Token))
					finish(t, m)
				}()
				w.fuse = 0
				if ended {
					if !slices.Equal(w.members(), want[c]) {
						t.Fatalf("%s: %v", c, w.members())
					}
					continue
				}
				cuts++
				if power {
					clear(w.opened)
					if w.job != nil && c == CmdRemove {
						w.job = nil // Btrfs forgets this one
					}
				}
				m = New(w)
				if w.vault != nil && power {
					clear(w.vault)
					w.unlocked = ""
					refuses(t, m.Boot(true), "waits for its key")
					if err := do(m, CmdOpen, Args{Name: "cache", Key: luks.Secret(toyKey)}); err != nil {
						t.Fatalf("%s cut at %d (%s): %v", c, at, how, err)
					}
				} else if err := m.Boot(true); err != nil {
					t.Fatalf("%s cut at %d (%s): %v", c, at, how, err)
				}
				if m.changing("cache") != nil {
					finish(t, m)
				}
				var have []string
				for _, d := range w.stored[0].Drives {
					have = append(have, d.ID)
				}
				slices.Sort(have)
				for n := range w.vault {
					if !w.uses(n) {
						t.Fatalf("%s cut at %d (%s): %s is still unlocked", c, at, how, n)
					}
				}
				if !slices.Equal(have, w.members()) || w.stored[0].Change != nil {
					t.Fatalf("%s cut at %d (power %v): the settings say %v, the drives %v", c, at, power, have, w.members())
				}
				if !slices.Equal(have, want[c]) {
					if undone++; !slices.Equal(have, ids(1, 2)) {
						t.Fatalf("%s cut at %d: %v", c, at, have)
					}
				}
				ss, err := m.List()
				must(t, err)
				if s := ss[0]; s.Where == "" || len(s.Problems) > 0 || s.Degraded || s.Change != nil {
					t.Fatalf("%s cut at %d (power %v): %+v", c, at, power, s)
				}
			}
			if ended {
				if at < 5 {
					t.Errorf("%s has only %d steps", c, at)
				}
				break
			}
		}
	}
	if cuts < 60 || undone == 0 || undone > cuts/3 {
		t.Errorf("%d cuts, %d of them undid the change", cuts, undone)
	}
	t.Logf("%d cuts, %d of them undid the change", cuts, undone)
}

func TestChangeRules(t *testing.T) {
	w, m := changing(t)
	a := func(x Args) Args { x.Name = "cache"; return x }
	for _, x := range []struct {
		c    Command
		a    Args
		says string
	}{
		{CmdAdd, Args{}, "say which drives"},
		{CmdAdd, Args{Disks: []string{"NOPE"}}, "no connected disk"},
		{CmdAdd, Args{Disks: []string{"SER0003", "SER0003"}}, "named twice"},
		{CmdAdd, Args{Disks: []string{"SER0001"}}, "holds btrfs"},
		{CmdAdd, Args{Disks: []string{"SER0003"}, Profile: "raid10"}, "isn't possible with 3 drives"},
		{CmdAdd, Args{Disks: []string{"SER0003"}, Profile: "raid5"}, "isn't possible"},
		{CmdReplace, Args{Disks: []string{"SER0003"}}, "say which of its drives"},
		{CmdReplace, Args{Old: "SER0003", Disks: []string{"SER0004"}}, "say which of its drives"},
		{CmdReplace, Args{Old: "SER0001"}, "say which drives"},
		{CmdRemove, Args{}, "say which of its drives"},
		{CmdRemove, Args{Old: "SER0001"}, "Choose another profile, such as single"},
		{CmdConvert, Args{Profile: "raid1"}, "already"},
		{CmdConvert, Args{Profile: "raid1c3"}, "isn't possible with 2 drives"},
	} {
		if x.c == CmdReplace && x.a.Old == "SER0001" {
			x.says = "which drive takes its place"
		}
		refuses(t, do(m, x.c, a(x.a)), x.says)
	}
	w.used = 99e10
	refuses(t, do(m, CmdRemove, a(Args{Old: "SER0001", Profile: "single"})), "don't fit")
	w.used = 0
	p, err := m.Plan(CmdReplace, a(Args{Old: "SER0001", Disks: []string{"SER0003"}}))
	must(t, err)
	w.drives[3].On = []Device{{Node: "sdd1", Info: fsprobe.Info{Type: "xfs"}}} // somebody used it in between
	_ = p
	w.drives[3].On = nil
	must(t, m.Confirm(p.Token))
	refuses(t, do(m, CmdConvert, a(Args{Profile: "single"})), "being changed already")
	if o, err := m.Owner(func(id string) bool { return id == ids(3)[0] }); o != "cache" || err != nil {
		t.Error("the new drive isn't protected", o, err)
	}
	must(t, do(m, CmdClose, a(Args{})))
	if n, err := m.Tick(); len(n) > 0 || err != nil {
		t.Error("worked on a closed pool", n, err)
	}
	must(t, do(m, CmdOpen, a(Args{})))
	if n := finish(t, m); len(n) != 1 || !strings.Contains(n[0], "replacing Maker_Model_SER0001 with Maker_Model_SER0003 has ended") {
		t.Error(n)
	}
	if s := m.entry("cache").Scrub; !s.running() || s.By != "replace" {
		t.Error("the new drive isn't checked", s)
	}
	must(t, do(m, CmdScrubStop, a(Args{})))
	// One that fails leaves the pool as it was.
	must(t, do(m, CmdRemove, a(Args{Old: "SER0003", Profile: "single"})))
	w.job.stop = true
	if n := finish(t, m); len(n) != 1 || !strings.Contains(n[0], "no space") {
		t.Error(n)
	}
	ss, _ := m.List()
	if !strings.Contains(ss[0].Why, "no space") || len(w.stored[0].Drives) != 2 || ss[0].Where == "" {
		t.Errorf("%+v", ss[0])
	}
	w.broken = errors.New("the drive doesn't answer")
	refuses(t, do(m, CmdAdd, a(Args{Disks: []string{"SER0004"}})), "doesn't answer")
	w.broken = nil
	if m.changing("cache") != nil || len(w.stored[0].Drives) != 2 {
		t.Errorf("%+v", w.stored)
	}
}

func TestCreate(t *testing.T) {
	w, m := newToy(t)
	w.drives = []Drive{drive(0), drive(1), drive(2)}
	w.label(nil)
	two := []string{"SER0001", "SER0002"}
	for _, x := range []struct {
		a    Args
		says string
	}{
		{Args{Name: "disk1", Disks: two}, "needed for something else"},
		{Args{Name: "New", Disks: two}, "small letters"},
		{Args{Name: "mirror-a", FS: "zfs", Disks: two}, "doesn't allow"},
		{Args{Name: "new"}, "say which drives"},
		{Args{Name: "new", FS: "xfs", Disks: two}, "only possible on one"},
		{Args{Name: "new", FS: "zfs", Profile: "raidz1", Disks: two}, "at least 3"},
		{Args{Name: "new", FS: "btrfs", Profile: "raid5", Disks: two}, "can't be made here"},
		{Args{Name: "new", FS: "reiserfs", Disks: two}, "can't be made here"},
	} {
		refuses(t, do(m, CmdCreate, x.a), x.says)
	}
	p, err := m.Plan(CmdCreate, Args{Name: "new", Disks: two})
	must(t, err)
	if !strings.Contains(p.Steps[1], "raid1 btrfs") || len(p.Erases) != 0 || !strings.Contains(strings.Join(p.Risks, " "), "One drive may fail") {
		t.Errorf("%+v", p)
	}
	must(t, m.Confirm(p.Token))
	if len(w.stored) != 1 || w.stored[0].Profile != "raid1" || w.stored[0].UUID != "u" || w.opened["u"] != "/mnt/new" {
		t.Errorf("%+v %v", w.stored, w.opened)
	}
	refuses(t, do(m, CmdCreate, Args{Name: "new", Disks: []string{"SER0000"}}), "already")
}

func TestRoom(t *testing.T) {
	for _, x := range []struct {
		profile string
		sizes   []int64
		want    int64
	}{
		{"single", []int64{5, 10}, 15}, {"raid1", []int64{10, 10}, 10}, {"raid1", []int64{10, 4, 2}, 6}, {"raid1", []int64{10, 10, 10}, 15},
		{"raid1c3", []int64{10, 10, 10}, 10}, {"raid1c3", []int64{20, 10, 10, 10}, 15}, {"mirror", []int64{8, 10}, 8},
		{"raidz1", []int64{10, 10, 10}, 20}, {"raidz2", []int64{10, 10, 10, 12}, 20}, {"raid1", nil, 0},
	} {
		if got := room("", x.profile, x.sizes); got != x.want {
			t.Errorf("%s %v: %d, not %d", x.profile, x.sizes, got, x.want)
		}
	}
}

// A pool that was only found gives up its name with its drives, but not while a drive of it stays.
func TestCreateAgain(t *testing.T) {
	w, m := newToy(t)
	tree := fsprobe.Vdev{Type: "mirror", GUID: 9, Children: leaves(1, 2)}
	w.drives = []Drive{drive(0, zfs(1, 9, tree, 1, "")), drive(1, zfs(2, 9, tree, 1, "")), drive(2)}
	a := Args{Name: "tank", FS: "zfs", Disks: []string{"SER0000"}, Erase: []string{"SER0000"}}
	refuses(t, do(m, CmdCreate, a), "already")
	a.Disks, a.Profile = []string{"SER0000", "SER0001"}, "mirror"
	refuses(t, do(m, CmdCreate, a), "may be lost")
	a.Erase = a.Disks
	p, err := m.Plan(CmdCreate, a)
	must(t, err)
	if len(p.Erases) != 2 {
		t.Errorf("%+v", p)
	}
	refuses(t, do(m, CmdCreate, Args{Name: "tank", FS: "zfs", Disks: []string{"SER0002"}}), "already")
}
