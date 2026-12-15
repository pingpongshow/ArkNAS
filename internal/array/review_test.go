package array

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"arrayinspect/internal/driver"
	"arrayinspect/internal/driver/sim"
)

func (w *world) whole(t testing.TB, serial string) []byte {
	d := w.disks[w.find(serial)]
	b := make([]byte, d.Size())
	_, err := d.ReadAt(b, 0)
	must(t, err)
	return b
}

// An old start plan carries out a layout that was replaced since.
func TestReviewStaleStartPlan(t *testing.T) {
	w := packed(t, 0, 1, 2, 3)
	w.spare("N1", testKB, "photos")
	must(t, w.do(CmdConfigNew, lay("parity S0!, disk 1 S1, disk 2 N1!")))
	old := w.plan(t, CmdStart, Args{})
	t.Logf("old plan erases %q", old.Erases)
	// The person changes their mind: N1 stays out.
	must(t, w.do(CmdConfigNew, lay("parity S0!, disk 1 S1, disk 2 S2, disk 3 S3")))
	before := w.whole(t, "N1")
	err := w.e.Confirm(old.Token)
	t.Logf("confirm: %v, state %s", err, w.e.View().State)
	if !bytes.Equal(before, w.whole(t, "N1")) {
		t.Errorf("N1 was erased by a plan for a layout that no longer exists")
	}
	if !errors.Is(err, ErrMoved) {
		t.Error(err)
	}
}

// An old restore plan brings the earlier layout back after a disk of it was erased.
func TestReviewStaleRestorePlan(t *testing.T) {
	w := packed(t, 0, 1, 2, 3)
	w.spare("X", testKB)
	must(t, w.do(CmdConfigNew, lay("parity S0!, disk 1 S1, disk 2 S2!, disk 3 S3!")))
	back := w.plan(t, CmdConfigRestore, Args{})
	w.disks[w.find("S3")].Bad = func(_ int64, write bool) bool { return write }
	t.Log("start: ", w.do(CmdStart, Args{}))
	w.disks[w.find("S3")].Bad = nil
	if w.e.View().State == Unsettled {
		must(t, w.do(CmdSettle, Args{}))
	}
	if _, err := w.e.Plan(CmdConfigRestore, Args{}); err == nil {
		t.Fatal("a fresh plan should be refused")
	} else {
		t.Log("fresh plan: ", err)
	}
	err := w.e.Confirm(back.Token)
	v := w.e.View()
	if !errors.Is(err, ErrMoved) || v.State == Stopped {
		t.Errorf("%v, state %s", err, v.State)
	}
}

// "disk replace" erases the original disk of the same slot although it may still be needed.
func TestReviewReplaceErasesOriginal(t *testing.T) {
	w := packed(t, 0, 1, 2, 3)
	pulled(1)(t, w)
	w.spare("N1", testKB)
	must(t, w.do(CmdDiskReplace, Args{Slot: "disk 1", Disk: "N1"}))
	w.damaged = true
	w.end(t) // the rebuild is done, and the check says: keep the old disk
	for _, f := range w.e.View().Faults {
		t.Log("fault: ", f.Text)
	}
	must(t, w.do(CmdStop, Args{}))
	w.disks["sdb"] = w.away["sdb"]
	w.refuses(t, "may still be needed", CmdDiskClear, Args{Disk: "S1", Erase: "S1"})
	w.refuses(t, "may be the only good copy", CmdDiskReplace, Args{Slot: "disk 1", Disk: "S1", Erase: "S1"})
	w.refuses(t, "Leave it out", CmdConfigNew, lay("parity S0!, disk 1 S1!, disk 2 S2, disk 3 S3"))
	p := w.plan(t, CmdDiskReplace, Args{Slot: "disk 1", Disk: "S1", Erase: "S1", Lose: []string{"disk 1"}})
	if !strings.Contains(strings.Join(p.Risks, " "), "It's given up now") {
		t.Errorf("%q", p.Risks)
	}
}

// A new disk whose clearing was cut short is used elsewhere and comes back with files.
func TestReviewNewcomerWithFiles(t *testing.T) {
	w := packed(t, 0, 1, 2, 3)
	w.spare("N1", testKB)
	must(t, w.do(CmdDiskAdd, Args{Slot: "disk 4", Disk: "N1", Erase: "N1"}))
	w.sim.Advance(10)
	must(t, w.do(CmdStop, Args{}))
	d := w.disks[w.find("N1")]
	format(d, 9) // in another computer, in the partition that is there
	w.holds[w.find("N1")] = []string{"a partition of 2 TB with xfs"}
	w.boot(t)
	w.inline()
	must(t, w.e.Boot())
	c, _ := w.Find("N1")
	t.Logf("usable %v, bare %v", c.Usable, c.Bare)
	before := w.whole(t, "N1")
	p := w.plan(t, CmdStart, Args{})
	t.Logf("steps %q\nerases %q\nrisks %q", p.Steps, p.Erases, p.Risks)
	must(t, w.e.Confirm(p.Token))
	w.sim.Advance(1000)
	if !bytes.Equal(before, w.whole(t, "N1")) {
		t.Error("files were erased")
	}
}

// The header's file is read again after it was checked.
func TestReviewHeaderFileChanges(t *testing.T) {
	w := vaults(t, 1, 2)
	must(t, w.do(CmdStart, Args{}))
	f := filepath.Join(t.TempDir(), "header")
	b, err := w.e.Header(1)
	must(t, err)
	must(t, os.WriteFile(f, b, 0o600))
	w.boxes[1].damaged = true
	p := w.plan(t, CmdHeaderRestore, Args{Slot: "disk 1", From: f, Key: Secret(oldKey)})
	other, _ := json.Marshal([]string{"2", "someone else's key"})
	must(t, os.WriteFile(f, other, 0o600))
	err = w.e.Confirm(p.Token)
	t.Logf("confirm: %v, keys %q", err, w.boxes[1].keys)
	if err != nil || w.boxes[1].keys[0] != oldKey {
		t.Error("the header of another disk was written", err)
	}
}

// The stick fails just before a second disk does.
func TestReviewHoldWithoutStick(t *testing.T) {
	w, _, _ := second(t, true)
	w.store.fail = true
	w.dies(2)
	w.sim.Advance(5)
	for i := range 4 {
		_, err := w.e.Tick(Schedule{Every: "off"})
		v := w.e.View()
		m, _ := w.e.notes()
		t.Logf("tick %d: %v; state %s, hold %v, writable %v", i, err, v.State, m.Hold != nil, w.writable)
		w.sim.Advance(1)
	}
	if v := w.e.View(); v.State == Working {
		t.Error("the rebuild goes on although writing was stopped")
	}
}

// unsaved is a computer on which only saving the settings fails, for example because
// two ArkNAS sticks are plugged in. The journal still works.
type unsavedHost struct{ *world }

func (unsavedHost) Save() error { return errors.New("two ArkNAS sticks are plugged in; remove one") }

func TestReviewHoldSaveFails(t *testing.T) {
	w, _, _ := second(t, true)
	w.e.host = unsavedHost{w}
	w.dies(2)
	w.sim.Advance(5)
	for i := range 4 {
		_, err := w.e.Tick(Schedule{Every: "off"})
		v := w.e.View()
		m, _ := w.e.notes()
		t.Logf("tick %d: %v; state %s, hold %v, writable %v, reports %d, at %d", i, err, v.State, m.Hold != nil, w.writable, len(w.reports), v.Status.ResyncPosKB)
		w.sim.Advance(1)
	}
	if v := w.e.View(); v.State == Working || v.Status.Syncing() || len(w.reports) == 0 {
		t.Error("the rebuild goes on although writing was stopped, or nothing was reported")
	}
}

// Two removals planned together: the second forgets the first.
func TestReviewTwoRemovals(t *testing.T) {
	w := packed(t, 0, 1, 2, 3)
	must(t, w.do(CmdStart, Args{}))
	a := w.plan(t, CmdDiskRemove, Args{Slot: "disk 1", Erase: "S1"})
	b := w.plan(t, CmdDiskRemove, Args{Slot: "disk 2", Erase: "S2"})
	t.Log("first: ", w.e.Confirm(a.Token))
	m, _ := w.e.notes()
	t.Logf("removing %+v", m.Removing)
	if err := w.e.Confirm(b.Token); !errors.Is(err, ErrMoved) {
		t.Error(err)
	}
	m, _ = w.e.notes()
	t.Logf("removing %+v, fresh %v", m.Removing, m.Fresh)
	if m.Removing != nil && m.Removing.Slot == 2 {
		t.Error("disk 1 is being or was emptied and nothing remembers it")
	}
}

// The driver can change by itself between a plan and its confirmation.
func TestReviewStatusChanges(t *testing.T) {
	w := packed(t, 0, 1, 2, 3)
	must(t, w.do(CmdStart, Args{}))
	p := w.plan(t, CmdDiskCheck, Args{Slot: "disk 1"})
	w.dies(2)
	w.at(2, func(d *sim.Device) error { d.WriteAt(make([]byte, 4096), 0); return nil })
	if s := w.e.View().Status.Slot[2]; s.State&enabled != 0 {
		t.Fatal("the driver still uses the disk")
	}
	if err := w.e.Confirm(p.Token); !errors.Is(err, ErrMoved) {
		t.Error(err)
	}
}

// Another disk with the same partition comes back in place of a half-added one.
func TestReviewNewcomerSwapped(t *testing.T) {
	w := packed(t, 0, 1, 2, 3)
	w.spare("N1", testKB)
	must(t, w.do(CmdDiskAdd, Args{Slot: "disk 4", Disk: "N1", Erase: "N1"}))
	w.sim.Advance(10)
	must(t, w.do(CmdStop, Args{}))
	n := w.find("N1")
	l := w.parted[n]
	l.Bytes -= 1 << 20
	w.parted[n] = l // it was given another partition elsewhere
	w.boot(t)
	w.inline()
	must(t, w.e.Boot())
	before := w.whole(t, "N1")
	must(t, w.do(CmdStart, Args{}))
	w.sim.Advance(1000)
	if v := w.e.View(); v.Status.Slot[4].State&active != 0 || !bytes.Equal(before, w.whole(t, "N1")) {
		t.Errorf("%+v", v.Status.Slot[4])
	}
}

// A power cut at the very moment the array starts is never taken for a clean stop.
func TestReviewCutAtStart(t *testing.T) {
	w := packed(t, 0, 1, 2, 3)
	h := &startHost{world: w}
	w.e.host = h
	must(t, w.do(CmdStart, Args{}))
	if !h.before {
		t.Error("the driver was started before the stick knew about it")
	}
}

type startHost struct {
	*world
	before, after bool
}

func (h *startHost) Save() error {
	if s, err := h.e.g.Status(); err == nil && s.State == driver.Started {
		h.after = true
	} else if strings.Contains(string(h.ledger), `"started":true`) && !h.after {
		h.before = true
	}
	return h.world.Save()
}

// A new encrypted disk gets the key that was just given, whatever else is in memory.
func TestReviewKeyOfNewDisk(t *testing.T) {
	w := packed(t, 0, 1, 2, 3)
	w.spare("N1", testKB)
	must(t, w.do(CmdDiskAdd, Args{Slot: "disk 4", Disk: "N1", Erase: "N1"}))
	for w.sim.Advance(1000) {
	}
	w.tick(t)
	w.Hold(Secret(oldKey))
	w.Hold(Secret(newKey))
	must(t, w.do(CmdDiskFormat, Args{Slot: "disk 4", FS: "luks:xfs", Key: Secret(oldKey)}))
	if string(w.sealed) != oldKey {
		t.Errorf("it got the key %q", []byte(w.sealed))
	}
	if k := w.Keys(); string(k[len(k)-1]) != oldKey {
		t.Error("and isn't the first choice from now on")
	}
}

// rebuilt is an array whose rebuild has just ended, so the next tick checks the files.
func rebuilt(t *testing.T) *world {
	w := packed(t, 0, 1, 2, 3)
	pulled(1)(t, w)
	w.spare("N1", testKB)
	must(t, w.do(CmdDiskReplace, Args{Slot: "disk 1", Disk: "N1"}))
	for w.sim.Advance(1000) {
	}
	return w
}

// A long check after a rebuild gives way to people, to shutting down, and to trouble.
func TestReviewLongCheck(t *testing.T) {
	off := Schedule{Every: "off"}
	w := rebuilt(t)
	w.e.Patience = 5 * time.Second
	w.takes = 1 << 30
	w.meanwhile = func() { time.Sleep(time.Millisecond) }
	end := make(chan error)
	go func() { _, err := w.e.Tick(off); end <- err }()
	for w.e.looking.Load() == nil {
		time.Sleep(time.Millisecond)
	}
	began := time.Now()
	must(t, w.do(CmdStop, Args{}))
	must(t, <-end)
	if d := time.Since(began); d > 2*time.Second {
		t.Error("that took", d)
	}
	if f := w.e.View().Rebuild.Files; f != "" {
		t.Errorf("%q", f)
	}

	w = rebuilt(t)
	w.takes, w.meanwhile = 1<<30, func() { w.e.Leave() }
	if _, err := w.e.Tick(off); err != nil {
		t.Error(err)
	}

	w = rebuilt(t)
	n := 0
	w.takes = 1000
	w.meanwhile = func() {
		if n++; n == 3 { // now another two disks fail, one after the other
			for _, i := range []int{2, 3} {
				w.dies(i)
				w.at(i, func(d *sim.Device) error { d.WriteAt(bytes.Repeat([]byte{7}, 4096), 40*4096); return nil })
			}
		}
	}
	w.e.Tick(off)
	w.meanwhile = nil
	w.e.Tick(off)
	if m, _ := w.e.notes(); m.Hold == nil || n > 5 {
		t.Errorf("writing goes on during the check (%d looks)", n)
	}

	// It runs again a little later, and then to its end.
	w = rebuilt(t)
	w.takes, w.meanwhile = 3, func() { w.e.yield.Store(true) }
	w.e.Tick(off)
	w.meanwhile = nil
	w.e.Tick(off)
	if w.e.View().Rebuild.Closed {
		t.Error("it ran again at once")
	}
	w.now = w.now.Add(10 * time.Minute)
	w.e.Tick(off)
	if !w.e.View().Rebuild.Closed {
		t.Error("it never ended")
	}
}

// The files of a rebuilt disk are checked as soon as it's unlocked, not an hour later.
func TestReviewLockedAfterRebuild(t *testing.T) {
	w := rebuilt(t)
	h := &lockedHost{world: w, locked: true}
	w.e.host = h
	if _, err := w.e.Tick(Schedule{Every: "off"}); !errors.Is(err, ErrLocked) {
		t.Error(err)
	}
	h.locked = false
	w.e.Tick(Schedule{Every: "off"})
	if !w.e.View().Rebuild.Closed {
		t.Error("the files weren't checked")
	}
}

type lockedHost struct {
	*world
	locked bool
}

func (h *lockedHost) CheckFiles(s *driver.Status, slot int, pulse func() error) (FileCheck, error) {
	if h.locked {
		return FileCheck{}, ErrLocked
	}
	return h.world.CheckFiles(s, slot, pulse)
}
