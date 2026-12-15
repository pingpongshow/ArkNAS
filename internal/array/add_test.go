package array

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"arrayinspect/internal/driver"
	"arrayinspect/internal/driver/sim"
)

func (w *world) Blank(c *Candidate) (bool, error) {
	if c.Current == nil {
		return false, nil
	}
	return blank(w.disks[c.Name], c.Current.Start, c.Current.Start+c.Current.Bytes)
}

func (w *world) BlankSlot(s *driver.Status, slot int) (ok bool, err error) {
	err = w.at(slot, func(d *sim.Device) error {
		ok, err = blank(d, 0, int64(s.Slot[slot].SizeKB)*1024)
		return err
	})
	return ok, err
}

const wipePart = 256 << 10

func (w *world) Wipe(c *Candidate, fromKB uint64, check bool, step func(uint64) error) error {
	d := w.disks[c.Name]
	for at := int64(fromKB) * 1024; at < c.Current.Bytes&^4095; at += wipePart {
		if w.wipeFor > 0 {
			if w.wipeFor--; w.wipeFor == 0 {
				return errGone
			}
		}
		b := make([]byte, min(wipePart, c.Current.Bytes&^4095-at))
		if check {
			if _, err := d.ReadAt(b, c.Current.Start+at); err != nil {
				return err
			}
			if len(bytes.Trim(b, "\x00")) != 0 {
				return errors.New("the disk didn't keep the zeros")
			}
		} else {
			if w.keeps {
				b[99] = 1
			}
			if _, err := d.WriteAt(b, c.Current.Start+at); err != nil {
				return err
			}
		}
		if err := step(uint64(at+int64(len(b))) / 1024); err != nil {
			return err
		}
	}
	return nil
}

func (w *world) Format(s *driver.Status, slot int, _ string, key Secret) error {
	w.sealed = key
	return w.at(slot, func(d *sim.Device) error { _, err := d.WriteAt(header(s.Slot[slot].SizeKB), 0); return err })
}

// balanced compares the parity disks with the data disks themselves, without the
// driver. Only disks that the driver counts as part of the array are included.
func (w *world) balanced(t testing.TB) {
	t.Helper()
	s := w.e.View().Status
	sum := make([]byte, testKB*1024)
	for i, d := range s.Slot {
		if isParity(i) || d.State != 7 {
			continue
		}
		b := make([]byte, min(len(sum), int(d.SizeKB)*1024))
		_, err := w.disks[d.MemberName].ReadAt(b, 32<<10)
		must(t, err)
		for k := range b {
			sum[k] ^= b[k]
		}
	}
	if p := s.Slot[0]; p.State == 7 {
		b := make([]byte, len(sum))
		_, err := w.disks[p.MemberName].ReadAt(b, 32<<10)
		must(t, err)
		if !bytes.Equal(b, sum) {
			t.Fatal("parity doesn't match the disks")
		}
	}
}

// clean checks with the driver that parity matches, both disks of it.
func (w *world) clean(t testing.TB) {
	t.Helper()
	must(t, w.do(CmdCheck, Args{}))
	for w.sim.Advance(1000) {
	}
	if s := w.e.View().Status; s.SyncErrors != 0 || s.SyncExit != 0 {
		t.Fatal("parity is wrong: ", s.SyncErrors)
	}
	w.balanced(t)
}

func (w *world) tick(t testing.TB) {
	t.Helper()
	if c, err := w.e.Tick(Schedule{Every: "off"}); c != "" || err != nil {
		t.Fatalf("%q %v", c, err)
	}
	w.now = w.now.Add(time.Second)
}

// joined checks that a disk was added, is empty, protected, and can be used.
func (w *world) joined(t testing.TB, slot int) {
	t.Helper()
	w.tick(t)
	v := w.e.View()
	if v.State != Started || v.Adding == nil || v.Adding.Verdict != Good || !v.Adding.Closed || v.Status.Slot[slot].State != 7 || len(v.Faults) != 0 {
		t.Fatalf("not added: %s %+v %+v", v.State, v.Adding, v.Faults)
	}
	must(t, w.do(CmdDiskFormat, Args{Slot: SlotName(slot)}))
	text := bytes.Repeat([]byte("new file"), 512)
	must(t, w.at(slot, func(d *sim.Device) error { _, err := d.WriteAt(text, 9*4096); return err }))
	w.clean(t)
	w.refuses(t, "never formatted", CmdDiskFormat, Args{Slot: SlotName(slot)})
	// The new disk is as well protected as the others.
	must(t, w.do(CmdStop, Args{}))
	m, _ := w.Members()
	name := m[slot].Device
	disk := w.disks[name]
	delete(w.disks, name)
	must(t, w.do(CmdRescan, Args{}))
	must(t, w.do(CmdStart, Args{}))
	must(t, w.at(slot, func(d *sim.Device) error {
		b := make([]byte, 4096)
		_, err := d.ReadAt(b, 9*4096)
		if !bytes.Equal(b, text) {
			t.Error("the new file can't be worked out from parity")
		}
		return err
	}))
	w.disks[name] = disk
}

func TestAdd(t *testing.T) {
	for _, slots := range [][]int{{0, 1, 2, 3}, {0, 1, 2, 3, 29}, {1, 2, 3, 29}} {
		for _, cleared := range []bool{false, true} {
			t.Run(fmt.Sprint(slots, cleared), func(t *testing.T) {
				w := newWorld(t, slots...)
				w.create(t)
				w.spare("N1", testKB, "a partition with photos")
				a := Args{Disk: "n1", Erase: "N1"}
				w.refuses(t, "give its serial number", CmdDiskAdd, Args{Disk: "N1"})
				if cleared {
					w.refuses(t, "give its serial number", CmdDiskClear, Args{Disk: "N1"})
					must(t, w.do(CmdDiskClear, a))
					w.e.jobs.Wait()
					if x := w.e.View().Wipes; len(x) != 1 || !x[0].Clean {
						t.Fatalf("%+v", x)
					}
					a.Erase = ""
				}
				p := w.plan(t, CmdDiskAdd, a)
				t.Logf("%q\nerases %q\nrisks %q", p.Steps, p.Erases, p.Risks)
				if len(p.Erases) == 0 != cleared {
					t.Error("erases: ", p.Erases)
				}
				must(t, w.e.Confirm(p.Token))
				if cleared {
					if len(w.e.View().Wipes) != 0 {
						t.Error("still counts as a cleared disk")
					}
				} else {
					v := w.e.View()
					if v.State != Working || work(v.Status) != "clearing of new disks" || len(v.Faults) != 1 || !strings.Contains(v.Faults[0].Text, "disk 4 (Maker_Model_N1) is being cleared") {
						t.Fatalf("%s %+v", v.State, v.Faults)
					}
					// Parity stays right the whole time, also while files are written.
					for i := byte(1); w.sim.Advance(40); i++ {
						must(t, w.at(1, func(d *sim.Device) error {
							_, err := d.WriteAt(bytes.Repeat([]byte{i}, 4096), int64(i)*7*4096)
							return err
						}))
						w.balanced(t)
					}
				}
				w.joined(t, 4)
			})
		}
	}
}

func TestAddWithoutParity(t *testing.T) {
	w := newWorld(t, 1, 2)
	w.create(t)
	w.spare("N1", testKB)
	p := w.plan(t, CmdDiskAdd, Args{Disk: "N1", Slot: "disk 7"})
	if !risky(p, "no parity") {
		t.Errorf("%q", p.Risks)
	}
	must(t, w.e.Confirm(p.Token))
	w.tick(t)
	if v := w.e.View(); v.State != Started || v.Status.Slot[7].State != 7 || v.Adding.Verdict != Good {
		t.Fatalf("%s %+v", v.State, v.Adding)
	}
	must(t, w.do(CmdDiskFormat, Args{Slot: "disk 7"}))
}

func TestAddParity(t *testing.T) {
	for _, k := range []struct {
		slots []int
		slot  int
	}{{[]int{0, 1, 2, 3}, 29}, {[]int{1, 2, 3}, 0}, {[]int{1, 2, 3}, 29}} {
		w := newWorld(t, k.slots...)
		w.create(t)
		w.spare("SMALL", testKB-512)
		w.spare("P", testKB+512)
		a := Args{Slot: SlotName(k.slot), Disk: "P"}
		w.refuses(t, "too small", CmdDiskAdd, Args{Slot: a.Slot, Disk: "SMALL"})
		p := w.plan(t, CmdDiskAdd, a)
		if !risky(p, "as before") || risky(p, "its data is lost") {
			t.Errorf("%q", p.Risks)
		}
		must(t, w.e.Confirm(p.Token))
		for w.sim.Advance(1000) {
		}
		w.tick(t)
		if v := w.e.View(); v.State != Started || v.Rebuild.Verdict != Good || len(v.Faults) != 0 {
			t.Fatalf("%s %+v %+v", v.State, v.Rebuild, v.Faults)
		}
		w.clean(t)
		// It really protects: a data disk can go.
		want := w.raw(t, 1)
		must(t, w.do(CmdStop, Args{}))
		pulled(1)(t, w)
		must(t, w.do(CmdStart, Args{}))
		must(t, w.at(1, func(d *sim.Device) error {
			if !bytes.Equal(image(t, d, 0), want) {
				t.Error("the new parity disk is wrong")
			}
			return nil
		}))
	}
}

func TestAddRefusals(t *testing.T) {
	w := newWorld(t, 0, 1, 2, 3)
	w.create(t)
	w.spare("N1", testKB)
	w.spare("BIG", testKB+512)
	w.spare("STICK", testKB)
	w.refused["newSTICK"] = "that is the boot stick of another system"
	for _, x := range []struct {
		why string
		a   Args
	}{
		{"by its serial number", Args{}},
		{"belongs to this array, as disk 2", Args{Disk: "S2", Erase: "S2"}},
		{"belongs to this array, as parity", Args{Disk: "S0", Erase: "S0"}},
		{"larger than the smallest parity disk", Args{Disk: "BIG"}},
		{"boot stick of another system", Args{Disk: "STICK"}},
		{"already in use", Args{Disk: "N1", Slot: "disk 2"}},
		{"already in use", Args{Disk: "N1", Slot: "parity"}},
		{"isn't a slot", Args{Disk: "N1", Slot: "disk 29"}},
	} {
		w.refuses(t, x.why, CmdDiskAdd, x.a)
	}
	w.refuses(t, "belongs to this array", CmdDiskClear, Args{Disk: "S2", Erase: "S2"})
	w.refuses(t, "is never cleared", CmdDiskClear, Args{Slot: "disk 2"})
	must(t, w.do(CmdStart, Args{}))
	w.refuses(t, "never formatted", CmdDiskFormat, Args{Slot: "disk 2"})
	must(t, w.do(CmdStop, Args{}))

	// The disk that was taken out of the array may still be needed.
	must(t, w.do(CmdDiskUnassign, Args{Slot: "disk 2"}))
	must(t, w.do(CmdStart, Args{}))
	w.refuses(t, "earlier disk of disk 2", CmdDiskClear, Args{Disk: "S2", Erase: "S2"})
	must(t, w.do(CmdStop, Args{}))
	w.refuses(t, "every disk has to be in order first", CmdDiskAdd, Args{Disk: "N1"})
}

// Clearing is cancelled, stopped, forgotten by the driver, and given up.
func TestAddInterrupted(t *testing.T) {
	begin := func(t *testing.T) *world {
		w := newWorld(t, 0, 1, 2, 3, 29)
		w.create(t)
		w.spare("N1", testKB)
		must(t, w.do(CmdDiskAdd, Args{Disk: "N1"}))
		w.sim.Advance(100)
		return w
	}
	end := func(t *testing.T, w *world) {
		t.Helper()
		if v := w.e.View(); v.State != Working || work(v.Status) != "clearing of new disks" {
			t.Fatal("not clearing: ", v.State)
		}
		for w.sim.Advance(1000) {
		}
		w.joined(t, 4)
	}
	t.Run("cancel", func(t *testing.T) {
		w := begin(t)
		must(t, w.do(CmdCancel, Args{}))
		w.tick(t)
		if v := w.e.View(); v.State != Started || len(v.Faults) != 1 || !strings.Contains(v.Faults[0].Text, "waiting to be cleared") {
			t.Fatalf("%s %+v", v.State, v.Faults)
		}
		w.balanced(t)
		w.refuses(t, "clearing of new disks first", CmdCheck, Args{})
		must(t, w.do(CmdDiskClear, Args{Slot: "disk 4"}))
		end(t, w)
	})
	t.Run("pause", func(t *testing.T) {
		w := begin(t)
		must(t, w.do(CmdPause, Args{}))
		w.tick(t)
		must(t, w.do(CmdResume, Args{}))
		end(t, w)
	})
	t.Run("stop and restart", func(t *testing.T) {
		w := begin(t)
		must(t, w.do(CmdStop, Args{}))
		w.boot(t)
		must(t, w.e.Boot())
		w.refuses(t, "hasn't been cleared yet", CmdDiskAdd, Args{Disk: "N1"})
		must(t, w.do(CmdStart, Args{}))
		end(t, w)
	})
	t.Run("daemon restart", func(t *testing.T) {
		w := begin(t)
		w.restart(t)
		must(t, w.e.Boot())
		end(t, w)
	})
	t.Run("given up", func(t *testing.T) {
		w := begin(t)
		must(t, w.do(CmdStop, Args{}))
		must(t, w.do(CmdDiskUnassign, Args{Slot: "disk 4"}))
		must(t, w.do(CmdStart, Args{}))
		if v := w.e.View(); v.State != Started || v.Status.Slot[4].MemberKB != 0 || v.Status.New != 0 {
			t.Fatal(v.State)
		}
		w.clean(t)
		must(t, w.do(CmdStop, Args{}))
		must(t, w.do(CmdDiskAdd, Args{Disk: "N1", Erase: "N1", Slot: "disk 9"}))
		for w.sim.Advance(1000) {
		}
		w.joined(t, 9)
	})
	t.Run("pulled out", func(t *testing.T) {
		w := begin(t)
		must(t, w.do(CmdStop, Args{}))
		delete(w.disks, "newN1")
		must(t, w.do(CmdRescan, Args{}))
		must(t, w.do(CmdStart, Args{}))
		w.clean(t)
	})
	t.Run("it can't be written", func(t *testing.T) {
		w := begin(t)
		must(t, w.sim.Command("set wrerror 4"))
		for w.sim.Advance(1000) {
		}
		if v := w.e.View(); v.State != Paused || v.Status.ResyncPosKB == 0 {
			t.Fatal("the driver should keep its position: ", v.State)
		}
		w.refuses(t, "cut short", CmdResume, Args{}) // it would check only the rest
		w.tick(t)
		v := w.e.View()
		if v.State != Started || v.Status.Slot[4].State != 0 || len(v.Faults) != 1 || !strings.Contains(v.Faults[0].Text, "wasn't added") {
			t.Fatalf("%s %+v %+v", v.State, v.Faults, v.Adding)
		}
		w.clean(t)
		must(t, w.do(CmdStop, Args{}))
		must(t, w.do(CmdStart, Args{}))
		must(t, w.do(CmdStop, Args{}))
		w.boot(t)
		must(t, w.e.Boot())
		if v := w.e.View(); v.State != Stopped || v.Status.Slot[4].MemberKB != 0 {
			t.Error("the bad disk came back: ", v.State)
		}
	})
	t.Run("another disk fails", func(t *testing.T) {
		w := begin(t)
		want := w.raw(t, 1)
		must(t, w.do(CmdStop, Args{}))
		pulled(1)(t, w)
		if v := w.e.View(); v.State != Changed { // without the new one, the array can still start
			t.Fatal(v.State)
		}
		must(t, w.do(CmdStart, Args{}))
		must(t, w.at(1, func(d *sim.Device) error {
			if !bytes.Equal(image(t, d, 0), want) {
				t.Error("its files are wrong")
			}
			return nil
		}))
	})
}

// The driver believes that a disk is empty. We look.
func TestAddedDiskNotEmpty(t *testing.T) {
	w := newWorld(t, 0, 1, 2, 3)
	w.create(t)
	w.spare("N1", testKB)
	must(t, w.do(CmdDiskAdd, Args{Disk: "N1"}))
	for w.sim.Advance(1000) {
	}
	w.disks["newN1"].WriteAt([]byte{1}, 32<<10+1<<20)
	w.tick(t)
	if v := w.e.View(); v.Adding.Verdict != Doubtful || len(v.Faults) != 1 || !strings.Contains(v.Faults[0].Text, "Run a parity check") {
		t.Errorf("%+v %+v", v.Adding, v.Faults)
	}
}

func TestClearOutside(t *testing.T) {
	fresh := func() *world {
		w := newWorld(t, 0, 1, 2, 3)
		w.create(t)
		w.spare("N1", testKB)
		return w
	}
	// Restarts at every part of the work. What is on the disk is never less than
	// what is remembered.
	restarts := 0
	for stop := 1; ; stop++ {
		w := fresh()
		w.wipeFor = stop
		must(t, w.do(CmdDiskClear, Args{Disk: "N1"}))
		w.e.jobs.Wait()
		done := w.wipeFor > 0
		if !done {
			restarts++
			w.refuses(t, "being cleared now", CmdDiskClear, Args{Disk: "N1", Erase: "N1"})
			w.refuses(t, "being cleared now", CmdDiskAdd, Args{Disk: "N1", Erase: "N1"})
			x := w.e.View().Wipes[0]
			if b := make([]byte, x.PosKB*1024); !x.Check {
				w.disks["newN1"].ReadAt(b, x.Layout.Start)
				if len(bytes.Trim(b, "\x00")) != 0 {
					t.Fatal("remembered too much")
				}
			}
			w.boot(t)
			must(t, w.e.Boot())
			w.e.jobs.Wait()
		}
		if x := w.e.View().Wipes; len(x) != 1 || !x[0].Clean {
			t.Fatalf("stopped at part %d: %+v", stop, x)
		}
		if ok, _ := blank(w.disks["newN1"], 32<<10, 32<<10+testKB<<10); !ok {
			t.Fatal("not empty")
		}
		if done {
			break
		}
	}
	if restarts < 15 {
		t.Error("only ", restarts)
	}

	// Someone used the disk in another computer while the server was off.
	w := fresh()
	w.wipeFor = 3
	must(t, w.do(CmdDiskClear, Args{Disk: "N1"}))
	w.e.jobs.Wait()
	w.disks["newN1"].WriteAt(header(testKB), 32<<10)
	w.boot(t)
	must(t, w.e.Boot())
	w.e.jobs.Wait()
	if x := w.e.View().Wipes[0]; x.Clean || !strings.Contains(x.Why, "isn't as it was") {
		t.Errorf("%+v", x)
	}
	b := make([]byte, 4096)
	w.disks["newN1"].ReadAt(b, 32<<10)
	if !bytes.Equal(b, header(testKB)) {
		t.Error("its files were destroyed")
	}

	// The same after it was finished: then it isn't taken for an empty one.
	w = fresh()
	must(t, w.do(CmdDiskClear, Args{Disk: "N1"}))
	w.e.jobs.Wait()
	w.disks["newN1"].WriteAt(header(testKB), 32<<10)
	w.refuses(t, "isn't empty", CmdDiskAdd, Args{Disk: "N1"})

	// A disk that doesn't keep what is written.
	w = fresh()
	w.keeps = true
	must(t, w.do(CmdDiskClear, Args{Disk: "N1"}))
	w.e.jobs.Wait()
	if x := w.e.View().Wipes[0]; x.Clean || !strings.Contains(x.Why, "didn't keep") {
		t.Errorf("%+v", x)
	}

	// Stopping it.
	w = fresh()
	w.wipeFor = 3
	must(t, w.do(CmdDiskClear, Args{Disk: "N1"}))
	w.e.jobs.Wait()
	must(t, w.do(CmdDiskClearStop, Args{Disk: "N1"}))
	w.boot(t)
	must(t, w.e.Boot())
	w.e.jobs.Wait()
	if x := w.e.View().Wipes[0]; x.Clean || x.Why != errAsked.Error() {
		t.Errorf("%+v", x)
	}
}

// A cleared disk that was used as a replacement holds data from then on.
func TestClearedIsForgottenAfterUse(t *testing.T) {
	w := newWorld(t, 0, 1, 2, 3)
	w.create(t)
	w.spare("N1", testKB)
	must(t, w.do(CmdDiskClear, Args{Disk: "N1"}))
	w.e.jobs.Wait()
	must(t, w.do(CmdDiskReplace, Args{Slot: "disk 2", Disk: "N1", Erase: "N1"}))
	if x := w.e.View().Wipes; len(x) != 0 {
		t.Errorf("%+v", x)
	}
	w.end(t)
}

// TestAddPowerCuts cuts the power at every moment of adding a disk. Whatever
// happens, the other files stay, parity matches, and adding can be finished.
func TestAddPowerCuts(t *testing.T) {
	total := 0
	for _, k := range []struct {
		name    string
		slots   []int
		slot    int
		cleared bool
	}{{"data", []int{0, 1, 2, 3}, 4, false}, {"cleared", []int{0, 1, 2, 3, 29}, 4, true}, {"parity 2", []int{0, 1, 2, 3}, 29, false}, {"no parity", []int{1, 2}, 4, false}} {
		for cut := 1; ; cut++ {
			w := newWorld(t, k.slots...)
			w.create(t)
			want := map[int][]byte{1: w.raw(t, 1), 2: w.raw(t, 2)}
			w.spare("N1", testKB)
			if k.cleared {
				must(t, w.do(CmdDiskClear, Args{Disk: "N1"}))
				w.e.jobs.Wait()
			}
			a := Args{Slot: SlotName(k.slot), Disk: "N1"}
			w.fuse = cut
			work := func() (err error) {
				defer func() {
					if r := recover(); r == errPower {
						err = errPower
					} else if r != nil {
						panic(r)
					}
				}()
				if err := w.do(CmdDiskAdd, a); err != nil {
					return err
				}
				for w.sim.Advance(100) {
					w.spark()
				}
				_, err = w.e.Tick(Schedule{Every: "off"})
				return err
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
			must(t, w.e.Boot())
			if w.e.View().State == Unsettled {
				must(t, w.do(CmdSettle, Args{}))
			}
			for s, b := range want {
				if !bytes.Equal(w.raw(t, s), b) {
					t.Fatalf("%s, cut %d: disk %d changed", k.name, cut, s)
				}
			}
			// Going on means starting the array, and adding again if it was forgotten.
			if st := w.e.View().State; st != Stopped && st != Changed {
				must(t, w.do(CmdRescan, Args{}))
			}
			if st := w.e.View().State; st != Stopped {
				t.Fatalf("%s, cut %d: %s %+v", k.name, cut, st, w.e.View().Faults)
			}
			must(t, w.do(CmdStart, Args{}))
			for w.sim.Advance(1000) {
			}
			must(t, w.e.welcome())
			must(t, w.e.followUp())
			if w.e.View().Status.Slot[k.slot].State != 7 {
				must(t, w.do(CmdStop, Args{}))
				a.Erase = "N1"
				if err := w.do(CmdDiskAdd, a); err != nil {
					t.Fatalf("%s, cut %d: %v", k.name, cut, err)
				}
				for w.sim.Advance(1000) {
				}
				must(t, w.e.welcome())
				must(t, w.e.followUp())
			}
			v := w.e.View()
			if v.State != Started || v.Status.Slot[k.slot].State != 7 {
				t.Fatalf("%s, cut %d: %s, %d %+v", k.name, cut, v.State, v.Status.Slot[k.slot].State, v.Faults)
			}
			w.clean(t)
			for s, b := range want {
				if !bytes.Equal(w.raw(t, s), b) {
					t.Fatalf("%s, cut %d: disk %d changed later", k.name, cut, s)
				}
			}
			if !isParity(k.slot) && (v.Adding.Verdict != Good || len(v.Faults) != 0) {
				t.Fatalf("%s, cut %d: %+v %+v", k.name, cut, v.Adding, v.Faults)
			}
		}
	}
	t.Logf("%d power cuts", total)
	if total < 150 {
		t.Error("the test didn't do enough")
	}
}
