package array

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"math/rand"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"arrayinspect/internal/driver"
	"arrayinspect/internal/driver/sim"
	"arrayinspect/internal/parttable"
	"arrayinspect/internal/superblock"
)

// spares is the part of the test computer that replacing disks needs. Its data
// disks have a toy filesystem: the first block says how large it is.
type spares struct {
	notes   []byte
	serials map[string]string   // of the disks that aren't in newWorld's bays
	holds   map[string][]string // what is on them
	refused map[string]string
	writers bool // a program is writing to every disk
	damaged bool // the filesystem check finds something
	checked int
	parted  map[string]parttable.Layout // partitions we made
	wipeFor int                         // the daemon ends after this many parts of a clearing; 0 is never
	keeps   bool                        // a disk keeps something in spite of the zeros
	dark    bool                        // the power has gone out
	fuse    int                         // the power goes out at this many sparks from now
}

var toy = []byte("TOY FILESYSTEM ")

func header(kb uint64) []byte {
	b := make([]byte, 4096)
	copy(b, fmt.Sprintf("%s%d\n", toy, kb))
	return b
}

func format(d *sim.Disk, slot int) {
	d.WriteAt(header(testKB), 32<<10)
	b := make([]byte, 4096)
	rnd := rand.New(rand.NewSource(int64(slot)))
	for _, n := range []int64{1, 2, 77, 300, testKB/4 - 1} {
		rnd.Read(b)
		d.WriteAt(b, 32<<10+n*4096)
	}
}

// spark is a moment at which the power may go out.
func (w *world) spark() {
	if w.fuse > 0 {
		if w.fuse--; w.fuse == 0 {
			w.dark = true
			panic(errPower)
		}
	}
}

func (w *world) spare(serial string, kb int64, holds ...string) {
	if w.serials == nil {
		w.serials, w.holds, w.refused = map[string]string{}, map[string][]string{}, map[string]string{}
	}
	n := "new" + serial
	w.serials[n], w.holds[n], w.disks[n] = serial, holds, sim.NewDisk(kb*1024+64*512)
	w.disks[n].WriteAt(bytes.Repeat([]byte{0xee}, 4096), 32<<10+8*4096) // something that must go
}

func (w *world) serial(name string) string {
	for s, n := range w.bays {
		if n == name {
			return fmt.Sprintf("S%d", s)
		}
	}
	return w.serials[name]
}

func (w *world) find(serial string) string {
	for n := range w.disks {
		if s := w.serial(n); s != "" && strings.EqualFold(s, serial) {
			return n
		}
	}
	return ""
}

func dataKB(d *sim.Disk) uint64 { return uint64(d.Size()-64*512) / 4096 * 4 }

// filed matches the array file with the connected disks, as the real one does.
func (w *world) filed() (map[int]Member, bool) {
	sb, err := superblock.Parse(w.file)
	if err != nil {
		return nil, false
	}
	m := map[int]Member{}
	for _, d := range sb.Assigned() {
		if n := w.find(strings.TrimPrefix(d.ID, "Maker_Model_")); n != "" {
			m[d.Slot] = Member{Device: n, OffsetKB: 32, SizeKB: d.SizeKB, ID: d.ID}
		}
	}
	return m, true
}

func (w *world) Find(serial string) (*Candidate, error) {
	w.looked++
	n := w.find(strings.TrimPrefix(serial, "Maker_Model_"))
	if n == "" {
		return nil, errors.New("no such disk")
	}
	serial = w.serial(n)
	d := w.disks[n]
	c := &Candidate{Name: n, Model: "Maker Model", Serial: serial, ID: "Maker_Model_" + serial, Bytes: d.Size(), Holds: w.holds[n],
		Layouts: parttable.Layouts(d.Size(), 512), Same: func(id string) bool { return id == "Maker_Model_"+serial }}
	if w.serials[n] == "" { // one of the first disks: formatted, and without a real partition table
		c.Holds, c.Current = []string{"a partition with toy"}, &parttable.Layout{Kind: "mbr", Start: 32 << 10, Bytes: d.Size() - 32<<10}
	}
	if l, ok := w.parted[n]; ok {
		c.Current = &l
		b := make([]byte, 64<<10)
		d.ReadAt(b, l.Start)
		c.Bare = len(bytes.Trim(b, "\x00")) == 0
	}
	if c.Current != nil {
		b := make([]byte, len(toy))
		d.ReadAt(b, c.Current.Start)
		c.Usable = bytes.Equal(b, toy)
	}
	if r := w.refused[n]; r != "" {
		c.Refuse = []string{r}
	}
	return c, nil
}

func (w *world) Prepare(c *Candidate, l parttable.Layout) (Member, error) {
	w.spark()
	d := w.disks[c.Name]
	if l.Kind != "" {
		if err := parttable.Write(d, d.Size(), 512, l); err != nil {
			return Member{}, err
		}
		w.holds[c.Name] = []string{"a partition"}
		if w.parted == nil {
			w.parted = map[string]parttable.Layout{}
		}
		w.parted[c.Name] = l
	}
	w.spark()
	return Member{Device: c.Name, OffsetKB: 32, SizeKB: l.KB(), ID: c.ID}, nil
}

func (w *world) at(slot int, f func(*sim.Device) error) error {
	d, err := w.sim.Open(slot)
	if err != nil {
		return err
	}
	defer d.Close()
	return f(d)
}

func (w *world) Peek(_ *driver.Status, slot int) error {
	return w.at(slot, func(d *sim.Device) error {
		b := make([]byte, 4096)
		if _, err := d.ReadAt(b, 0); err != nil {
			return err
		}
		if !bytes.HasPrefix(b, toy) {
			return errors.New("no known filesystem was found")
		}
		return nil
	})
}

// long is a check that takes a while.
func (w *world) long(pulse func() error) error {
	for range w.takes {
		if w.meanwhile != nil {
			w.meanwhile()
		}
		if err := pulse(); err != nil {
			return err
		}
	}
	return nil
}

func (w *world) CheckFiles(s *driver.Status, slot int, pulse func() error) (r FileCheck, err error) {
	if w.writers {
		return r, ErrInUse
	}
	w.checked++
	if err := w.long(pulse); err != nil {
		return r, err
	}
	if w.broken == slot {
		return r, errors.New("the check can't run")
	}
	if w.damaged {
		return FileCheck{Problem: "2 files are damaged"}, nil
	}
	return r, w.at(slot, func(d *sim.Device) error {
		b := make([]byte, 4096)
		_, err := d.ReadAt(b, 0)
		r.Room = !bytes.Equal(b, header(s.Slot[slot].SizeKB))
		return err
	})
}

func (w *world) Grow(s *driver.Status, slot int) error {
	w.spark()
	defer w.spark()
	return w.at(slot, func(d *sim.Device) error { _, err := d.WriteAt(header(s.Slot[slot].SizeKB), 0); return err })
}

func (w *world) Recall() ([]byte, error) { return w.notes, nil }
func (w *world) Remember(b []byte) error {
	w.spark()
	w.notes = bytes.Clone(b)
	w.spark()
	return nil
}

// image reads a disk's data area, without its first block, which says how large
// the filesystem is.
func image(t testing.TB, r io.ReaderAt, at int64) []byte {
	b := make([]byte, (testKB-4)*1024)
	_, err := r.ReadAt(b, at+4096)
	must(t, err)
	return b
}

func (w *world) raw(t testing.TB, slot int) []byte {
	m, _ := w.Members()
	return image(t, w.disks[m[slot].Device], 32<<10)
}

// end lets a rebuild run to its end and has the daemon look at it.
func (w *world) end(t testing.TB) {
	t.Helper()
	for w.sim.Advance(1000) {
	}
	must(t, w.e.followUp())
}

func (w *world) plan(t testing.TB, c Command, a Args) *Plan {
	t.Helper()
	p, err := w.e.Plan(c, a)
	must(t, err)
	return p
}

func (w *world) refuses(t testing.TB, why string, c Command, a Args) {
	t.Helper()
	before, notes := string(w.file), string(w.notes)
	var no *Refused
	if _, err := w.e.Plan(c, a); !errors.As(err, &no) || !strings.Contains(no.Reason, why) {
		t.Errorf("should refuse because of %q, got: %v", why, err)
	}
	if string(w.file) != before || string(w.notes) != notes {
		t.Error("refusing changed something")
	}
}

// good checks everything after a successful replacement: the verdict, the data bit
// for bit, parity, and that the array has nothing to complain about.
func (w *world) good(t testing.TB, slot int, want []byte) {
	t.Helper()
	v := w.e.View()
	if v.State != Started || v.Rebuild == nil || v.Rebuild.Verdict != Good || !v.Rebuild.Closed || len(v.Faults) != 0 {
		t.Fatalf("not done: %s %+v %+v", v.State, v.Rebuild, v.Faults)
	}
	if !bytes.Equal(w.raw(t, slot), want) {
		t.Fatal("the rebuilt disk isn't identical")
	}
	if !isParity(slot) {
		must(t, w.at(slot, func(d *sim.Device) error {
			b := make([]byte, 4096)
			_, err := d.ReadAt(b, 0)
			if !bytes.Equal(b, header(v.Status.Slot[slot].SizeKB)) {
				t.Fatal("the filesystem doesn't fill the disk")
			}
			return err
		}))
	}
	must(t, w.do(CmdCheck, Args{}))
	for w.sim.Advance(1000) {
	}
	if s := w.e.View().Status; s.SyncErrors != 0 || s.SyncExit != 0 {
		t.Fatal("parity is wrong afterwards: ", s.SyncErrors)
	}
}

// Every kind of replacement this task covers. prepare leaves the array stopped.
var replacements = []struct {
	name    string
	slots   []int
	slot    int
	args    Args
	prepare func(t testing.TB, w *world)
}{
	{"missing, one parity", []int{0, 1, 2, 3}, 1, Args{Disk: "N1"}, pulled(1)},
	{"missing, two parities", []int{0, 1, 2, 3, 29}, 3, Args{Disk: "N1"}, pulled(3)},
	{"missing, second parity only", []int{1, 2, 29}, 2, Args{Disk: "N1"}, pulled(2)},
	{"the only data disk", []int{0, 1}, 1, Args{Disk: "N1"}, pulled(1)},
	{"a larger disk", []int{0, 1, 2, 3}, 1, Args{Disk: "BIG"}, func(t testing.TB, w *world) {
		w.spare("P", testKB+1024)
		must(t, w.do(CmdDiskReplace, Args{Slot: "parity", Disk: "P"}))
		w.end(t)
		must(t, w.do(CmdStop, Args{}))
		pulled(1)(t, w)
	}},
	{"a working disk", []int{0, 1, 2, 3}, 2, Args{Disk: "N1"}, func(testing.TB, *world) {}},
	{"already running without it", []int{0, 1, 2, 3}, 1, Args{Disk: "N1"}, func(t testing.TB, w *world) {
		pulled(1)(t, w)
		must(t, w.do(CmdStart, Args{}))
		must(t, w.do(CmdStop, Args{}))
	}},
	{"disabled by a write error", []int{0, 1, 2, 3}, 1, Args{Disk: "N1"}, failed(1)},
	{"same disk after a write error", []int{0, 1, 2, 3}, 1, Args{Disk: "S1", Erase: "s1"}, failed(1)},
	{"same disk after a write error, two parities", []int{0, 1, 2, 3, 29}, 2, Args{Disk: "S2", Erase: "S2"}, failed(2)},
	{"same disk after it was pulled out", []int{0, 1, 2, 3}, 3, Args{Disk: "S3", Erase: "S3"}, func(t testing.TB, w *world) {
		pulled(3)(t, w)
		must(t, w.do(CmdStart, Args{}))
		must(t, w.do(CmdStop, Args{}))
		maps.Copy(w.disks, w.away)
	}},
	{"parity", []int{0, 1, 2, 3}, 0, Args{Disk: "N1"}, pulled(0)},
	{"working parity", []int{0, 1, 2, 3}, 0, Args{Disk: "BIG"}, func(testing.TB, *world) {}},
	{"second parity", []int{0, 1, 2, 3, 29}, 29, Args{Disk: "N1"}, pulled(29)},
	{"same parity disk after a write error", []int{0, 1, 2, 3}, 0, Args{Disk: "S0", Erase: "S0"}, func(t testing.TB, w *world) {
		must(t, w.do(CmdStart, Args{}))
		must(t, w.sim.Command("set wrerror 0"))
		must(t, w.at(1, func(d *sim.Device) error { _, err := d.WriteAt(make([]byte, 4096), 40*4096); return err }))
		must(t, w.do(CmdStop, Args{}))
	}},
}

func pulled(slot int) func(testing.TB, *world) {
	return func(t testing.TB, w *world) {
		w.unplug(slot)
		must(t, w.do(CmdRescan, Args{}))
	}
}

// failed makes the driver give up on a disk while the array runs. The block that
// couldn't be written exists only as parity from then on.
func failed(slot int) func(testing.TB, *world) {
	return func(t testing.TB, w *world) {
		must(t, w.do(CmdStart, Args{}))
		must(t, w.sim.Command(fmt.Sprintf("set wrerror %d", slot)))
		must(t, w.at(slot, func(d *sim.Device) error { _, err := d.WriteAt(bytes.Repeat([]byte{0xab}, 4096), 50*4096); return err }))
		must(t, w.do(CmdStop, Args{}))
	}
}

// ready builds the array for one kind of replacement. want is what the slot must
// hold in the end, taken from the original disk and not from parity.
func ready(t testing.TB, i int) (w *world, a Args, want []byte) {
	k := replacements[i]
	w = newWorld(t, k.slots...)
	w.create(t)
	want = w.raw(t, k.slot)
	k.prepare(t, w)
	if strings.Contains(k.name, "write error") {
		if isParity(k.slot) { // a block of zeros was written to an empty place, so parity is as it was
		} else {
			copy(want[49*4096:], bytes.Repeat([]byte{0xab}, 4096))
		}
	}
	w.spare("N1", testKB)
	w.spare("BIG", testKB+512)
	a = k.args
	a.Slot = SlotName(k.slot)
	w.log = nil
	return w, a, want
}

func TestReplace(t *testing.T) {
	for i, k := range replacements {
		t.Run(k.name, func(t *testing.T) {
			w, a, want := ready(t, i)
			old := map[string][]byte{}
			for n, d := range w.disks {
				if w.serial(n) != a.Disk {
					old[n] = image(t, d, 32<<10)
				}
			}
			p := w.plan(t, CmdDiskReplace, a)
			t.Logf("%q\nerases %q\nrisks %q", p.Steps, p.Erases, p.Risks)
			if len(p.Erases) != 1 || !strings.Contains(p.Erases[0], "Maker Model, serial number "+a.Disk) || !strings.Contains(p.Erases[0], "GB") {
				t.Error("the plan doesn't say what is erased: ", p.Erases)
			}
			must(t, w.e.Confirm(p.Token))
			if v := w.e.View(); v.State != Working || v.Rebuild.Verdict != Running || len(v.Faults) != 1 || v.Faults[0].Slot != k.slot ||
				v.Faults[0].FromParity == isParity(k.slot) || !strings.Contains(v.Faults[0].Text, "is being rebuilt") {
				t.Fatalf("the rebuild isn't shown: %s %+v %+v", v.State, v.Rebuild, v.Faults)
			}
			if !isParity(k.slot) { // the files can be used meanwhile
				w.sim.Advance(100)
				must(t, w.at(k.slot, func(d *sim.Device) error {
					if !bytes.Equal(image(t, d, 0), want) {
						t.Error("the disk can't be read during the rebuild")
					}
					return nil
				}))
			}
			w.end(t)
			w.good(t, k.slot, want)
			for n, b := range old {
				if !bytes.Equal(image(t, w.disks[n], 32<<10), b) {
					t.Error("another disk was written to: ", n)
				}
			}
			if w.checked == 0 != isParity(k.slot) {
				t.Error("filesystem checks: ", w.checked)
			}
			// The new disk must be recognised after a restart.
			must(t, w.do(CmdStop, Args{}))
			w.boot(t)
			must(t, w.e.Boot())
			if v := w.e.View(); v.State != Stopped || len(v.Faults) != 0 {
				t.Error("after a restart: ", v.State, v.Faults)
			}
		})
	}
}

// A larger disk: everything behind the old end must be zeros, and then the
// filesystem is enlarged.
func TestReplaceWithLarger(t *testing.T) {
	w := newWorld(t, 0, 1, 2, 3)
	w.create(t)
	want := w.raw(t, 1)
	w.spare("P", testKB+1024)
	w.spare("BIG", testKB+512)
	w.refuses(t, "larger than the smallest parity disk", CmdDiskReplace, Args{Slot: "disk 1", Disk: "BIG"})
	must(t, w.do(CmdDiskReplace, Args{Slot: "parity", Disk: "P"}))
	w.end(t)
	must(t, w.do(CmdStop, Args{}))
	must(t, w.do(CmdDiskReplace, Args{Slot: "disk 1", Disk: "BIG"}))
	for w.sim.Advance(1000) {
	}
	rest := make([]byte, 512<<10)
	_, err := w.disks["newBIG"].ReadAt(rest, 32<<10+testKB<<10)
	must(t, err)
	if len(bytes.Trim(rest, "\x00")) != 0 {
		t.Error("the added space isn't empty")
	}
	w.writers = true
	if err := w.e.followUp(); !errors.Is(err, ErrInUse) {
		t.Error(err)
	}
	if r := w.e.View().Rebuild; r.Verdict != Good || r.Closed || r.Files != ErrInUse.Error() {
		t.Errorf("%+v", r)
	}
	w.writers = false
	must(t, w.e.followUp())
	w.good(t, 1, want)
	b := make([]byte, 4096)
	w.disks["newBIG"].ReadAt(b, 32<<10)
	if !bytes.Equal(b, header(testKB+512)) {
		t.Error("the filesystem wasn't enlarged")
	}
	if h := w.e.History(); h[len(h)-1].Kind != Done {
		t.Error("the journal doesn't have it")
	}
}

func TestReplaceRefuses(t *testing.T) {
	w := newWorld(t, 0, 1, 2, 3)
	w.create(t)
	pulled(1)(t, w)
	w.spare("N1", testKB)
	w.spare("SMALL", testKB-512)
	w.spare("OLD", testKB, "xfs, named \"photos\"")
	w.spare("STICK", testKB)
	w.refused["newSTICK"] = "that is an ArkNAS stick"
	r := func(why string, a Args) { t.Helper(); w.refuses(t, why, CmdDiskReplace, a) }
	r("isn't a slot", Args{Slot: "disk 99", Disk: "N1"})
	r("isn't in use", Args{Slot: "disk 7", Disk: "N1"})
	r("isn't in use", Args{Slot: "parity 2", Disk: "N1"})
	r("disk 1 is missing", Args{Slot: "disk 2", Disk: "N1"})
	r("serial number", Args{Slot: "disk 1"})
	r("too small", Args{Slot: "disk 1", Disk: "SMALL"})
	r("already disk 2", Args{Slot: "disk 1", Disk: "S2", Erase: "S2"})
	r("already parity", Args{Slot: "disk 1", Disk: "S0", Erase: "S0"})
	r("ArkNAS stick", Args{Slot: "disk 1", Disk: "STICK", Erase: "STICK"})
	r("photos", Args{Slot: "disk 1", Disk: "OLD"})
	r("photos", Args{Slot: "disk 1", Disk: "OLD", Erase: "yes"})
	if p := w.plan(t, CmdDiskReplace, Args{Slot: "disk 1", Disk: "OLD", Erase: "OLD"}); !strings.Contains(p.Erases[0], "photos") {
		t.Error("the plan doesn't say what is lost: ", p.Erases)
	}
	if _, err := w.e.Plan(CmdDiskReplace, Args{Slot: "disk 1", Disk: "NONE"}); err == nil {
		t.Error("accepted a disk that isn't there")
	}
	maps.Copy(w.disks, w.away) // connected again before the array was started without it
	r("array rescan", Args{Slot: "disk 1", Disk: "S1", Erase: "S1"})
	must(t, w.do(CmdRescan, Args{}))
	r("it's in order", Args{Slot: "disk 1", Disk: "S1", Erase: "S1"})

	w = newWorld(t, 1, 2) // no parity at all
	w.create(t)
	w.spare("N1", testKB)
	w.refuses(t, "no working parity", CmdDiskReplace, Args{Slot: "disk 1", Disk: "N1"})
	w.refuses(t, "no working parity", CmdDiskUnassign, Args{Slot: "disk 1"})
	w = newWorld(t, 0, 1, 2, 3, 29) // two disks out, and a third
	w.create(t)
	w.unplug(1)
	w.unplug(3)
	pulled(2)(t, w)
	w.spare("N1", testKB)
	w.refuses(t, "disk 2 is missing", CmdDiskReplace, Args{Slot: "disk 1", Disk: "N1"})
}

// What can't be read from parity must not be copied, and nothing may have changed.
func TestUnreadableIsPutBack(t *testing.T) {
	for _, missing := range []bool{false, true} {
		w := newWorld(t, 0, 1, 2, 3)
		w.create(t)
		w.disks["sda"].WriteAt([]byte("parity has gone bad here"), 32<<10)
		if missing {
			pulled(1)(t, w)
		}
		w.spare("N1", testKB, "xfs")
		new := w.disks["newN1"]
		file, state, blank := string(w.file), w.e.View().State, image(t, new, 0)
		err := w.do(CmdDiskReplace, Args{Slot: "disk 1", Disk: "N1", Erase: "N1"})
		if err == nil || !strings.Contains(err.Error(), "can't be read from parity") || strings.Contains(err.Error(), "couldn't be put back") {
			t.Fatal(err)
		}
		v := w.e.View()
		if v.State != state || string(w.file) != file || !bytes.Equal(blank, image(t, new, 0)) || w.open || w.maintenance {
			t.Error("something changed: ", v.State, v.Err)
		}
		if h := w.e.History(); h[len(h)-1].Kind != Failed {
			t.Error("recorded as ", h[len(h)-1].Kind)
		}
		must(t, w.do(CmdStart, Args{}))
	}
}

// A disk that isn't what it was when the plan was shown isn't erased.
func TestDiskChangedSincePlan(t *testing.T) {
	w := newWorld(t, 0, 1, 2)
	w.create(t)
	w.spare("N1", testKB)
	p := w.plan(t, CmdDiskReplace, Args{Slot: "disk 1", Disk: "N1"})
	w.holds["newN1"] = []string{"xfs"}
	if err := w.e.Confirm(p.Token); err == nil || w.e.View().State != Stopped || w.e.j.Unfinished() != nil {
		t.Error("went on: ", err)
	}
}

func TestRebuildCutShort(t *testing.T) {
	w, a, want := ready(t, 0)
	must(t, w.do(CmdDiskReplace, a))
	w.sim.Advance(200)
	must(t, w.do(CmdCancel, Args{}))
	must(t, w.e.followUp())
	incomplete := func() {
		t.Helper()
		v := w.e.View()
		if v.Rebuild.Verdict != Unfinished || len(v.Faults) != 1 || !strings.Contains(v.Faults[0].Text, "still has to be rebuilt") || !v.Faults[0].FromParity {
			t.Fatalf("%+v %+v", v.Rebuild, v.Faults)
		}
	}
	incomplete()
	w.refuses(t, "needs a rebuild first", CmdCheck, Args{})
	must(t, w.do(CmdDiskRebuild, Args{})) // once more, from the beginning
	w.sim.Advance(300)
	must(t, w.do(CmdPause, Args{}))
	must(t, w.e.followUp())
	if v := w.e.View(); v.State != Paused || v.Rebuild.Verdict != Running {
		t.Error("a pause was taken for the end: ", v.Rebuild.Verdict)
	}
	must(t, w.do(CmdResume, Args{}))
	w.sim.Advance(50)
	must(t, w.do(CmdStop, Args{}))
	must(t, w.e.followUp())
	incomplete()
	p := w.plan(t, CmdStart, Args{}) // starting begins it again
	if len(p.Steps) != 3 || !strings.HasPrefix(p.Steps[2], "Rebuild disk 1 from the beginning") {
		t.Error(p.Steps)
	}
	must(t, w.e.Confirm(p.Token))
	if r := w.e.View().Rebuild; r.Old != "Maker_Model_S1" {
		t.Error("forgot the old disk: ", r.Old)
	}
	w.sim.Advance(100)
	w.boot(t) // the power goes out
	must(t, w.e.Boot())
	incomplete()
	must(t, w.do(CmdStart, Args{}))
	w.sim.Advance(100)
	w.restart(t) // only the daemon restarts; the rebuild goes on
	must(t, w.e.Boot())
	w.end(t)
	w.good(t, 1, want)
}

// The driver calls each of these rebuilds a success.
func TestRebuildNotTrusted(t *testing.T) {
	for name, spoil := range map[string]func(t *testing.T, w *world){
		"an unreadable block": func(t *testing.T, w *world) {
			must(t, w.sim.Command("set rderror 2"))
			for w.sim.Advance(1000) {
			}
		},
		"a restart before anyone looked": func(t *testing.T, w *world) {
			for w.sim.Advance(1000) {
			}
			w.boot(t)
			must(t, w.e.Boot())
			must(t, w.do(CmdStart, Args{}))
		},
		"too little written": func(t *testing.T, w *world) {
			for w.sim.Advance(1000) {
			}
			must(t, w.e.keep(func(m *memo) { m.Rebuild.Writes++ }))
		},
	} {
		t.Run(name, func(t *testing.T) {
			w, a, want := ready(t, 0)
			must(t, w.do(CmdDiskReplace, a))
			spoil(t, w)
			must(t, w.e.followUp())
			v := w.e.View()
			if v.State != Started || v.Status.Slot[1].State != 7 {
				t.Fatal("the driver should be content: ", v.State, v.Status.Slot[1].State)
			}
			if v.Rebuild.Verdict != Doubtful || len(v.Faults) != 1 || !strings.Contains(v.Faults[0].Text, "Keep the old disk (Maker_Model_S1)") {
				t.Fatalf("%+v %+v", v.Rebuild, v.Faults)
			}
			if w.checked != 0 {
				t.Error("went on with the files")
			}
			w.refuses(t, "parity must stay as it is", CmdCheck, Args{Correct: true})
			must(t, w.do(CmdStop, Args{}))
			w.refuses(t, "parity must stay as it is", CmdDiskAdd, Args{})
			w.spare("N2", testKB)
			w.refuses(t, "disk 1 was rebuilt, but not reliably", CmdDiskReplace, Args{Slot: "disk 2", Disk: "N2"})
			must(t, w.do(CmdDiskReplace, Args{Slot: "disk 1", Disk: "N1", Erase: "N1"})) // again
			w.end(t)
			w.good(t, 1, want)
		})
	}
}

// F1: a disabled disk is shown with its slot and serial number, and that its
// contents come from parity. The driver forgets the serial number at the next start.
func TestDisabledDiskIsShown(t *testing.T) {
	w := newWorld(t, 0, 1, 2, 3)
	w.create(t)
	failed(2)(t, w)
	shown := func(when string) {
		t.Helper()
		f := w.e.View().Faults
		if len(f) != 1 || f[0].Slot != 2 || f[0].ID != "Maker_Model_S2" || !f[0].FromParity ||
			!strings.Contains(f[0].Text, "disk 2 (Maker_Model_S2) is out of use. Its contents come from parity") || !strings.Contains(f[0].Text, "data will be lost") {
			t.Errorf("%s: %+v", when, f)
		}
	}
	shown("stopped")
	must(t, w.do(CmdStart, Args{}))
	shown("started")
	must(t, w.do(CmdStop, Args{}))
	must(t, w.do(CmdDiskUnassign, Args{Slot: "disk 2"}))
	must(t, w.do(CmdStart, Args{}))
	shown("without the disk")
	w.boot(t)
	must(t, w.e.Boot())
	shown("after a restart")
	w = newWorld(t, 0, 1, 2)
	w.create(t)
	pulled(0)(t, w)
	if f := w.e.View().Faults; len(f) != 1 || f[0].FromParity || !strings.Contains(f[0].Text, "the next disk that fails loses its data") {
		t.Errorf("%+v", f)
	}
}

func TestUnassign(t *testing.T) {
	w := newWorld(t, 0, 1, 2, 3)
	w.create(t)
	want := w.raw(t, 2)
	p := w.plan(t, CmdDiskUnassign, Args{Slot: "disk 2"})
	must(t, w.e.Confirm(p.Token))
	if s := w.e.View().State; s != Changed {
		t.Fatal(s)
	}
	must(t, w.do(CmdRescan, Args{})) // a change of mind
	if s := w.e.View().State; s != Stopped {
		t.Fatal(s)
	}
	must(t, w.do(CmdDiskUnassign, Args{Slot: "disk2"}))
	must(t, w.do(CmdStart, Args{}))
	must(t, w.at(2, func(d *sim.Device) error {
		if !bytes.Equal(image(t, d, 0), want) {
			t.Error("its files can't be read")
		}
		return nil
	}))
	if !bytes.Equal(image(t, w.disks["sdc"], 32<<10), want) {
		t.Error("the disk was written to")
	}
	must(t, w.do(CmdStop, Args{}))
	w.refuses(t, "has no disk now", CmdDiskUnassign, Args{Slot: "disk 2"})
	w.refuses(t, "disk 2 is out of use", CmdDiskUnassign, Args{Slot: "disk 1"})
}

// The change stops after the new disk was given to the driver. Starting goes on.
func TestStartWithReplacedDisk(t *testing.T) {
	w, a, want := ready(t, 0)
	p := w.plan(t, CmdDiskReplace, a)
	w.e.plans[p.Token].steps[3].do = func() error { return errors.New("something odd") }
	if w.e.Confirm(p.Token) == nil || w.e.View().State != Unsettled {
		t.Fatal("not stuck")
	}
	must(t, w.do(CmdSettle, Args{}))
	if v := w.e.View(); v.State != Changed || v.Status.State != driver.ReconDisk {
		t.Fatal(v.State)
	}
	p = w.plan(t, CmdStart, Args{})
	if len(p.Erases) != 1 || !strings.Contains(p.Erases[0], "N1") || len(p.Steps) != 3 {
		t.Errorf("%+v", p)
	}
	must(t, w.e.Confirm(p.Token))
	w.end(t)
	w.good(t, 1, want)

	// Put in place without the check that its files can be read: not accepted.
	w, _, _ = ready(t, 5) // a working disk
	w.open = true
	m, _ := w.Members()
	m[2] = Member{Device: "newN1", OffsetKB: 32, SizeKB: testKB, ID: "Maker_Model_N1"}
	must(t, w.e.g.Assign(m))
	w.refuses(t, "wasn't put in place the usual way", CmdStart, Args{})
}

func TestFilesAfterRebuild(t *testing.T) {
	w, a, _ := ready(t, 0)
	w.damaged = true
	must(t, w.do(CmdDiskReplace, a))
	w.end(t)
	v := w.e.View()
	if v.Rebuild.Verdict != Good || len(v.Faults) != 1 || !strings.Contains(v.Faults[0].Text, "2 files are damaged") || !strings.Contains(v.Faults[0].Text, "Keep the old disk") {
		t.Errorf("%+v %+v", v.Rebuild, v.Faults)
	}
	must(t, w.e.followUp())
	if w.checked != 1 {
		t.Error("checked again and again")
	}
	maps.Copy(w.disks, w.away)
	must(t, w.do(CmdStop, Args{}))
	w.refuses(t, "may still be needed", CmdDiskReplace, Args{Slot: "disk 2", Disk: "S1", Erase: "S1"})
}

// TestReplacePowerCuts cuts the power at every moment of every kind of
// replacement: before and after each driver command, each stored file and each
// journal entry. After each cut every file must still be readable, and repeating
// the replacement must give an identical disk.
func TestReplacePowerCuts(t *testing.T) {
	var cuts, out atomic.Int32
	t.Cleanup(func() {
		t.Log(cuts.Load(), " power cuts")
		if cuts.Load() < 800 {
			t.Error("the test didn't do enough")
		}
		if out.Load() > 0 {
			t.Error("a working disk stayed out of the array after a trial: ", out.Load())
		}
	})
	for i, k := range replacements {
		t.Run(k.name, func(t *testing.T) {
			t.Parallel()
			for _, journal := range []bool{false, true} {
				for at := 1; ; at++ {
					w, a, want := ready(t, i)
					if journal {
						w.store.cut, w.store.rnd = at, rand.New(rand.NewSource(int64(at)))
					} else {
						w.fuse = at
					}
					powered(func() {
						must(t, w.do(CmdDiskReplace, a))
						w.end(t)
					})
					done := w.fuse > 0 || w.store.cut > 0
					w.fuse, w.store.cut = 0, 0
					if !done {
						cuts.Add(1)
						w.recover(t, i, a, want)
						if w.left > 0 {
							out.Add(1)
							t.Log("left out after cut ", at, journal)
						}
					}
					w.good(t, k.slot, want)
					if done {
						break
					}
				}
			}
			for at := 1; at < testKB/4; at += 37 { // and during the rebuild itself
				w, a, want := ready(t, i)
				must(t, w.do(CmdDiskReplace, a))
				w.sim.Advance(at)
				cuts.Add(1)
				w.recover(t, i, a, want)
				w.good(t, k.slot, want)
			}
		})
	}
}

// recover restarts after a power cut and does what a person would.
func (w *world) recover(t *testing.T, i int, a Args, want []byte) {
	t.Helper()
	w.e = nil
	w.boot(t)
	must(t, w.e.Boot())
	slot := replacements[i].slot
	early := false // the array hadn't been started with the new disk yet
	if w.e.View().State == Unsettled {
		h := w.e.History()
		early = h[len(h)-1].Step < 4
		must(t, w.do(CmdSettle, Args{}))
	}
	v := w.e.View()
	if v.State != Stopped && v.State != Changed {
		t.Fatal("after the cut: ", v.State, v.Err)
	}
	// A disk that was only left out for a trial is back, or the new one is in its place.
	if early && replacements[i].name == "a working disk" && v.Status.Slot[slot].ID == "" {
		w.left++
	}
	waiting := target(v.Status) == slot && v.Status.Slot[slot].State&enabled != 0
	must(t, w.do(CmdStart, Args{})) // if the new disk is in place already, this rebuilds it
	if !isParity(slot) {
		must(t, w.at(slot, func(d *sim.Device) error {
			if !bytes.Equal(image(t, d, 0), want) {
				t.Fatal("files were lost")
			}
			return nil
		}))
	}
	v = w.e.View()
	if waiting != (v.State == Working) {
		t.Fatal("the rebuild should go on: ", waiting, v.State)
	}
	if !waiting {
		if v.Rebuild != nil && v.Rebuild.Slot == slot && v.Rebuild.Verdict == Good { // only the check of the files was cut short
			must(t, w.e.followUp())
			return
		}
		must(t, w.do(CmdStop, Args{}))
		a.Erase = a.Disk
		must(t, w.do(CmdDiskReplace, a))
	}
	w.now = w.now.Add(time.Minute)
	w.end(t)
}
