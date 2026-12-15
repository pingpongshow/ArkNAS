package array

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"math/rand"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"arrayinspect/internal/driver"
	"arrayinspect/internal/driver/sim"
)

// power runs something during which the power may go out.
func power(f func() error) (err error) {
	defer func() {
		if r := recover(); r == errPower {
			err = errPower
		} else if r != nil {
			panic(r)
		}
	}()
	return f()
}

func TestRecover(t *testing.T) {
	for _, c := range []struct {
		name      string
		at        State
		cmd       Command
		cut       int
		restarted bool
		want      State
		says      string
	}{
		{"start", Stopped, CmdStart, 8, true, Started, "\"array start\" was cut short"},
		{"maintenance, daemon only", Stopped, CmdStartMaintenance, 10, false, Maintenance, "--maintenance\" was cut short"},
		{"stop", Started, CmdStop, 2, true, Started, "\"array stop\" was cut short"},
		{"check", Started, CmdCheck, 3, true, Started, ""},
		{"disk add", Stopped, CmdDiskAdd, 12, true, Unsettled, "Nothing starts by itself"},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := reach(t, c.at)
			w.spare("N1", testKB)
			must(t, w.Save())
			w.fuse = c.cut
			if err := power(func() error { return w.do(c.cmd, Args{Disk: "N1"}) }); err != errPower {
				t.Fatal(err)
			}
			if c.restarted {
				w.boot(t)
			} else {
				w.dark = false
				w.restart(t)
			}
			must(t, w.e.Boot())
			news, err := w.e.Recover(c.restarted, true)
			must(t, err)
			if v := w.e.View(); v.State != c.want || !strings.Contains(news, c.says) {
				t.Errorf("%s, %q", v.State, news)
			}
			t.Log(news)
		})
	}
	// Nothing was cut short.
	w := reach(t, Stopped)
	w.boot(t)
	must(t, w.e.Boot())
	if news, err := w.e.Recover(true, false); news != "" || err != nil || w.e.View().State != Stopped {
		t.Error("started although it shouldn't: ", news, err)
	}
	if news, err := w.e.Recover(false, true); news != "" || err != nil || w.e.View().State != Stopped {
		t.Error("started after a restart of the daemon only: ", news, err)
	}
	if news, err := w.e.Recover(true, true); news != "" || err != nil || w.e.View().State != Started {
		t.Error("not started: ", news, err)
	}
	// With a disk missing, a person decides.
	w = reach(t, Stopped)
	w.unplug(1)
	w.boot(t)
	must(t, w.e.Boot())
	if news, err := w.e.Recover(true, true); !strings.Contains(news, "wasn't started") || err != nil || w.e.View().State == Started {
		t.Error(news, err)
	}
}

// Stopping is the one thing that has to work at once when the stick is gone.
func TestStopWithoutStick(t *testing.T) {
	w := reach(t, Started)
	must(t, w.Save())
	w.store.fail = true
	must(t, w.do(CmdStop, Args{}))
	if v := w.e.View(); v.State != Stopped || v.Adrift == nil {
		t.Errorf("%+v", v)
	}
}

// Plans wait while the daemon looks after the array, which it does every few seconds.
func TestPatience(t *testing.T) {
	w := reach(t, Stopped)
	w.e.Patience = time.Minute
	w.e.change.Lock()
	time.AfterFunc(50*time.Millisecond, w.e.change.Unlock)
	must(t, w.do(CmdStart, Args{}))
	w.e.change.Lock()
	defer w.e.change.Unlock()
	w.e.setBusy(CmdStop)
	if _, err := w.e.Plan(CmdCheck, Args{}); !errors.Is(err, ErrBusy) {
		t.Error(err)
	}
}

func TestStickFails(t *testing.T) {
	off := Schedule{Every: "week", From: 0, To: 0}
	w := reach(t, Started)
	before := bytes.Clone(w.file)
	must(t, w.Save())
	w.store.fail = true
	if err := w.do(CmdCheck, Args{}); err == nil {
		t.Fatal("began a check without a journal")
	}
	v := w.e.View()
	if v.Adrift == nil || !strings.Contains(v.Adrift.String(), "Don't restart") {
		t.Fatalf("%+v", v)
	}
	if v.State == Unsettled {
		must(t, w.do(CmdSettle, Args{}))
	}
	for _, c := range []Command{CmdCheck, CmdStart, CmdDiskReplace} {
		var no *Refused
		if _, err := w.e.Plan(c, Args{}); !errors.As(err, &no) {
			t.Error(c, err)
		}
	}
	w.now = w.now.Add(400 * 24 * time.Hour) // a check is due, but it has to wait
	for range 3 {
		if c, err := w.e.Tick(off); c != "" || err != nil {
			t.Error(c, err)
		}
	}
	must(t, w.do(CmdStop, Args{}))
	if _, err := w.e.Plan(CmdStart, Args{}); err == nil || !strings.Contains(err.Error(), "boot stick") {
		t.Error(err)
	}
	if !bytes.Equal(w.stick.file, before) {
		t.Error("the stick changed")
	}
	// It works again, at another place.
	old := w.store
	next := &flash{}
	w.store = next
	w.e.Reopen = func() (Device, error) { return next, nil }
	w.tick(t)
	if w.e.View().Adrift != nil {
		t.Fatal("still without a stick")
	}
	j, err := OpenJournal(next)
	must(t, err)
	if len(j.Records()) != len(w.e.History()) || j.Unfinished() != nil || len(j.Records()) < 8 {
		t.Error(len(j.Records()), " records")
	}
	must(t, w.do(CmdStart, Args{}))
	w.boot(t)
	must(t, w.e.Boot())
	if old == w.store || w.e.View().State != Stopped {
		t.Error(w.e.View().State)
	}
}

// A disk that the driver gave up mustn't count as good again because the power
// failed soon afterwards: what is on it is old.
func TestFailedDiskIsSaved(t *testing.T) {
	w := packed(t, 0, 1, 2, 3)
	must(t, w.do(CmdStart, Args{}))
	must(t, w.e.Boot())
	w.tick(t)
	w.dies(2)
	w.fails(t, 2)
	w.tick(t)
	w.dark = true
	w.boot(t)
	must(t, w.e.Boot())
	if s := w.e.View().Status.Slot[2]; s.State&valid != 0 {
		t.Errorf("the disk counts as good: %+v", s)
	}
}

// TestInterruptions is a long life of an array: random work on random arrays, with
// files being written, and a power cut at a random moment of each. After each one the
// daemon goes on by itself where it can. Every file has to be right at every look, and
// parity may differ only where the cut explains it.
func TestInterruptions(t *testing.T) {
	want, seeds := 400, int64(100)
	if os.Getenv("ARKNAS_LONG") != "" {
		want, seeds = 2000, 400
	}
	even, cuts, waits, finished, failed := 0, 0, 0, map[Command]int{}, map[Command]int{}
	for seed := int64(1); seed <= seeds; seed++ {
		rnd := rand.New(rand.NewSource(seed))
		slots := []int{0, 1, 2, 3, 29}[:3+rnd.Intn(3)]
		w := packed(t, slots...)
		w.inline()
		serials := 0
		spare := func(kb int64) string {
			serials++
			s := fmt.Sprintf("X%03d", serials)
			w.spare(s, kb, "photos")
			return s
		}
		files := map[int][]byte{} // what each data slot has to read
		for _, i := range slots {
			if !isParity(i) {
				files[i] = w.raw(t, i)
			}
		}
		check := func(when string) {
			v := w.e.View()
			if v.Status == nil || v.Status.State != driver.Started {
				return
			}
			for i, want := range files {
				if d := v.Status.Slot[i]; d.SizeKB == 0 || v.Removing != nil && v.Removing.Slot == i {
					continue
				}
				if got := w.reads(t, i); !bytes.Equal(got[:len(want)], want) {
					at := 0
					for got[at] == want[at] {
						at++
					}
					t.Fatalf("seed %d, %s: disk %d differs at byte %d, %s\n%s", seed, when, i, at, v.State, w.story())
				}
			}
		}
		for step := 0; step < 30; step++ {
			v := w.e.View()
			var data []int
			for i := range files {
				data = append(data, i)
			}
			slices.Sort(data)
			slot := data[rnd.Intn(len(data))]
			name := SlotName(slot)
			var c Command
			var a Args
			switch {
			case v.State == Unsettled:
				c = CmdSettle
			case v.State == Unassigned:
				c = CmdRescan
			case v.State == Working || v.State == Paused:
				switch rnd.Intn(5) {
				case 0:
					c = CmdStop
				case 1:
					c = CmdPause
				case 2:
					c = CmdResume
				}
			case v.State == Started:
				switch rnd.Intn(5) {
				case 0:
					c, a.Correct = CmdCheck, rnd.Intn(2) == 0
				case 1:
					if len(data) > 1 && v.Removing == nil && rnd.Intn(3) == 0 {
						c, a = CmdDiskRemove, Args{Slot: name, Erase: w.serial(w.bays[slot])}
						if d := v.Status.Slot[slot]; d.ID != "" {
							a.Erase = d.ID[strings.LastIndexByte(d.ID, '_')+1:]
						}
					}
				case 2, 3:
					c = CmdStop
				}
			default:
				switch rnd.Intn(6) {
				case 0:
					s := spare(testKB)
					c, a = CmdDiskReplace, Args{Slot: name, Disk: s, Erase: s}
				case 1:
					s := spare(testKB + int64(rnd.Intn(2))*512)
					c, a = CmdDiskReplace, Args{Slot: "parity", Disk: s, Erase: s}
				case 2:
					if len(data) < 5 {
						s := spare(testKB)
						c, a = CmdDiskAdd, Args{Disk: s, Erase: s}
					}
				case 3:
					if r := v.Removing; r != nil {
						c, a = CmdDiskRemove, Args{Slot: SlotName(r.Slot)}
					}
				case 4:
					c = CmdRescan
				default:
					c = CmdStart
				}
			}
			was := cuts
			if rnd.Intn(3) == 0 {
				w.fuse = 1 + rnd.Intn(30)
			}
			err := power(func() error {
				var err error
				if c != "" {
					err = w.do(c, a)
				}
				var no *Refused
				if h := w.e.History(); err != nil && err != errPower && len(h) > 0 && h[len(h)-1].Kind == Failed {
					failed[c]++ // nothing was changed, such as when a new disk has no filesystem yet
				} else if err != nil && !errors.As(err, &no) {
					return fmt.Errorf("%s: %w", c, err)
				}
				if err == nil && c != "" {
					finished[c]++
				}
				for range rnd.Intn(8) { // life goes on: files are written while the driver works
					v := w.e.View()
					if v.State == Started || v.State == Working {
						i := data[rnd.Intn(len(data))]
						if d := v.Status.Slot[i]; d.SizeKB != 0 && !(v.Removing != nil && v.Removing.Slot == i) && w.mounted {
							at := int64(rnd.Intn(len(files[i])/4096-41)+40) * 4096
							if files[i] != nil {
								b := bytes.Repeat([]byte{byte(rnd.Intn(256))}, 4096)
								must(t, w.at(i, func(d *sim.Device) error { _, err := d.WriteAt(b, at); return err }))
								copy(files[i][at-4096:], b)
							}
						}
					}
					w.sim.Advance(rnd.Intn(300))
					w.spark()
					w.now = w.now.Add(time.Minute)
					if _, err := w.e.Tick(Schedule{Every: "off"}); err != nil && !errors.As(err, &no) {
						return fmt.Errorf("tick: %w", err)
					}
				}
				return nil
			})
			w.fuse = 0
			if err == errPower {
				cuts++
				w.boot(t)
				w.inline()
				must(t, w.e.Boot())
				news, err := w.e.Recover(true, rnd.Intn(2) == 0)
				if err != nil {
					t.Fatalf("seed %d: %v\n%s", seed, err, w.story())
				}
				if w.e.View().State == Unsettled {
					waits++
				}
				_ = news
			} else if err != nil {
				t.Fatalf("seed %d, step %d: %v\n%s", seed, step, err, w.story())
			}
			// Which disks are in the array now?
			if s := w.e.View().Status; s != nil && w.e.View().State != Unassigned {
				for i := range driver.SlotQ {
					d := s.Slot[i]
					if isParity(i) {
						continue
					}
					if d.SizeKB == 0 && files[i] != nil {
						delete(files, i)
					}
					if d.State&active != 0 && d.SizeKB != 0 && files[i] == nil && s.State == driver.Started {
						files[i] = w.reads(t, i) // a new disk
					}
				}
			}
			check(fmt.Sprintf("step %d %s cut %v", step, c, cuts > was))
		}
		// At the end everything is brought in order, and a correcting check leaves
		// parity that fits.
		for range 40 {
			v := w.e.View()
			var err error
			switch v.State {
			case Unsettled:
				err = w.do(CmdSettle, Args{})
			case Unassigned:
				err = w.do(CmdRescan, Args{})
			case Stopped, Changed:
				err = w.do(CmdStart, Args{})
			case Paused:
				err = w.do(CmdResume, Args{})
			default:
				for w.sim.Advance(1000) {
				}
			}
			var no *Refused
			if err != nil && !errors.As(err, &no) {
				t.Fatalf("seed %d: %v\n%s", seed, err, w.story())
			}
			if _, err := w.e.Tick(Schedule{Every: "off"}); err != nil {
				t.Fatalf("seed %d: %v\n%s", seed, err, w.story())
			}
		}
		check("at the end")
		if v := w.e.View(); v.State == Started && len(v.Faults) == 0 && (v.Removing == nil || v.Removing.Done) {
			// The simulation writes a block and its parity together, so no difference has
			// an explanation, whatever was cut short.
			if hasParity(v.Status) {
				w.clean(t) // both parity disks
			}
			even++
		}
		if v := w.e.View(); v.State != Started {
			t.Logf("seed %d ended %s: %+v", seed, v.State, v.Faults)
		}
	}
	names := slices.Sorted(maps.Keys(finished))
	for _, c := range names {
		t.Logf("%4d × %s, and %d without any change", finished[c], c, failed[c])
	}
	t.Logf("parity was right at the end of %d of %d lives", even, seeds)
	t.Logf("%d interruptions, %d of them left a decision to a person", cuts, waits)
	if cuts < want {
		t.Errorf("only %d interruptions", cuts)
	}
}

// story is the end of the journal, for a failed test.
func (w *world) story() string {
	var b strings.Builder
	h := w.e.History()
	for _, r := range h[max(0, len(h)-30):] {
		fmt.Fprintf(&b, "%d %s %s %s step %d %s\n", r.Op, r.Kind, r.Command, r.Args.Slot+" "+r.Args.Disk, r.Step, r.Text)
	}
	return b.String()
}
