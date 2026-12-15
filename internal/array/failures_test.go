package array

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"math/rand"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"arrayinspect/internal/driver"
	"arrayinspect/internal/driver/sim"
	"arrayinspect/internal/superblock"
)

// trouble is the part of the test computer that failures need.
type trouble struct {
	held     bool // told to mount read-only
	writable bool // programs can write files now
	stubborn bool // a program is writing and can't be stopped
	reports  [][]byte
	kernel   []string
	ill      map[int]Exam // what a filesystem check finds, if the disk has a filesystem
	replays  bool         // mounting applies the journal
	repairs  []string
}

func (w *world) ReadOnly(_ *driver.Status, on bool) error {
	w.held = on
	if on && w.stubborn {
		return errors.New("disk 1 can still be written to")
	}
	w.writable = w.writable && !on
	return nil
}

func (w *world) Sample(m Member) error {
	d := w.disks[m.Device]
	if d == nil {
		return errors.New("no such device")
	}
	b := make([]byte, 4096)
	for at := int64(0); at < int64(m.SizeKB)<<10; at += 16 << 10 {
		if _, err := d.ReadAt(b, int64(m.OffsetKB)<<10+at); err != nil {
			return err
		}
	}
	return nil
}

func (w *world) Examine(s *driver.Status, slot int, pulse func() error) (Exam, error) {
	if err := w.long(pulse); err != nil {
		return Exam{}, err
	}
	if x, ok := w.ill[slot]; ok {
		return x, nil
	}
	if err := w.Peek(s, slot); err != nil {
		return Exam{FS: "toy", Kind: DamagedFiles, Text: "bad header", Fixable: true}, nil
	}
	return Exam{FS: "toy"}, nil
}

func (w *world) Replay(_ *driver.Status, slot int) error {
	w.repairs = append(w.repairs, "replay")
	if !w.replays {
		return errors.New("the filesystem can't be mounted")
	}
	delete(w.ill, slot)
	return nil
}

func (w *world) Repair(s *driver.Status, slot int, fs string, discard bool) error {
	w.spark()
	defer w.spark()
	w.repairs = append(w.repairs, fmt.Sprintf("repair %s %v", fs, discard))
	if x := w.ill[slot]; x.Journal && !discard {
		return errors.New("changes are waiting in the journal")
	}
	delete(w.ill, slot)
	return w.at(slot, func(d *sim.Device) error { _, err := d.WriteAt(header(s.Slot[slot].SizeKB), 0); return err })
}

func (w *world) Messages() []string      { return w.kernel }
func (w *world) Preserve(b []byte) error { w.reports = append(w.reports, b); return nil }

// target is the only disk that waits to be rebuilt, or -1.
func target(s *driver.Status) int {
	if t := targets(s); len(t) == 1 {
		return t[0]
	}
	return -1
}

func never(int64, bool) bool { return false }

// dies makes a disk fail completely, like one that is pulled out or loses its power.
// The driver isn't told; it finds out when it uses the disk.
func (w *world) dies(slot int) { w.disks[w.bays[slot]].Bad = func(int64, bool) bool { return true } }

func (w *world) put(t testing.TB, slot int, at int64, text string) []byte {
	t.Helper()
	b := bytes.Repeat([]byte(text), 4096/len(text)+1)[:4096]
	must(t, w.at(slot, func(d *sim.Device) error { _, err := d.WriteAt(b, at*4096); return err }))
	return b
}

func (w *world) reads(t testing.TB, slot int) (out []byte) {
	t.Helper()
	must(t, w.at(slot, func(d *sim.Device) error { out = image(t, d, 0); return nil }))
	return out
}

// snapshot copies every connected disk, to show later that nothing was written.
func (w *world) snapshot(t testing.TB) map[string][]byte {
	m := map[string][]byte{}
	for n, d := range w.disks {
		bad := d.Bad
		d.Bad = never
		b := make([]byte, d.Size())
		_, err := d.ReadAt(b, 0)
		must(t, err)
		d.Bad, m[n] = bad, b
	}
	return m
}

func (w *world) untouched(t testing.TB, was map[string][]byte, but ...string) {
	t.Helper()
	for n, b := range w.snapshot(t) {
		if was[n] != nil && !bytes.Equal(b, was[n]) && !slices.Contains(but, n) {
			t.Error("a disk was written to: ", n)
		}
	}
}

// everythingRefused tries whatever could write.
func (w *world) everythingRefused(t testing.TB) {
	t.Helper()
	for c := range builders {
		v := w.e.View()
		_, err := w.e.Plan(c, Args{Slot: "disk 1", Disk: "N1", Erase: "N1", Correct: true})
		var no *Refused
		switch c {
		case CmdRescan, CmdStart, CmdStartMaintenance, CmdStop, CmdDiskCheck, CmdDiskRestore, CmdAllowWrites, CmdSettle, CmdPause, CmdCancel,
			CmdUnlock, CmdLock, CmdDiskClearStop, CmdDiskRemoveStop, CmdParitySwapStop: // these only stop something
		case CmdDiskTest, CmdDiskTestStop: // a drive's own test only reads
		default:
			if !errors.As(err, &no) || Permit(c, v.State) == nil && !strings.Contains(no.Reason, "nothing may be written") {
				t.Errorf("%s while nothing may be written: %v", c, err)
			}
		}
	}
}

func told(r *Recovery) string {
	if r == nil {
		return ""
	}
	out := r.Kind + ": " + r.Text
	for _, o := range r.Options {
		out += fmt.Sprintf("\n  [%v %s %s] %s", o.Best, o.Command, o.Args.Slot, o.Text)
	}
	return out
}

// second brings the array to row 1 of the table: disk 1 is being rebuilt onto N1, with
// one parity disk, when disk 2 fails. written is whether disk 1 was used after it
// was taken out.
func second(t testing.TB, written bool) (w *world, one, two []byte) {
	w = newWorld(t, 0, 1, 2, 3)
	w.create(t)
	one, two = w.raw(t, 1), w.raw(t, 2)
	pulled(1)(t, w)
	w.spare("N1", testKB)
	must(t, w.do(CmdDiskReplace, Args{Slot: "disk 1", Disk: "N1"}))
	if written {
		w.put(t, 1, 60, "new ")
	}
	w.sim.Advance(100)
	w.tick(t)
	return w, one, two
}

// F4, row 1.
func TestSecondFailureWithOneParity(t *testing.T) {
	for name, fail := range map[string]func(w *world){
		"the disk is gone": func(w *world) { w.dies(2) },
		"one block can't be read": func(w *world) {
			w.disks["sdc"].Bad = func(b int64, _ bool) bool { return b == 8+290 }
		},
		"a write fails": func(w *world) { // the driver keeps the disk and only counts it
			must(t, w.sim.Command("set wrerror 2"))
			w.at(2, func(d *sim.Device) error {
				if _, err := d.WriteAt(make([]byte, 4096), 400*4096); err == nil {
					t.Error("the program should hear of it")
				}
				return nil
			})
		},
		"the rebuild ended before anyone looked": func(w *world) {
			w.dies(2)
			for w.sim.Advance(1000) {
			}
		},
		"the daemon was away": func(w *world) {
			w.dies(2)
			w.sim.Advance(30)
			w.restart(t)
			must(t, w.e.Boot())
		},
	} {
		t.Run(name, func(t *testing.T) {
			w, one, two := second(t, false)
			fail(w)
			w.sim.Advance(200)
			if !w.writable {
				t.Fatal("the test doesn't start right")
			}
			w.tick(t)
			v := w.e.View()
			if v.State != Started || v.Status.Syncing() || w.writable || v.Recovery == nil || v.Recovery.Kind != SecondDuringRebuild {
				t.Fatalf("still going: %s, writable %v, %s", v.State, w.writable, told(v.Recovery))
			}
			t.Log(told(v.Recovery))
			if r := v.Recovery; !slices.Equal(r.Safe, []int{3}) || !slices.Equal(r.Doubtful, []int{2}) || !slices.Equal(r.FromParity, []int{1}) ||
				r.Options[0].Command != CmdAllowWrites || !r.Options[0].Best || !strings.Contains(r.Options[0].Text, "cables of disk 2") ||
				r.Options[1].Command != CmdDiskRestore || !strings.Contains(r.Options[1].Text, "S1") || !strings.Contains(r.Text, "The files on disk 3 are safe") {
				t.Errorf("%+v", r)
			}
			if h := w.e.History(); h[len(h)-1].Kind != Done || h[len(h)-1].Op == 0 || len(w.reports) != 1 {
				t.Error("no journal or report")
			}
			was := w.snapshot(t)
			w.everythingRefused(t)
			for range 3 {
				w.tick(t)
			}
			if !bytes.Equal(w.reads(t, 3), w.raw(t, 3)) {
				t.Error("the safe disk can't be read")
			}
			// Nothing begins by itself, also not after a restart.
			w.boot(t)
			must(t, w.e.Boot())
			if v := w.e.View(); v.Recovery == nil || v.Recovery.Kind != SecondDuringRebuild {
				t.Error("forgotten after a restart")
			}
			p := w.plan(t, CmdStart, Args{})
			if len(p.Steps) != 2 || !strings.Contains(p.Steps[1], "only be read") {
				t.Error(p.Steps)
			}
			must(t, w.e.Confirm(p.Token))
			w.tick(t)
			if w.writable || w.e.View().State != Started {
				t.Error("writable after a restart")
			}
			w.untouched(t, was, "newN1")

			// It was only a cable.
			must(t, w.do(CmdStop, Args{}))
			bad := w.disks["sdc"].Bad
			if bad != nil {
				if err := w.do(CmdAllowWrites, Args{}); err == nil && name == "the disk is gone" {
					t.Error("allowed writing although the disk can't be read")
				}
				w.disks["sdc"].Bad = nil
			}
			must(t, w.do(CmdRescan, Args{}))
			if w.e.View().Recovery != nil && name != "one block can't be read" {
				must(t, w.do(CmdAllowWrites, Args{}))
			}
			if name == "the rebuild ended before anyone looked" {
				must(t, w.do(CmdDiskReplace, Args{Slot: "disk 1", Disk: "N1", Erase: "N1"}))
			} else {
				must(t, w.do(CmdStart, Args{}))
			}
			w.end(t)
			if name != "a write fails" { // that block is lost, and parity doesn't match it
				w.good(t, 1, one)
				if !bytes.Equal(w.raw(t, 2), two) {
					t.Error("disk 2 isn't what it was")
				}
			}
		})
	}
}

// The original disk goes back in. With nothing written meanwhile everything must be
// exactly as before. With writes, exactly those places may differ, and the array must
// say that it's out of date until a check has settled it.
func TestOriginalDiskPutBack(t *testing.T) {
	for _, written := range []bool{false, true} {
		for _, dead := range []bool{true, false} {
			t.Run(fmt.Sprintf("written %v, dead %v", written, dead), func(t *testing.T) {
				w, one, two := second(t, written)
				healed := false // a drive gives a bad block another place when it's written
				w.disks["sdc"].Bad = func(b int64, write bool) bool {
					healed = healed || write && !dead && b == 8+301
					return dead || b == 8+301 && !healed
				}
				w.sim.Advance(300)
				w.tick(t)
				must(t, w.do(CmdStop, Args{}))
				w.spare("OTHER", testKB)
				r := func(why string, a Args) { t.Helper(); w.refuses(t, why, CmdDiskRestore, a) }
				r("isn't in use", Args{Slot: "disk 9", Disk: "S1"})
				r("is in order", Args{Slot: "disk 3", Disk: "S1"})
				r("original was Maker_Model_S1", Args{Slot: "disk 1"})
				r("isn't the original disk", Args{Slot: "disk 1", Disk: "OTHER"})
				r("isn't the original disk", Args{Slot: "disk 1", Disk: "N1"})
				maps.Copy(w.disks, w.away)
				was := w.snapshot(t)
				p := w.plan(t, CmdDiskRestore, Args{Slot: "disk 1", Disk: "S1"})
				t.Logf("%q\nerases %q\nrisks %q", p.Steps, p.Erases, p.Risks)
				if len(p.Erases) != 1 || !strings.Contains(p.Erases[0], "written to disk 1 after Maker_Model_S1 was taken out") || !risky(p, "S1 is out of date") || risky(p, "disk 2 can't be read") != dead {
					t.Error("the plan doesn't say what it means")
				}
				must(t, w.e.Confirm(p.Token))
				w.untouched(t, was)
				stale := func(when string) {
					t.Helper()
					v := w.e.View()
					if !slices.ContainsFunc(v.Faults, func(f Fault) bool { return f.Slot == 1 && strings.Contains(f.Text, "is out of date") }) {
						t.Errorf("%s: looks like a clean array: %+v", when, v.Faults)
					}
				}
				stale("started")
				if v := w.e.View(); v.State != Started || w.writable || v.Recovery == nil || slices.Contains(v.Recovery.Safe, 1) {
					t.Fatalf("%s %s", v.State, told(v.Recovery))
				}
				if !bytes.Equal(w.reads(t, 1), one) {
					t.Error("disk 1 isn't the original")
				}
				diff := func(a, b []byte) (n []int) {
					for i := 0; i < len(a); i += 4096 {
						if !bytes.Equal(a[i:i+4096], b[i:i+4096]) {
							n = append(n, i/4096+1)
						}
					}
					return n
				}
				got := diff(w.reads(t, 2), two)
				if written && dead && !slices.Equal(got, []int{60}) || !(written && dead) && len(got) != 0 {
					t.Error("disk 2 differs at ", got)
				}
				w.everythingRefused(t)
				w.untouched(t, was)
				must(t, w.do(CmdStop, Args{}))
				w.boot(t)
				must(t, w.e.Boot())
				stale("after a restart")

				// The way out: replace the failing disk, and let a check settle parity.
				if !dead {
					w.disks["sdc"].Bad = nil
				}
				p = w.plan(t, CmdAllowWrites, Args{})
				if !risky(p, "out of date") {
					t.Error(p.Risks)
				}
				must(t, w.e.Confirm(p.Token))
				stale("writable")
				w.refuses(t, "put back", CmdDiskAdd, Args{})
				if dead {
					p := w.plan(t, CmdDiskReplace, Args{Slot: "disk 2", Disk: "OTHER"})
					if !risky(p, "was put back") {
						t.Error(p.Risks)
					}
					must(t, w.e.Confirm(p.Token))
					w.end(t)
				} else {
					must(t, w.do(CmdStart, Args{}))
				}
				stale("rebuilt")
				if c, err := w.e.Tick(Schedule{Every: "month", Day: 1, Correct: true}); c != "" || err != nil {
					t.Error("something began by itself: ", c, err)
				}
				w.now = w.now.Add(time.Minute)
				must(t, w.do(CmdCheck, Args{Correct: true}))
				for w.sim.Advance(1000) {
				}
				if n := w.e.View().Status.SyncErrors; (n > 0) != (written && !dead) {
					t.Error("differences: ", n)
				}
				w.tick(t)
				w.tick(t)
				if v := w.e.View(); len(v.Faults) != 0 || v.Recovery != nil {
					t.Errorf("%+v %s", v.Faults, told(v.Recovery))
				}
				w.now = w.now.Add(time.Minute)
				must(t, w.do(CmdCheck, Args{}))
				for w.sim.Advance(1000) {
				}
				if n := w.e.View().Status.SyncErrors; n != 0 {
					t.Error("parity is still wrong: ", n)
				}
			})
		}
	}
}

// If the original can't be read either, everything must be as it was.
func TestOriginalDiskIsBadToo(t *testing.T) {
	for name, spoil := range map[string]func(d *sim.Disk){
		"can't be read": func(d *sim.Disk) { d.Bad = func(int64, bool) bool { return true } },
		"no files on it": func(d *sim.Disk) {
			d.WriteAt(make([]byte, 4096), 32<<10)
		},
	} {
		w, _, _ := second(t, false)
		w.dies(2)
		w.sim.Advance(50)
		w.tick(t)
		must(t, w.do(CmdStop, Args{}))
		maps.Copy(w.disks, w.away)
		spoil(w.disks["sdb"])
		file, was := string(w.file), w.snapshot(t)
		err := w.do(CmdDiskRestore, Args{Slot: "disk 1", Disk: "S1"})
		if err == nil || !strings.Contains(err.Error(), "Everything is as it was") {
			t.Fatal(name, ": ", err)
		}
		v := w.e.View()
		if string(w.file) != file || v.State != Stopped || w.open || len(v.Faults) != 1 || v.Recovery.Kind != SecondDuringRebuild {
			t.Errorf("%s: %s %+v", name, v.State, v.Faults)
		}
		w.untouched(t, was)
		if h := w.e.History(); h[len(h)-1].Kind != Failed {
			t.Error(name, ": recorded as ", h[len(h)-1].Kind)
		}
	}
}

// F4, row 2: both routes, from two working parity disks to two identical disks.
func TestTwoFailuresWithTwoParities(t *testing.T) {
	pairs := [][2]int{{1, 2}, {3, 1}, {2, 0}, {0, 2}, {1, 29}, {29, 1}, {0, 29}}
	for _, p := range pairs {
		for _, route := range []string{"finish", "together", "both missing"} {
			a, b := p[0], p[1]
			t.Run(fmt.Sprintf("%s then %s, %s", SlotName(a), SlotName(b), route), func(t *testing.T) {
				w := twoOut(t, a, b, route)
				v := w.e.View()
				if v.State != Started || len(v.Faults) != 0 || v.Recovery != nil {
					t.Errorf("%s %+v", v.State, v.Faults)
				}
			})
		}
	}
}

// twoOut goes one whole route and checks the result.
func twoOut(t testing.TB, a, b int, route string) *world {
	t.Helper()
	w := newWorld(t, 0, 1, 2, 3, 29)
	w.create(t)
	wantA, wantB := w.raw(t, a), w.raw(t, b)
	w.spare("NA", testKB)
	w.spare("NB", testKB)
	w.walk(t, a, b, route)
	for slot, want := range map[int][]byte{a: wantA, b: wantB} {
		if got := w.raw(t, slot); !bytes.Equal(got, want) {
			t.Fatalf("%s isn't identical", SlotName(slot))
		}
	}
	must(t, w.do(CmdCheck, Args{}))
	for w.sim.Advance(1000) {
	}
	if n := w.e.View().Status.SyncErrors; n != 0 {
		t.Fatal("parity is wrong: ", n)
	}
	w.tick(t)
	return w
}

func (w *world) walk(t testing.TB, a, b int, route string) {
	t.Helper()
	both := route != "finish"
	if route == "both missing" {
		w.unplug(a)
		pulled(b)(t, w)
		p := w.plan(t, CmdDiskReplace, Args{Slot: SlotName(a), Disk: "NA"})
		if !risky(p, SlotName(b)+" is missing too") {
			t.Error(p.Risks)
		}
		must(t, w.e.Confirm(p.Token))
	} else {
		pulled(a)(t, w)
		must(t, w.do(CmdDiskReplace, Args{Slot: SlotName(a), Disk: "NA"}))
		done := testKB / 4 * 3 / 4
		if both {
			done = 50
		}
		w.sim.Advance(done)
		w.tick(t)
		w.dies(b) // and the driver gives up on it when a write fails
		must(t, w.sim.Command(fmt.Sprintf("set wrerror %d", b)))
		w.fails(t, b)
	}
	w.sim.Advance(1)
	w.tick(t)
	v := w.e.View()
	if v.State != Working || v.Recovery == nil || v.Recovery.Kind != TwoCovered || !w.writable {
		t.Fatalf("%s %s", v.State, told(v.Recovery))
	}
	t.Log(told(v.Recovery))
	best := v.Recovery.Options[0]
	if !best.Best || route != "both missing" && (best.Command == CmdStop) != both {
		t.Error("recommends the wrong way: ", told(v.Recovery))
	}
	if !both {
		w.end(t)
		if r := w.e.View().Rebuild; r.Verdict != Good || r.Slot != a {
			t.Fatalf("%+v", r)
		}
		if o := w.e.View(); o.Recovery != nil || len(o.Faults) != 1 {
			t.Errorf("%+v", o.Faults)
		}
	}
	must(t, w.do(CmdStop, Args{}))
	p := w.plan(t, CmdDiskReplace, Args{Slot: SlotName(b), Disk: "NB"})
	last := p.Steps[len(p.Steps)-1]
	if together := strings.Contains(last, "together"); together != both {
		t.Error(last)
	}
	must(t, w.e.Confirm(p.Token))
	if r := w.e.View().Rebuild; len(r.each()) != map[bool]int{true: 2, false: 1}[both] {
		t.Errorf("%+v", r)
	}
	w.end(t)
	w.tick(t)
}

// fails makes the driver write to a slot that is broken now. The bytes are those
// that are there already.
func (w *world) fails(t testing.TB, slot int) {
	t.Helper()
	from := slot
	if isParity(slot) {
		from = 3 // any data disk that still works: its parity is written too
	}
	b := make([]byte, 4096)
	w.at(from, func(d *sim.Device) error {
		d.ReadAt(b, 33*4096)
		_, err := d.WriteAt(b, 33*4096)
		return err
	})
	if s := w.e.View().Status.Slot[slot]; s.State&enabled != 0 {
		t.Fatalf("the driver didn't give up on %s: %+v", SlotName(slot), s)
	}
}

// F4, row 3.
func TestMoreFailuresThanParity(t *testing.T) {
	for name, c := range map[string]struct {
		slots  []int
		breaks func(t *testing.T, w *world)
		lost   []int
	}{
		"one parity, one disk out, another fails": {[]int{0, 1, 2, 3}, func(t *testing.T, w *world) {
			pulled(1)(t, w)
			must(t, w.do(CmdStart, Args{}))
			w.tick(t)
			w.dies(2)
			w.at(1, func(d *sim.Device) error { d.ReadAt(make([]byte, 4096), 30*4096); return nil })
		}, []int{1}},
		"two parities, two disks being rebuilt, a third fails": {[]int{0, 1, 2, 3, 29}, func(t *testing.T, w *world) {
			w.unplug(1)
			pulled(2)(t, w)
			must(t, w.do(CmdDiskReplace, Args{Slot: "disk 1", Disk: "N1"}))
			must(t, w.do(CmdStop, Args{}))
			must(t, w.do(CmdDiskReplace, Args{Slot: "disk 2", Disk: "N2"}))
			w.sim.Advance(50)
			w.tick(t)
			w.dies(3)
			w.sim.Advance(50)
		}, []int{1, 2}},
		"two parities, two disks out, a write to the third fails": {[]int{0, 1, 2, 3, 29}, func(t *testing.T, w *world) {
			w.unplug(1)
			pulled(2)(t, w)
			must(t, w.do(CmdStart, Args{}))
			w.tick(t)
			must(t, w.sim.Command("set wrerror 3"))
			w.at(3, func(d *sim.Device) error { d.WriteAt(make([]byte, 4096), 70*4096); return nil })
		}, []int{1, 2}},
		"no parity": {[]int{1, 2, 3}, func(t *testing.T, w *world) {
			must(t, w.do(CmdStart, Args{}))
			w.tick(t)
			w.dies(2)
			w.at(2, func(d *sim.Device) error { d.ReadAt(make([]byte, 4096), 30*4096); return nil })
		}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t, c.slots...)
			w.create(t)
			w.spare("N1", testKB)
			w.spare("N2", testKB)
			c.breaks(t, w)
			w.tick(t)
			v := w.e.View()
			if v.Recovery == nil || v.Recovery.Kind != BeyondParity || w.writable || v.Status.Syncing() {
				t.Fatalf("%s, writable %v: %s", v.State, w.writable, told(v.Recovery))
			}
			t.Log(told(v.Recovery))
			m, _ := w.e.notes()
			if !slices.Equal(m.Hold.Lost, c.lost) || len(w.reports) != 1 || w.kept == 0 {
				t.Errorf("%+v, %d reports", m.Hold, len(w.reports))
			}
			states := func() (n []uint32) {
				sb, err := superblock.Parse(w.file)
				must(t, err)
				for _, d := range sb.Disks {
					n = append(n, d.State)
				}
				return n
			}
			now, was := states(), w.snapshot(t)
			w.everythingRefused(t)
			for range 5 {
				w.tick(t)
			}
			must(t, w.do(CmdStop, Args{}))
			must(t, w.do(CmdStart, Args{}))
			w.tick(t)
			if w.writable || w.e.View().State != Started || !slices.Equal(states(), now) {
				t.Error("the state wasn't kept, or something began: ", w.e.View().State)
			}
			w.untouched(t, was, "newN1", "newN2")
		})
	}
	// Too many missing disks at the start: the driver refuses by itself.
	w := newWorld(t, 0, 1, 2, 3)
	w.create(t)
	w.unplug(1)
	pulled(2)(t, w)
	v := w.e.View()
	if v.State != Blocked || v.Recovery == nil || v.Recovery.Kind != BeyondParity || v.Recovery.Options[0].Command != CmdRescan || !slices.Equal(v.Recovery.Safe, []int{3}) {
		t.Errorf("%s %s", v.State, told(v.Recovery))
	}
	w.refuses(t, "still belongs", CmdDiskRestore, Args{Slot: "disk 1", Disk: "S1"})
}

// A plan from before the failure isn't carried out after it.
func TestPlanFromBeforeTheFailure(t *testing.T) {
	w := newWorld(t, 0, 1, 2, 3)
	w.create(t)
	pulled(1)(t, w)
	must(t, w.do(CmdStartMaintenance, Args{}))
	w.ill = map[int]Exam{3: {FS: "toy", Kind: DamagedFiles, Fixable: true}}
	a := Args{Slot: "disk 3"}
	must(t, w.do(CmdDiskCheck, a))
	p := w.plan(t, CmdDiskRepair, a)
	w.tick(t)
	w.dies(2)
	w.at(1, func(d *sim.Device) error { d.ReadAt(make([]byte, 4096), 30*4096); return nil })
	w.tick(t)
	if err := w.e.Confirm(p.Token); !errors.Is(err, ErrMoved) || w.repairs != nil {
		t.Error(err, w.repairs)
	}
}

// The second disk fails together with the server, so nobody saw it happen.
func TestFoundAfterRestart(t *testing.T) {
	w, one, two := second(t, false)
	w.unplug(2)
	w.boot(t)
	must(t, w.e.Boot())
	v := w.e.View()
	if v.State != Blocked || v.Recovery == nil || len(v.Recovery.Options) < 2 || v.Recovery.Options[1].Command != CmdDiskRestore {
		t.Fatalf("%s %s", v.State, told(v.Recovery))
	}
	w.disks["sdb"] = w.away["sdb"]
	must(t, w.do(CmdDiskRestore, Args{Slot: "disk 1", Disk: "S1"}))
	w.tick(t)
	if v := w.e.View(); v.State != Started || w.writable || len(v.Faults) != 2 {
		t.Errorf("%s %+v", v.State, v.Faults)
	}
	if !bytes.Equal(w.reads(t, 1), one) || !bytes.Equal(w.reads(t, 2), two) {
		t.Error("files were lost")
	}
}

// A parity check that was running keeps its place, and nothing resumes it.
func TestFailureDuringCheck(t *testing.T) {
	w := newWorld(t, 0, 1, 2, 3, 29)
	w.create(t)
	w.unplug(1)
	pulled(2)(t, w)
	must(t, w.do(CmdStart, Args{}))
	must(t, w.do(CmdCheck, Args{}))
	w.sim.Advance(50)
	w.tick(t)
	w.dies(3)
	w.sim.Advance(50)
	for range 3 {
		if c, err := w.e.Tick(Schedule{Every: "month", Day: 1, Correct: true}); c != "" || err != nil {
			t.Fatal(c, err)
		}
	}
	v := w.e.View()
	if v.Status.Syncing() || w.writable || v.Recovery == nil || v.Recovery.Kind != BeyondParity {
		t.Fatalf("%s %s", v.State, told(v.Recovery))
	}
	w.refuses(t, "nothing may be written", CmdResume, Args{})
	must(t, w.do(CmdStop, Args{}))
}

// A program that keeps writing: the attempt is repeated until it works.
func TestStubbornWriter(t *testing.T) {
	w, _, _ := second(t, false)
	w.stubborn = true
	w.dies(2)
	w.sim.Advance(50)
	w.tick(t)
	if v := w.e.View(); v.Status.Syncing() || !strings.Contains(v.Recovery.Text, "disk 1 can still be written to") {
		t.Error(told(v.Recovery))
	}
	w.stubborn = false
	w.tick(t)
	if v := w.e.View(); w.writable || strings.Contains(v.Recovery.Text, "can still be written to") {
		t.Error(told(v.Recovery))
	}
}

// Errors that parity can repair aren't a reason to stop anything.
func TestRepairedErrorsDontStopTheArray(t *testing.T) {
	w := newWorld(t, 0, 1, 2, 3)
	w.create(t)
	must(t, w.do(CmdStart, Args{}))
	w.tick(t)
	must(t, w.sim.Command("set rderror 2"))
	w.reads(t, 2)
	w.tick(t)
	failNow := func() { // now disk 1 fails, after disk 2's error was repaired
		must(t, w.sim.Command("set wrerror 1"))
		w.put(t, 1, 50, "x")
	}
	failNow()
	w.tick(t)
	v := w.e.View()
	if v.Recovery != nil || !w.writable || v.Status.Slot[2].NumErrors != 1 || v.Status.Slot[1].State&enabled != 0 {
		t.Errorf("%s %+v", told(v.Recovery), v.Faults)
	}
	// With two parity disks, a rebuild survives an error on another disk.
	w = newWorld(t, 0, 1, 2, 3, 29)
	w.create(t)
	want := w.raw(t, 1)
	pulled(1)(t, w)
	w.spare("N1", testKB)
	must(t, w.do(CmdDiskReplace, Args{Slot: "disk 1", Disk: "N1"}))
	w.sim.Advance(20)
	must(t, w.sim.Command("set rderror 2"))
	w.sim.Advance(20)
	w.tick(t)
	if v := w.e.View(); v.State != Working || v.Recovery != nil {
		t.Errorf("%s %s", v.State, told(v.Recovery))
	}
	w.end(t)
	w.good(t, 1, want)
}

// F5.
func TestUnmountable(t *testing.T) {
	maintenance := func(t *testing.T, w *world) {
		must(t, w.do(CmdStartMaintenance, Args{}))
	}
	a := Args{Slot: "disk 1"}
	for kind, why := range map[Ailment]string{Encrypted: "needs its key", Unrecognised: "don't format it", Foreign: "can't be used by this system", "": "in order"} {
		w := newWorld(t, 0, 1, 2, 3)
		w.create(t)
		maintenance(t, w)
		w.refuses(t, "checked first", CmdDiskRepair, a)
		w.ill = map[int]Exam{1: {FS: "toy", Kind: kind}}
		must(t, w.do(CmdDiskCheck, a))
		w.refuses(t, why, CmdDiskRepair, a)
		if w.repairs != nil {
			t.Error(w.repairs)
		}
	}
	w := newWorld(t, 0, 1, 2, 3)
	w.create(t)
	must(t, w.do(CmdStart, Args{}))
	w.refuses(t, "started", CmdDiskRepair, a)
	must(t, w.do(CmdStop, Args{}))
	maintenance(t, w)
	w.refuses(t, "no filesystem", CmdDiskCheck, Args{Slot: "parity"})
	w.ill = map[int]Exam{1: {FS: "toy", Kind: DamagedFiles, Text: "bad tree"}}
	must(t, w.do(CmdDiskCheck, a))
	w.refuses(t, "no repair for this damage that is safe enough", CmdDiskRepair, a)

	// Plain damage.
	w.ill[1] = Exam{FS: "toy", Kind: DamagedFiles, Text: "bad header", Fixable: true}
	must(t, w.do(CmdDiskCheck, a))
	w.refuses(t, "doesn't have to be discarded", CmdDiskRepair, Args{Slot: "disk 1", Discard: true})
	p := w.plan(t, CmdDiskRepair, a)
	if len(p.Erases) != 0 {
		t.Error(p.Erases)
	}
	must(t, w.e.Confirm(p.Token))
	if x, ok := w.e.Examined(1); !ok || x.Kind != "" || !slices.Equal(w.repairs, []string{"repair toy false"}) {
		t.Errorf("%+v %v %q", x, ok, w.repairs)
	}
	// A repair needs a check from after the last start.
	w.ill[1] = Exam{FS: "toy", Kind: DamagedFiles, Fixable: true}
	must(t, w.do(CmdDiskCheck, a))
	must(t, w.do(CmdStop, Args{}))
	must(t, w.do(CmdDiskUnassign, Args{Slot: "disk 1"}))
	maintenance(t, w)
	w.refuses(t, "checked first", CmdDiskRepair, a)
	must(t, w.do(CmdDiskCheck, a))
	if p := w.plan(t, CmdDiskRepair, a); !risky(p, "contents come from parity") || !risky(p, "Keep it: its filesystem may still be in order") {
		t.Error(p.Risks)
	}

	// The journal: first the way that loses nothing. Discarding it is another question.
	w = newWorld(t, 0, 1, 2, 3)
	w.create(t)
	maintenance(t, w)
	stuck := Exam{FS: "toy", Kind: PendingJournal, Journal: true, Fixable: true}
	w.ill = map[int]Exam{1: stuck}
	must(t, w.do(CmdDiskCheck, a))
	p = w.plan(t, CmdDiskRepair, a)
	if len(p.Erases) != 0 || !strings.Contains(p.Steps[0], "journal are applied") {
		t.Errorf("%+v", p)
	}
	if err := w.e.Confirm(p.Token); err == nil || !strings.Contains(err.Error(), "loses the last changes") || !slices.Equal(w.repairs, []string{"replay"}) {
		t.Error(err, w.repairs)
	}
	must(t, w.do(CmdDiskCheck, a))
	p = w.plan(t, CmdDiskRepair, Args{Slot: "disk 1", Discard: true})
	if len(p.Erases) != 1 || !strings.Contains(p.Erases[0], "shortly before it was last in use may be lost") {
		t.Error(p.Erases)
	}
	must(t, w.e.Confirm(p.Token))
	if !slices.Equal(w.repairs, []string{"replay", "repair toy true"}) {
		t.Error(w.repairs)
	}
	w.ill[1], w.replays, w.repairs = stuck, true, nil
	must(t, w.do(CmdDiskCheck, a))
	must(t, w.do(CmdDiskRepair, a))
	if !slices.Equal(w.repairs, []string{"replay"}) {
		t.Error(w.repairs)
	}
	must(t, w.do(CmdCheck, Args{}))
	for w.sim.Advance(1000) {
	}
	if n := w.e.View().Status.SyncErrors; n != 0 {
		t.Error("parity is wrong after repairs: ", n)
	}
}

// F2.2 and F5 together: an emulated disk with a damaged filesystem is repaired before
// it's rebuilt, and the rebuilt disk has the repair.
func TestRepairBeforeRebuild(t *testing.T) {
	w := newWorld(t, 0, 1, 2, 3)
	w.create(t)
	want := w.raw(t, 1)
	must(t, w.do(CmdStart, Args{}))
	w.put(t, 1, 0, "rubbish ")
	must(t, w.do(CmdStop, Args{}))
	pulled(1)(t, w)
	w.spare("N1", testKB)
	a := Args{Slot: "disk 1", Disk: "N1"}
	if err := w.do(CmdDiskReplace, a); err == nil || !strings.Contains(err.Error(), "would copy that fault") {
		t.Fatal(err)
	}
	must(t, w.do(CmdStartMaintenance, Args{}))
	must(t, w.do(CmdDiskCheck, a))
	must(t, w.do(CmdDiskRepair, a))
	must(t, w.do(CmdStop, Args{}))
	must(t, w.do(CmdDiskReplace, a))
	w.end(t)
	w.good(t, 1, want)
}

func TestDiagnosticsHidePrivateThings(t *testing.T) {
	w, _, _ := second(t, false)
	w.kernel = []string{
		"md: recovery thread: check P ...", "sd 2:0:0:0: [sdc] Attached SCSI disk, serial Maker_Model_S2",
		"XFS (nmd1p1): Metadata corruption detected at 0x123, \"holiday photos\"", "BTRFS warning: checksum error, path: secret/diary.txt",
		"usb 1-1: SerialNumber: 0123ABCD", "nmdcmd (3): import 4 sdx1 64 2048 0 Other_Disk_XYZ9", "nmd: import disk4: (sdx1) Other_Disk_XYZ9 size: 2048 ",
		"audit: user=anna exe=\"/usr/bin/login\"", "md: opening /mnt/disk1/Letters/to-anna.doc failed, /dev/sdc fine, /dev/nmd2p1 too",
		"nmd: key 00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff",
	}
	_, err := w.e.note(Record{Kind: Begin, Command: CmdStop})
	must(t, err)
	_, err = w.e.note(Record{Op: 1, Kind: Stuck, Step: 1, Text: "disk 1 can't be unmounted: /mnt/disk1/Letters/to-anna.doc and Maker_Model_S1"})
	must(t, err)
	b, err := w.e.Diagnostics()
	must(t, err)
	text := string(b)
	for _, x := range []string{"anna", "Letters", "diary", "holiday", "Maker", "00112233", "_S1", "_N1", "0123ABCD", "XYZ9"} {
		if strings.Contains(text, x) {
			t.Errorf("the report has %q in it", x)
		}
	}
	for _, x := range []string{"disk 2: bits 7", "rebuild of disk 1", "/dev/nmd2p1 too", "kernel: md: recovery", "import 4 sdx1 64 2048 0 <a disk>", "import disk4: (sdx1) <a disk> size: 2048", "<the disk of disk 1"} {
		if !strings.Contains(text, x) {
			t.Errorf("the report doesn't have %q in it", x)
		}
	}
	if t.Failed() {
		t.Log(text)
	}
}

// Power cuts at every moment: while writing is being stopped, while the original is
// put back, and on both routes with two parity disks.
func TestFailuresPowerCuts(t *testing.T) {
	var cuts atomic.Int32
	t.Cleanup(func() { t.Log(cuts.Load(), " power cuts") })
	// each runs f with the power going out at every possible moment, and then after.
	each := func(t *testing.T, ready func() *world, f, after func(w *world)) {
		for _, journal := range []bool{false, true} {
			for at := 1; ; at++ {
				w := ready()
				if journal {
					w.store.cut, w.store.rnd = at, rand.New(rand.NewSource(int64(at)))
				} else {
					w.fuse = at
				}
				powered(func() { f(w) })
				done := w.fuse > 0 || w.store.cut > 0
				w.fuse, w.store.cut = 0, 0
				if !done {
					cuts.Add(1)
					w.boot(t)
					must(t, w.e.Boot())
					if w.e.View().State == Unsettled {
						must(t, w.do(CmdSettle, Args{}))
					}
				}
				after(w)
				if done {
					break
				}
			}
		}
	}
	t.Run("stopping", func(t *testing.T) {
		t.Parallel()
		var one []byte
		each(t, func() *world {
			w, a, _ := second(t, false)
			one = a
			w.dies(2)
			w.sim.Advance(50)
			return w
		}, func(w *world) { w.e.Tick(Schedule{Every: "off"}) }, func(w *world) {
			v := w.e.View()
			if v.State == Started { // it wasn't cut
				must(t, w.do(CmdStop, Args{}))
			}
			if v := w.e.View(); v.State != Stopped {
				t.Fatal(v.State, v.Err)
			}
			// The disk is still dead. Whatever was noted, starting leads to read-only.
			err := w.do(CmdStart, Args{})
			w.sim.Advance(20)
			w.tick(t) // this also works while a change is unsettled
			if w.e.View().State == Unsettled {
				must(t, w.do(CmdSettle, Args{}))
			} else if err != nil {
				t.Fatal(err)
			}
			if v := w.e.View(); w.writable || v.Status.Syncing() || v.Recovery == nil || v.Recovery.Kind != SecondDuringRebuild {
				t.Fatalf("%s writable %v, %s", v.State, w.writable, told(v.Recovery))
			}
			must(t, w.do(CmdStop, Args{}))
			w.disks["sdc"].Bad = nil
			must(t, w.do(CmdAllowWrites, Args{}))
			must(t, w.do(CmdStart, Args{}))
			w.end(t)
			w.good(t, 1, one)
		})
	})
	t.Run("putting back", func(t *testing.T) {
		t.Parallel()
		var one, two []byte
		var was map[string][]byte
		each(t, func() *world {
			var w *world
			w, one, two = second(t, false)
			w.dies(2)
			w.sim.Advance(50)
			w.tick(t)
			must(t, w.do(CmdStop, Args{}))
			maps.Copy(w.disks, w.away)
			was = w.snapshot(t)
			return w
		}, func(w *world) { must(t, w.do(CmdDiskRestore, Args{Slot: "disk 1", Disk: "S1"})) }, func(w *world) {
			w.untouched(t, was)
			v := w.e.View()
			if v.Recovery == nil || len(v.Faults) == 0 {
				t.Fatal("looks like a clean array")
			}
			if v.State == Started {
				must(t, w.do(CmdStop, Args{}))
			}
			if v := w.e.View(); v.Status.Slot[1].ID != "Maker_Model_S1" || v.State == Blocked { // not done yet: again
				must(t, w.do(CmdDiskRestore, Args{Slot: "disk 1", Disk: "S1"}))
			} else if err := w.do(CmdStart, Args{}); err != nil {
				t.Fatal(v.State, err)
			}
			w.tick(t)
			v = w.e.View()
			if w.writable || v.State != Started || !slices.ContainsFunc(v.Faults, func(f Fault) bool { return strings.Contains(f.Text, "out of date") }) {
				t.Fatalf("%s %+v", v.State, v.Faults)
			}
			if !bytes.Equal(w.reads(t, 1), one) || !bytes.Equal(w.reads(t, 2), two) {
				t.Fatal("files were lost")
			}
			w.untouched(t, was)
		})
	})
	for _, route := range []string{"together", "finish"} {
		t.Run(route, func(t *testing.T) {
			t.Parallel()
			var one, two []byte
			each(t, func() *world {
				w := newWorld(t, 0, 1, 2, 3, 29)
				w.create(t)
				one, two = w.raw(t, 1), w.raw(t, 2)
				w.spare("NA", testKB)
				w.spare("NB", testKB)
				pulled(1)(t, w)
				must(t, w.do(CmdDiskReplace, Args{Slot: "disk 1", Disk: "NA"}))
				w.sim.Advance(100)
				w.dies(2)
				w.fails(t, 2)
				if route == "finish" {
					w.end(t)
				}
				must(t, w.do(CmdStop, Args{}))
				return w
			}, func(w *world) {
				must(t, w.do(CmdDiskReplace, Args{Slot: "disk 2", Disk: "NB"}))
				w.sim.Advance(150)
			}, func(w *world) {
				v := w.e.View()
				if v.State == Working {
					w.end(t)
				} else {
					must(t, w.do(CmdStart, Args{})) // rebuilds what is in place
					if !bytes.Equal(w.reads(t, 1), one) || !bytes.Equal(w.reads(t, 2), two) {
						t.Fatal("files were lost")
					}
					w.end(t)
					if w.e.View().Status.Slot[2].State != 7 {
						must(t, w.do(CmdStop, Args{}))
						must(t, w.do(CmdDiskReplace, Args{Slot: "disk 2", Disk: "NB", Erase: "NB"}))
						w.end(t)
					}
				}
				if !bytes.Equal(w.raw(t, 1), one) {
					t.Fatal("disk 1 isn't identical")
				}
				if len(w.e.View().Faults) != 0 {
					t.Fatalf("%+v", w.e.View().Faults)
				}
				w.good(t, 2, two)
			})
		})
	}
}
