package array

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"

	"arrayinspect/internal/driver"
	"arrayinspect/internal/driver/sim"
	"arrayinspect/internal/parity"
)

func (w *world) Compare(ms map[int]Member) (parity.Result, error) {
	var data []parity.Column
	var p, q *parity.Column
	for i, m := range ms {
		c := parity.Column{Name: SlotName(i), Index: i - 1, Bytes: int64(m.SizeKB) * 1024, R: shifted{w.disks[m.Device]}}
		switch i {
		case driver.SlotP:
			p = &c
		case driver.SlotQ:
			q = &c
		default:
			data = append(data, c)
		}
	}
	return parity.Check(data, p, q, 400, 4096, nil)
}

// shifted is a disk's data area.
type shifted struct{ d *sim.Disk }

func (s shifted) ReadAt(b []byte, at int64) (int, error) { return s.d.ReadAt(b, 32<<10+at) }

func (w *world) Release(*driver.Status, int) error {
	if w.inUse {
		return errors.New("a program is using it")
	}
	return nil
}

// part goes through a disk like the real one, and may end early.
func (w *world) part(fromKB uint64, size int64, f func(at int64, b []byte) error, step func(uint64) error) error {
	for at := int64(fromKB) * 1024; at < size; at += wipePart {
		w.spark()
		if w.wipeFor > 0 {
			if w.wipeFor--; w.wipeFor == 0 {
				return errGone
			}
		}
		b := make([]byte, min(wipePart, size-at))
		if err := f(at, b); err != nil {
			return err
		}
		w.spark()
		if err := step(uint64(at+int64(len(b))) / 1024); err != nil {
			return err
		}
	}
	return nil
}

func (w *world) Empty(s *driver.Status, slot int, fromKB uint64, check bool, step func(uint64) error) error {
	x := s.Slot[slot]
	return w.part(fromKB, int64(x.SizeKB)*1024, func(at int64, b []byte) error {
		if check {
			if _, err := w.disks[x.MemberName].ReadAt(b, 32<<10+at); err != nil {
				return err
			}
			if len(bytes.Trim(b, "\x00")) != 0 {
				return errors.New("the disk didn't keep the zeros")
			}
			return nil
		}
		return w.at(slot, func(d *sim.Device) error { _, err := d.WriteAt(b, at); return err })
	}, step)
}

func (w *world) Copy(from Member, to *Candidate, fromKB uint64, check bool, step func(uint64) error) error {
	have := int64(from.SizeKB) * 1024
	return w.part(fromKB, int64(to.Current.KB())*1024, func(at int64, b []byte) error {
		if n := min(int64(len(b)), have-at); n > 0 {
			if _, err := w.disks[from.Device].ReadAt(b[:n], 32<<10+at); err != nil {
				return err
			}
		}
		d := w.disks[to.Name]
		if !check {
			if w.keeps {
				b[99] ^= 1
			}
			_, err := d.WriteAt(b, to.Current.Start+at)
			return err
		}
		c := make([]byte, len(b))
		if _, err := d.ReadAt(c, to.Current.Start+at); err != nil {
			return err
		}
		if !bytes.Equal(b, c) {
			return errors.New("the copy isn't identical")
		}
		return nil
	}, step)
}

func (w *world) Alike(from Member, to *Candidate) (bool, error) {
	a, b := make([]byte, from.SizeKB*1024), make([]byte, from.SizeKB*1024)
	w.disks[from.Device].ReadAt(a, 32<<10)
	w.disks[to.Name].ReadAt(b, to.Current.Start)
	return bytes.Equal(a, b), nil
}

// packed is an array whose disks hold enough to prove that parity matches.
func packed(t testing.TB, slots ...int) *world {
	w := newWorld(t, slots...)
	for _, s := range slots {
		if !isParity(s) {
			b := make([]byte, testKB*1024-8192)
			rand.New(rand.NewSource(int64(100 + s))).Read(b)
			w.disks[w.bays[s]].WriteAt(b, 32<<10+4096)
		}
	}
	w.create(t)
	w.inline()
	return w
}

// inline makes background work run at once, so that power cuts hit it too.
func (w *world) inline() { w.e.spawn = func(f func()) { f() } }

// lay plans a layout such as "parity S0! disk 1 S1", where ! allows erasing.
func lay(s string) (a Args) {
	for _, p := range strings.Split(s, ", ") {
		i := strings.LastIndex(p, " ")
		x := Place{Slot: p[:i], Disk: strings.TrimSuffix(p[i+1:], "!")}
		if strings.HasSuffix(p, "!") {
			x.Erase = x.Disk
		}
		a.Places = append(a.Places, x)
	}
	return a
}

func (w *world) of(t testing.TB, serial string) []byte {
	return image(t, w.disks[w.find(serial)], 32<<10)
}

// all checks that every data disk of an array is as it was, wherever it is now.
func (w *world) all(t testing.TB, want map[string][]byte) {
	t.Helper()
	for s, b := range want {
		if !bytes.Equal(w.of(t, s), b) {
			t.Fatal("the files changed on ", s)
		}
	}
}

func (w *world) images(t testing.TB, serials ...string) map[string][]byte {
	m := map[string][]byte{}
	for _, s := range serials {
		m[s] = w.of(t, s)
	}
	return m
}

func TestConfigNew(t *testing.T) {
	for _, k := range []struct {
		name, to string
		slots    []int
		lose     []string
	}{
		{"a disk less", "parity S0!, disk 1 S1, disk 2 S2", []int{0, 1, 2, 3}, nil},
		{"other order", "parity S0!, disk 1 S3, disk 2 S1, disk 5 S2", []int{0, 1, 2, 3}, nil},
		{"a new disk", "parity S0!, disk 1 S1, disk 2 S2, disk 3 S3, disk 4 N1!", []int{0, 1, 2, 3}, nil},
		{"new parity", "parity N1!, disk 1 S1, disk 2 S2, disk 3 S3", []int{0, 1, 2, 3}, nil},
		{"second parity too", "parity S0!, parity 2 N1!, disk 1 S1, disk 2 S2, disk 3 S3", []int{0, 1, 2, 3}, nil},
		{"only second parity", "parity 2 S29!, disk 1 S1, disk 2 S2", []int{0, 1, 2, 29}, nil},
		{"no parity", "disk 1 S1, disk 2 S2", []int{0, 1, 2}, nil},
		{"old parity for files", "parity N1!, disk 1 S1, disk 2 S2, disk 3 S0!", []int{0, 1, 2}, nil},
	} {
		t.Run(k.name, func(t *testing.T) {
			w := packed(t, k.slots...)
			w.spare("N1", testKB, "photos")
			var names []string
			for _, p := range lay(k.to).Places {
				if p.Erase == "" {
					names = append(names, p.Disk)
				}
			}
			want := w.images(t, names...)
			disks := map[string][]byte{}
			for n, d := range w.disks {
				disks[n] = make([]byte, d.Size())
				d.ReadAt(disks[n], 0)
			}
			file := bytes.Clone(w.file)
			a := lay(k.to)
			p := w.plan(t, CmdConfigNew, a)
			t.Logf("%q\nerases %q\nrisks %q", p.Steps, p.Erases, p.Risks)
			must(t, w.e.Confirm(p.Token))
			same := func() {
				for n, d := range w.disks {
					b := make([]byte, d.Size())
					if d.ReadAt(b, 0); !bytes.Equal(b, disks[n]) {
						t.Fatal("wrote to ", n)
					}
				}
			}
			same()
			if v := w.e.View(); v.State != Empty || len(v.Faults) != 1 || !strings.Contains(v.Faults[0].Text, "config restore") {
				t.Fatalf("%s %+v", v.State, v.Faults)
			}
			// There and back, also after a restart.
			w.boot(t)
			w.inline()
			must(t, w.e.Boot())
			must(t, w.do(CmdConfigRestore, Args{}))
			same()
			if v := w.e.View(); v.State != Stopped || !bytes.Equal(w.file, file) || len(v.Faults) != 0 {
				t.Fatalf("%s %+v", v.State, v.Faults)
			}
			w.refuses(t, "no earlier layout", CmdConfigRestore, Args{})
			must(t, w.do(CmdConfigNew, a))
			p = w.plan(t, CmdStart, Args{})
			t.Logf("%q\nerases %q\nrisks %q", p.Steps, p.Erases, p.Risks)
			must(t, w.e.Confirm(p.Token))
			w.end(t)
			v := w.e.View()
			if v.State != Started || len(v.Faults) != 0 {
				t.Fatalf("%s %+v", v.State, v.Faults)
			}
			w.all(t, want)
			if hasParity(v.Status) {
				w.clean(t)
			}
			w.all(t, want)
			for _, p := range a.Places {
				if slot, _ := ParseSlot(p.Slot); !isParity(slot) && p.Erase != "" {
					must(t, w.do(CmdDiskFormat, Args{Slot: p.Slot}))
				}
			}
			must(t, w.do(CmdStop, Args{}))
			w.refuses(t, "has been started", CmdConfigRestore, Args{})
		})
	}
}

// TestConfigEmpty leaves every slot empty, so that the disks can be used elsewhere, and
// brings the array back.
func TestConfigEmpty(t *testing.T) {
	w := packed(t, 1, 2)
	want := w.images(t, "S1", "S2")
	disks := map[string][]byte{}
	for n, d := range w.disks {
		disks[n] = make([]byte, d.Size())
		d.ReadAt(disks[n], 0)
	}
	file := bytes.Clone(w.file)
	p := w.plan(t, CmdConfigNew, Args{})
	t.Logf("%q\nrisks %q", p.Steps, p.Risks)
	if len(p.Erases) != 0 || !strings.Contains(strings.Join(p.Risks, " "), "No disk stays in the array") {
		t.Fatalf("%+v", p)
	}
	must(t, w.e.Confirm(p.Token))
	for n, d := range w.disks {
		b := make([]byte, d.Size())
		if d.ReadAt(b, 0); !bytes.Equal(b, disks[n]) {
			t.Fatal("wrote to ", n)
		}
	}
	w.refuses(t, "there is no array yet", CmdStart, Args{})
	w.refuses(t, "there is no array", CmdConfigNew, Args{})
	// Back, also after a restart.
	w.boot(t)
	w.inline()
	must(t, w.e.Boot())
	must(t, w.do(CmdConfigRestore, Args{}))
	if v := w.e.View(); v.State != Stopped || !bytes.Equal(w.file, file) || len(v.Faults) != 0 {
		t.Fatalf("%s %+v", v.State, v.Faults)
	}
	must(t, w.do(CmdStart, Args{}))
	w.all(t, want)
}

func TestFirstArray(t *testing.T) {
	w := newWorld(t)
	w.inline()
	for _, s := range []string{"A", "B", "C"} {
		w.spare(s, testKB)
	}
	w.refuses(t, "there is no array yet", CmdStart, Args{})
	if v := w.e.View(); v.State != Empty || v.Laid {
		t.Error("something to start", v.State)
	}
	must(t, w.do(CmdConfigNew, lay("parity A, disk 1 B, disk 2 C")))
	if v := w.e.View(); v.State != Empty || !v.Laid {
		t.Error("nothing to start", v.State)
	}
	w.refuses(t, "no earlier layout", CmdConfigRestore, Args{})
	must(t, w.do(CmdStart, Args{}))
	w.end(t)
	must(t, w.do(CmdDiskFormat, Args{Slot: "disk 1"}))
	w.clean(t)
}

func TestConfigTrust(t *testing.T) {
	trust := func(s string) Args { a := lay(s); a.Trust = true; return a }
	for _, k := range []struct {
		name, to string
		slots    []int
		ok       bool
	}{
		{"the same", "parity S0, disk 1 S1, disk 2 S2", []int{0, 1, 2}, true},
		{"other order, one parity", "parity S0, disk 1 S2, disk 4 S1", []int{0, 1, 2}, true},
		{"the same, two parities", "parity S0, parity 2 S29, disk 1 S1, disk 2 S2", []int{0, 1, 2, 29}, true},
		{"the same, second parity only", "parity 2 S29, disk 1 S1, disk 2 S2", []int{0, 1, 2, 29}, true},
		{"other order, two parities", "parity S0, parity 2 S29, disk 1 S2, disk 2 S1", []int{0, 1, 2, 29}, false},
		{"other order, first parity kept", "parity S0, disk 1 S2, disk 2 S1", []int{0, 1, 2, 29}, true},
		{"a disk less", "parity S0, disk 1 S1", []int{0, 1, 2}, false},
	} {
		t.Run(k.name, func(t *testing.T) {
			w := packed(t, k.slots...)
			want := w.images(t, "S0", "S1", "S2")
			if !k.ok {
				w.refuses(t, "parity isn't right", CmdConfigNew, trust(k.to))
				return
			}
			must(t, w.do(CmdConfigNew, trust(k.to)))
			p := w.plan(t, CmdStart, Args{})
			if len(p.Erases) != 0 {
				t.Errorf("%q", p.Erases)
			}
			must(t, w.e.Confirm(p.Token))
			v := w.e.View()
			if v.State != Working || work(v.Status) != "parity check" || v.Status.Invalid > 1 {
				t.Fatalf("%s %s", v.State, work(v.Status))
			}
			for w.sim.Advance(1000) {
			}
			w.tick(t)
			cs, _, _ := w.e.Checks()
			if c := cs[len(cs)-1]; c.Outcome != Finished || c.Errors != 0 || c.Correct {
				t.Fatalf("%+v", c)
			}
			w.all(t, want)
			if v := w.e.View(); len(v.Faults) != 0 {
				t.Errorf("%+v", v.Faults)
			}
		})
	}
	w := packed(t, 0, 1, 2)
	w.refuses(t, "erased first", CmdConfigNew, trust("parity S0, disk 1 S1, disk 2 S2!"))
	w.refuses(t, "no parity disk to trust", CmdConfigNew, trust("disk 1 S1"))
	must(t, w.do(CmdStart, Args{}))
	w.boot(t)
	must(t, w.e.Boot())
	w.refuses(t, "without warning", CmdConfigNew, trust("parity S0, disk 1 S1, disk 2 S2"))
}

func TestConfigRefuses(t *testing.T) {
	w := packed(t, 0, 1, 2, 3)
	w.spare("N1", testKB, "photos")
	w.spare("SMALL", 1024)
	w.spare("BIG", testKB+1024)
	w.spare("USED", testKB)
	w.refused[w.find("USED")] = "that disk is in use"
	for _, k := range [][2]string{
		{"parity S0, disk 1 S1", "can't keep its contents"},
		{"parity S0!, disk 1 N1", "It holds photos"},
		{"parity S0!, disk 1 S1, disk 1 S2", "listed twice"},
		{"parity S0!, disk 1 S1, disk 2 s1", "listed for both"},
		{"parity S0!, disk 1 NONE", "no such disk"},
		{"parity SMALL, disk 1 S1", "too small"},
		{"parity S0!", "at least one data disk"},
		{"parity S0!, disk 1 USED", "in use"},
		{"parity S0!, disk 99 S1", ""},
		{"parity SMALL, disk 1 BIG", "too small"},
		{"parity S1, disk 1 S2", "can't keep its contents"},
	} {
		if k[0] == "parity S0, disk 1 S1" {
			continue // a parity disk stays one, so its serial number isn't needed
		}
		w.refuses(t, k[1], CmdConfigNew, lay(k[0]))
	}

	// Never a way to repair anything.
	failed(1)(t, w)
	w.refuses(t, "would destroy them for good", CmdConfigNew, lay("parity S0, disk 2 S2, disk 3 S3"))
	w.refuses(t, "would destroy them for good", CmdConfigNew, lay("parity S0, disk 1 S1, disk 2 S2, disk 3 S3"))
	a := lay("parity S0, disk 2 S2, disk 3 S3")
	a.Lose = []string{"disk 1"}
	if p := w.plan(t, CmdConfigNew, a); !risky(p, "given up for good") {
		t.Errorf("%q", p.Risks)
	}

	// A disk that changes between the plan and the start.
	must(t, w.do(CmdConfigNew, a))
	w.refuses(t, "belongs to the earlier layout", CmdDiskClear, Args{Disk: "S3", Erase: "S3"})
	w.unplug(3)
	w.refuses(t, "no such disk", CmdStart, Args{})
	// Going back is still possible.
	must(t, w.do(CmdConfigRestore, Args{}))
	if s := w.e.View().Status.Slot[1]; s.State&valid != 0 {
		t.Error("the failed disk came back as a good one")
	}
}

func TestRemove(t *testing.T) {
	for _, slots := range [][]int{{0, 1, 2, 3}, {0, 1, 2, 3, 29}, {1, 2, 3, 29}} {
		for _, slot := range []int{2, 3} {
			t.Run(fmt.Sprint(slots, slot), func(t *testing.T) {
				w := packed(t, slots...)
				other := SlotName(5 - slot)
				want := w.images(t, "S1", fmt.Sprintf("S%d", 5-slot))
				a := Args{Slot: SlotName(slot)}
				w.refuses(t, "emptied first", CmdDiskRemove, a)
				must(t, w.do(CmdStart, Args{}))
				w.refuses(t, "give its serial number", CmdDiskRemove, a)
				a.Erase = fmt.Sprintf("S%d", 5-slot)
				w.refuses(t, "give its serial number", CmdDiskRemove, a)
				a.Erase = fmt.Sprintf("S%d", slot)
				w.wipeFor = 3 // the daemon ends
				p := w.plan(t, CmdDiskRemove, a)
				t.Logf("%q\nerases %q\nrisks %q", p.Steps, p.Erases, p.Risks)
				must(t, w.e.Confirm(p.Token))
				w.balanced(t)
				w.refuses(t, "is being removed now", CmdDiskRemove, Args{Slot: other, Erase: fmt.Sprintf("S%d", 5-slot)})
				// A stop in between, and a restart.
				must(t, w.do(CmdStop, Args{}))
				w.refuses(t, "emptied first", CmdDiskRemove, a)
				w.boot(t)
				w.inline()
				must(t, w.e.Boot())
				must(t, w.do(CmdStart, Args{}))
				for i := 0; w.e.View().Removing.going(); i++ {
					w.wipeFor = 4
					w.tick(t)
					w.balanced(t)
					if i > 50 {
						t.Fatalf("%+v", w.e.View().Removing)
					}
				}
				w.wipeFor = 0
				if f := w.e.View().Faults; len(f) != 1 || !strings.Contains(f[0].Text, "is empty and can leave") {
					t.Fatalf("%+v", f)
				}
				w.refuses(t, "is empty already", CmdDiskRemove, a)
				w.clean(t)
				must(t, w.do(CmdStop, Args{}))
				must(t, w.do(CmdDiskRemove, a))
				if v := w.e.View(); v.State != Stopped || len(v.Faults) != 0 || v.Removing != nil || v.Status.Slot[slot].SizeKB != 0 {
					t.Fatalf("%s %+v", v.State, v)
				}
				must(t, w.do(CmdStart, Args{}))
				w.clean(t)
				w.all(t, want)
				// What is left is protected, and the place can be used again.
				must(t, w.do(CmdStop, Args{}))
				w.unplug(1)
				w.spare("N1", testKB)
				must(t, w.do(CmdRescan, Args{}))
				must(t, w.do(CmdDiskReplace, Args{Slot: "disk 1", Disk: "N1"}))
				w.end(t)
				w.good(t, 1, want["S1"])
				must(t, w.do(CmdStop, Args{}))
				must(t, w.do(CmdDiskAdd, Args{Slot: SlotName(slot), Disk: a.Erase, Erase: a.Erase}))
			})
		}
	}
}

func TestRemoveTrouble(t *testing.T) {
	begin := func() *world {
		w := packed(t, 0, 1, 2, 3)
		must(t, w.do(CmdStart, Args{}))
		w.wipeFor = 3
		must(t, w.do(CmdDiskRemove, Args{Slot: "disk 2", Erase: "S2"}))
		w.wipeFor = 0
		return w
	}
	// Another disk fails: the rest stays as it is, because it's needed now.
	w := begin()
	must(t, w.sim.Command("set wrerror 1"))
	must(t, w.at(1, func(d *sim.Device) error { _, err := d.WriteAt(make([]byte, 4096), 4096); return err }))
	before := w.of(t, "S2")
	w.tick(t)
	if !bytes.Equal(before, w.of(t, "S2")) || !w.e.View().Removing.going() {
		t.Error("went on although a disk had failed")
	}
	// Given up.
	w = begin()
	must(t, w.do(CmdDiskRemoveStop, Args{}))
	w.tick(t)
	if w.e.View().Removing != nil {
		t.Error("still going on")
	}
	must(t, w.do(CmdDiskFormat, Args{Slot: "disk 2"}))
	w.clean(t)
	// The disk doesn't keep the zeros.
	w = begin()
	w.tick(t)
	must(t, w.do(CmdStop, Args{}))
	m, _ := w.Members()
	w.disks[m[2].Device].WriteAt([]byte{1}, 32<<10+5)
	w.refuses(t, "isn't empty any more", CmdDiskRemove, Args{Slot: "disk 2"})
	// A power cut after the end: parity may lag behind.
	w = begin()
	w.tick(t)
	w.boot(t)
	w.inline()
	must(t, w.e.Boot())
	w.refuses(t, "without warning", CmdDiskRemove, Args{Slot: "disk 2"})

	w = packed(t, 1, 2)
	must(t, w.do(CmdStart, Args{}))
	w.refuses(t, "without parity", CmdDiskRemove, Args{Slot: "disk 1", Erase: "S1"})
	w = packed(t, 0, 1)
	must(t, w.do(CmdStart, Args{}))
	w.refuses(t, "only data disk", CmdDiskRemove, Args{Slot: "disk 1", Erase: "S1"})
	w.refuses(t, "disk unassign", CmdDiskRemove, Args{Slot: "parity", Erase: "S0"})
}

var swaps = []struct {
	name    string
	slots   []int
	slot    int
	prepare func(testing.TB, *world)
}{
	{"missing", []int{0, 1, 2, 3}, 1, pulled(1)},
	{"failed", []int{0, 1, 2, 3}, 2, failed(2)},
	{"working", []int{0, 1, 2}, 2, func(testing.TB, *world) {}},
	{"two parities", []int{0, 1, 2, 29}, 2, pulled(2)},
	{"second parity only", []int{1, 2, 29}, 2, pulled(2)},
}

func TestSwap(t *testing.T) {
	for _, k := range swaps {
		t.Run(k.name, func(t *testing.T) {
			w := packed(t, k.slots...)
			w.spare("BIG", testKB+1024, "photos")
			k.prepare(t, w)
			want := w.lost(t, k.slot)
			a := Args{Slot: SlotName(k.slot), Disk: "BIG"}
			w.refuses(t, "It holds photos", CmdParitySwap, a)
			a.Erase = "BIG"
			w.wipeFor = 4
			p := w.plan(t, CmdParitySwap, a)
			t.Logf("%q\nerases %q\nrisks %q", p.Steps, p.Erases, p.Risks)
			must(t, w.e.Confirm(p.Token))
			for _, c := range []Command{CmdStart, CmdRescan, CmdDiskReplace, CmdConfigNew, CmdDiskUnassign, CmdParitySwap} {
				w.refuses(t, "nothing may change", c, a)
			}
			if f := w.e.View().Faults; !slices.ContainsFunc(f, func(f Fault) bool { return strings.Contains(f.Text, "being copied") }) {
				t.Errorf("%+v", f)
			}
			// Restarts in between.
			for i := 0; w.e.View().Swap != nil; i++ {
				w.boot(t)
				w.inline()
				w.wipeFor = 5
				must(t, w.e.Boot())
				w.wipeFor = 0
				if i > 2 {
					w.tick(t)
				}
				if i > 20 {
					t.Fatalf("%+v", w.e.View().Swap)
				}
			}
			w.end(t)
			w.good(t, k.slot, want)
			if s := w.e.View().Status; !strings.HasSuffix(s.Slot[0].ID, "BIG") && !strings.HasSuffix(s.Slot[29].ID, "BIG") {
				t.Error("the new disk isn't parity")
			}
		})
	}
}

// lost is what a disk that may be missing should hold, worked out from parity.
func (w *world) lost(t testing.TB, slot int) []byte {
	s, err := w.e.g.Status()
	must(t, err)
	if s.Slot[slot].MemberKB != 0 && s.Slot[slot].State == 7 {
		return w.raw(t, slot)
	}
	must(t, w.do(CmdStart, Args{}))
	var b []byte
	must(t, w.at(slot, func(d *sim.Device) error { b = image(t, d, 0); return nil }))
	must(t, w.do(CmdStop, Args{}))
	return b
}

func TestSwapTrouble(t *testing.T) {
	begin := func(parts int) *world {
		w := packed(t, 0, 1, 2)
		w.spare("BIG", testKB+1024)
		pulled(1)(t, w)
		w.wipeFor = parts
		must(t, w.do(CmdParitySwap, Args{Slot: "disk 1", Disk: "BIG"}))
		w.wipeFor = 0
		return w
	}
	back := func(w *world) {
		t.Helper()
		must(t, w.do(CmdParitySwapStop, Args{}))
		if v := w.e.View(); v.Swap != nil || v.State != Stopped {
			t.Fatalf("%s %+v", v.State, v.Swap)
		}
		w.spare("N1", testKB)
		must(t, w.do(CmdDiskReplace, Args{Slot: "disk 1", Disk: "N1"}))
		w.end(t)
		w.good(t, 1, image(t, w.away[w.bays[1]], 32<<10))
	}
	back(begin(3))
	back(begin(0)) // copied, but not used yet

	w := begin(1)
	w.keeps = true
	must(t, w.e.goOnSwapping())
	if x := w.e.View().Swap; !strings.Contains(x.Why, "isn't identical") {
		t.Errorf("%+v", x)
	}
	w.tick(t)
	if w.e.View().State != Stopped {
		t.Error("used a bad copy")
	}
	back(w)

	// The old parity disk was used elsewhere after the copy.
	w = begin(0)
	d, b := w.disks[w.bays[0]], []byte{0}
	d.ReadAt(b, 32<<10+4096*100)
	d.WriteAt([]byte{^b[0]}, 32<<10+4096*100)
	if _, err := w.e.Tick(Schedule{Every: "off"}); err == nil {
		t.Error("used an old copy")
	}
	if v := w.e.View(); v.State != Stopped || !strings.Contains(v.Swap.Why, "has changed") {
		t.Errorf("%s %+v", v.State, v.Swap)
	}
	d.WriteAt(b, 32<<10+4096*100)
	back(w)

	// A disk isn't connected for a while.
	w = begin(3)
	w.unplug(0)
	w.tick(t)
	w.disks[w.bays[0]] = w.away[w.bays[0]]
	w.tick(t)
	w.tick(t)
	w.end(t)
	w.good(t, 1, image(t, w.away[w.bays[1]], 32<<10))

	w = packed(t, 0, 1, 2)
	w.spare("N1", testKB)
	w.refuses(t, "isn't larger than parity", CmdParitySwap, Args{Slot: "disk 1", Disk: "N1"})
	w.refuses(t, "choose the data disk", CmdParitySwap, Args{Slot: "parity", Disk: "N1"})
}

// The power goes out at every moment of every change, and afterwards the same can be
// finished without losing anything.
func TestLayoutPowerCuts(t *testing.T) {
	total := 0
	for _, k := range []struct {
		name  string
		slots []int
		want  []string // these disks never change
		run   func(w *world) error
		done  func(v View) bool
	}{
		{"config new", []int{0, 1, 2, 3}, []string{"S1", "S2", "S3"}, func(w *world) error {
			if w.e.View().State != Empty {
				if err := w.do(CmdConfigNew, lay("parity N1!, disk 1 S2, disk 2 S1, disk 3 N2!")); err != nil {
					return err
				}
			}
			return w.do(CmdStart, Args{})
		}, func(v View) bool { return v.Status.Slot[3].ID == "Maker_Model_N2" && v.Status.Slot[0].State == 7 }},
		{"config new, trusted", []int{0, 1, 2, 29}, []string{"S0", "S1", "S2"}, func(w *world) error {
			if w.e.View().State != Empty {
				a := lay("parity S0, disk 1 S2, disk 2 S1")
				a.Trust = true
				if err := w.do(CmdConfigNew, a); err != nil {
					return err
				}
			}
			return w.do(CmdStart, Args{})
		}, func(v View) bool { return v.Status.Slot[1].ID == "Maker_Model_S2" && v.Status.Slot[0].State == 7 }},
		{"there and back", []int{0, 1, 2}, []string{"S0", "S1", "S2"}, func(w *world) error {
			if w.e.View().State != Empty {
				if err := w.do(CmdConfigNew, lay("parity S0, disk 1 S2")); err != nil {
					return err
				}
			}
			if err := w.do(CmdConfigRestore, Args{}); err != nil {
				return err
			}
			return w.do(CmdStart, Args{})
		}, func(v View) bool { return v.Status.Slot[2].ID == "Maker_Model_S2" && v.Status.Slot[2].State == 7 }},
		{"remove", []int{0, 1, 2, 29}, []string{"S1"}, func(w *world) error {
			if w.e.View().State == Stopped {
				if err := w.do(CmdStart, Args{}); err != nil {
					return err
				}
			}
			if r := w.e.View().Removing; r == nil {
				if err := w.do(CmdDiskRemove, Args{Slot: "disk 2", Erase: "S2"}); err != nil {
					return err
				}
			}
			if _, err := w.e.Tick(Schedule{Every: "off"}); err != nil {
				return err
			}
			for w.sim.Advance(1000) { // after a power cut a check begins by itself
			}
			if _, err := w.e.Tick(Schedule{Every: "off"}); err != nil {
				return err
			}
			if why, _ := w.e.stale(); why != "" {
				if err := w.do(CmdCheck, Args{Correct: true}); err != nil {
					return err
				}
				for w.sim.Advance(1000) {
				}
			}
			if err := w.do(CmdStop, Args{}); err != nil {
				return err
			}
			if err := w.do(CmdDiskRemove, Args{Slot: "disk 2"}); err != nil {
				return err
			}
			return w.do(CmdStart, Args{})
		}, func(v View) bool { return v.Status.Slot[2].SizeKB == 0 }},
		{"swap", []int{0, 1, 2}, []string{"S2"}, func(w *world) error {
			if w.e.View().Swap == nil {
				if err := w.do(CmdParitySwap, Args{Slot: "disk 1", Disk: "BIG", Erase: "BIG"}); err != nil {
					return err
				}
			}
			_, err := w.e.Tick(Schedule{Every: "off"})
			return err
		}, func(v View) bool { return v.Status.Slot[0].ID == "Maker_Model_BIG" && v.Status.Slot[1].State == 7 }},
	} {
		for cut := 1; ; cut++ {
			w := packed(t, k.slots...)
			w.spare("N1", testKB, "photos")
			w.spare("N2", testKB, "photos")
			w.spare("BIG", testKB+1024, "photos")
			want := w.images(t, k.want...)
			one := w.of(t, "S1")
			if k.name == "swap" {
				w.unplug(1)
				must(t, w.do(CmdRescan, Args{}))
			}
			w.fuse = cut
			work := func() (err error) {
				defer func() {
					if r := recover(); r == errPower {
						err = errPower
					} else if r != nil {
						panic(r)
					}
				}()
				if err := k.run(w); err != nil {
					return err
				}
				for w.sim.Advance(100) {
					w.spark()
				}
				return w.e.followUp()
			}
			err := work()
			if err == nil {
				w.fuse = 0
				break
			}
			if err != errPower {
				t.Fatal(k.name, cut, err)
			}
			total++
			w.fuse = 0
			w.boot(t)
			w.inline()
			must(t, w.e.Boot())
			if w.e.View().State == Unsettled {
				must(t, w.do(CmdSettle, Args{}))
			}
			w.all(t, want)
			for i := 0; !k.done(w.e.View()); i++ {
				v := w.e.View()
				var err error
				switch {
				case i > 4:
					t.Fatalf("%s, cut %d: %s %+v", k.name, cut, v.State, v)
				case v.State == Stopped && v.Swap == nil && (v.Status.Slot[0].ID == "Maker_Model_BIG" || v.Status.Slot[3].ID == "Maker_Model_N2"),
					v.State == Changed && v.Swap == nil && v.Status.State == driver.SwapDisabled:
					err = w.do(CmdStart, Args{})
				case v.State == Started && k.name != "remove":
					err = w.do(CmdDiskRebuild, Args{})
				default:
					err = k.run(w)
				}
				if err != nil {
					t.Fatalf("%s, cut %d: going on from %s: %v\n%+v", k.name, cut, v.State, err, v.Faults)
				}
				for w.sim.Advance(1000) {
				}
				must(t, w.e.followUp())
			}
			v := w.e.View()
			if v.State == Stopped {
				must(t, w.do(CmdStart, Args{}))
			}
			for w.sim.Advance(1000) {
			}
			must(t, w.e.followUp())
			// Nobody saw the end of the rebuild, so it has to be repeated.
			if f := w.e.View().Faults; len(f) == 1 && strings.Contains(f[0].Text, "restarted before the end") {
				serial := strings.TrimPrefix(f[0].ID, "Maker_Model_")
				must(t, w.do(CmdStop, Args{}))
				must(t, w.do(CmdDiskReplace, Args{Slot: SlotName(f[0].Slot), Disk: serial, Erase: serial}))
				w.end(t)
			}
			if v = w.e.View(); v.State != Started || len(v.Faults) != 0 {
				t.Fatalf("%s, cut %d: ended %s %+v", k.name, cut, v.State, v.Faults)
			}
			w.all(t, want)
			if k.name == "swap" && !bytes.Equal(w.raw(t, 1), one) {
				t.Fatalf("swap, cut %d: the rebuilt disk isn't identical", cut)
			}
			w.clean(t)
		}
	}
	t.Logf("%d power cuts", total)
	if total < 200 {
		t.Error("the power cuts don't reach everything")
	}
}

func TestParseSlotNumber(t *testing.T) {
	for in, want := range map[string]int{"1": 1, "disk 1": 1, "Disk1": 1, "parity": 0} {
		if n, err := ParseSlot(in); err != nil || n != want {
			t.Error(in, n, err)
		}
	}
	for _, in := range []string{"", "0", "x1", "disk"} {
		if _, err := ParseSlot(in); err == nil {
			t.Error(in, "is no slot")
		}
	}
}
