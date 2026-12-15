package array

import (
	"errors"
	"fmt"
	"math/rand"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"arrayinspect/internal/driver"
	"arrayinspect/internal/superblock"
)

// grid is written by hand, apart from the table the program uses, so a slip in
// either one shows up. One letter per state, in the order of States:
// "y" carried out and leads to the state named after it, "p" allowed but not
// built yet, "v" only reads, "r" allowed by the state but refused for another reason, "." refused.
// Commands about one disk are tried with disk 2, which is the one missing in the
// changed state, and with a blank spare.
const grid = `
unknown unsettled empty unassigned stopped changed blocked started maintenance working paused
array status               v v v v v v v v v v v
switch-back check          p p p p p p p p p p p
array settle               . y . . . . . . . . .   stopped
array rescan               . . . y y y y . . . .
array import               . . y . . . . . . . .   stopped
array start                . . r . y y . . . . .   started
array start --maintenance  . . r . y y . . . . .   maintenance
array stop                 . . . . . . . y y y y   stopped
disk add                   . . . . y . . . . . .   working
disk replace               . . . . y y r . . . .   working
disk unassign              . . . . y r r . . . .   changed
disk rebuild               . . . . . . . r r . .
disk restore               . . . . r r r . . . .
disk check                 . . . . . . . y y . .
disk repair                . . . . . . . . r . .
array allow-writes         . . . . r r . . . . .
disk test                  . . y y y y y y y y y
disk test --stop           . . r r r r r r r r r
disk clear                 . . y y y y y y y y y
disk clear --stop          . . r r r r r r r r r
disk format                . . . . . . . r . r r
unlock                     . . . . r r . r r r r
lock                       . . r r r r r r r r r
key change                 . . . . . . . r r . .
header restore             . . . . . . . r r . .
disk encrypt               . . . . . . . r . . .
disk decrypt               . . . . . . . r . . .
parity check               . . . . . . . y y . .   working
parity pause               . . . . . . . . . y .   paused
parity resume              . . . . . . . r r . y   working
parity cancel              . . . . . . . r r y y   started
parity swap                . . . . y y r . . . .   stopped
parity swap --stop         . . . . r r r . . . .
disk remove                . . . . r . . y . . .   started
disk remove --stop         . . . . r . . r r r r
config new                 . . y y y y y . . . .   empty
config restore             . . r r r r r . . . .
`

func TestEveryStateAndCommand(t *testing.T) {
	lines := strings.Split(strings.TrimSpace(grid), "\n")
	if len(lines)-1 != len(allowed) {
		t.Fatalf("the grid has %d commands, the program %d", len(lines)-1, len(allowed))
	}
	names := strings.Fields(lines[0])
	if len(names) != len(States) {
		t.Fatal("the grid doesn't have every state")
	}
	pairs := 0
	for _, l := range lines[1:] {
		c := Command(strings.TrimSpace(l[:26]))
		f := strings.Fields(l[26:])
		if _, ok := allowed[c]; !ok {
			t.Fatal("unknown command in the grid: ", c)
		}
		for i, s := range States {
			if names[i] != string(s) {
				t.Fatal("the grid's states are in another order")
			}
			pairs++
			t.Run(fmt.Sprintf("%s/%s", c, s), func(t *testing.T) {
				w := reach(t, s)
				before, journal := string(w.file), len(w.e.History())
				w.spare("N2", testKB)
				a := Args{From: "/copy", Slot: "disk 2", Disk: "N2"}
				switch c {
				case CmdParitySwap:
					w.spare("N3", testKB+1024)
					a.Disk = "N3"
				case CmdDiskRemove:
					a.Erase = "S2"
				case CmdConfigNew:
					a.Places, a.Lose = []Place{{"parity", "S0", "S0"}, {"disk 1", "S1", ""}}, []string{"disk 2", "disk 3"}
				}
				if c == CmdDiskAdd || c == CmdDiskClear {
					a.Slot = "" // the first free one; or a disk outside the array
				}
				p, err := w.e.Plan(c, a)
				if len(w.log) != 0 || string(w.file) != before || len(w.e.History()) != journal {
					t.Error("planning changed something: ", w.log)
				}
				var no *Refused
				switch f[i] {
				case ".", "r":
					if !errors.As(err, &no) || no.Reason == "" {
						t.Fatal("should be refused with a reason, got: ", err)
					}
					if f[i] == "r" == (no.Reason == because[s]) {
						t.Error("refused for the wrong reason: ", err)
					}
					return
				case "v":
					if !errors.Is(err, ErrReading) || w.e.View().State != s {
						t.Fatal("should only read, got: ", err)
					}
					return
				case "p":
					if !errors.Is(err, ErrNotBuilt) {
						t.Fatal("should be allowed but not built, got: ", err)
					}
					return
				}
				must(t, err)
				if len(p.Steps) == 0 {
					t.Error("the plan says nothing")
				}
				must(t, w.e.Confirm(p.Token))
				w.e.jobs.Wait()
				if got := w.e.View(); len(f) > len(States) && string(got.State) != f[len(States)] {
					t.Error("ended up ", got.State, got.Err)
				}
				if c != CmdSettle && s != Empty && w.kept == 0 {
					t.Error("the array file wasn't backed up first")
				}
				if st := w.e.View().State; w.open != (st == Started || st == Maintenance || st == Working || st == Paused) && c != CmdSettle {
					t.Error("the disks are unlocked: ", w.open)
				}
				if w.e.j.Unfinished() != nil {
					t.Error("the journal isn't finished")
				}
				if err := w.e.Confirm(p.Token); !errors.Is(err, ErrToken) {
					t.Error("a token worked twice: ", err)
				}
			})
		}
	}
	if pairs != len(allowed)*len(States) {
		t.Error("only tested ", pairs, " pairs")
	}
	if err := Permit("format everything", Stopped); err == nil {
		t.Error("an unknown command was allowed")
	}
}

func TestPlansGoStale(t *testing.T) {
	w := reach(t, Stopped)
	p, err := w.e.Plan(CmdStart, Args{})
	must(t, err)
	w.now = w.now.Add(PlanLife + time.Second)
	if err := w.e.Confirm(p.Token); !errors.Is(err, ErrExpired) {
		t.Error("an old plan was accepted: ", err)
	}
	p, err = w.e.Plan(CmdStart, Args{})
	must(t, err)
	w.unplug(1) // something changes between reading and confirming the plan
	must(t, w.do(CmdRescan, Args{}))
	if err := w.e.Confirm(p.Token); !errors.Is(err, ErrMoved) {
		t.Error("a plan for other disks was accepted: ", err)
	}
	if err := w.e.Confirm("made-up"); !errors.Is(err, ErrToken) {
		t.Error("a made-up token was accepted: ", err)
	}
}

func TestOneChangeAtATime(t *testing.T) {
	w := reach(t, Stopped)
	p, err := w.e.Plan(CmdStart, Args{})
	must(t, err)
	w.e.change.Lock()
	if _, err := w.e.Plan(CmdStart, Args{}); !errors.Is(err, ErrBusy) {
		t.Error(err)
	}
	if err := w.e.Confirm(p.Token); !errors.Is(err, ErrBusy) {
		t.Error(err)
	}
	if w.e.View().State != Stopped {
		t.Error("reading should still work")
	}
	w.e.change.Unlock()
	must(t, w.e.Confirm(p.Token)) // being busy didn't use up the plan
}

// Each of these lost data or crashed the system with the real driver. The guard
// must refuse them, or notice.
func TestDriverTraps(t *testing.T) {
	t.Run("stop, then start with a disk missing", func(t *testing.T) {
		w := reach(t, Changed)
		must(t, w.sim.Command("stop")) // as if another program had done it
		if s := w.e.View().State; s != Unassigned {
			t.Error("the state is taken for ", s)
		}
		if err := w.e.g.Start(driver.Stopped); err == nil {
			t.Error("started")
		}
		if _, err := w.sim.Status(); err != nil {
			t.Error(err)
		}
	})
	t.Run("stop on a stopped array", func(t *testing.T) {
		w := reach(t, Changed)
		if w.e.g.Stop() == nil || len(w.log) != 0 {
			t.Error("the command was sent: ", w.log)
		}
	})
	t.Run("a disk that can't be opened", func(t *testing.T) {
		w := reach(t, Stopped)
		m, _ := w.Members()
		w.unplug(1)
		w.open = true
		if err := w.e.g.Assign(m); !errors.Is(err, ErrUncertain) {
			t.Error("not noticed: ", err)
		}
	})
	t.Run("a disk whose ID only ends the same", func(t *testing.T) {
		w := reach(t, Stopped)
		m, _ := w.Members()
		d := m[1]
		d.ID = "Other_Brand_S1"
		m[1] = d
		w.open = true
		must(t, w.e.g.Assign(m))
		if s := w.e.View(); s.Status.State != driver.Stopped || s.State != Unassigned {
			t.Error("not noticed: ", s.Status.State, s.State)
		}
		if err := w.e.g.Start(driver.Stopped); err == nil {
			t.Error("started")
		}
	})
	t.Run("a damaged array file", func(t *testing.T) {
		w := reach(t, Stopped)
		w.file = append([]byte(nil), w.file...)
		w.file[200] ^= 1
		m, _ := w.Members()
		if err := w.e.g.Assign(m); err == nil || len(w.log) != 0 {
			t.Error("used: ", err)
		}
	})
	t.Run("a check that never starts", func(t *testing.T) {
		w := reach(t, Started)
		w.lazy = true
		if err := w.e.g.Check(false); !errors.Is(err, ErrNotStarted) {
			t.Error("not noticed: ", err)
		}
	})
	t.Run("bad slots and names", func(t *testing.T) {
		w := reach(t, Stopped)
		good := w.member(1)
		for _, slot := range []int{-1, 30, 1 << 20} {
			if w.e.g.Assign(map[int]Member{slot: good}) == nil {
				t.Error("accepted slot ", slot)
			}
		}
		for _, bad := range []string{"", "a b", "a,b", "a\nstart", strings.Repeat("x", 80)} {
			m := good
			m.ID = bad
			if w.e.g.Assign(map[int]Member{1: m}) == nil {
				t.Errorf("accepted the ID %q", bad)
			}
			m = good
			m.Device = bad
			if w.e.g.Assign(map[int]Member{1: m}) == nil {
				t.Errorf("accepted the device %q", bad)
			}
		}
		if len(w.log) != 0 {
			t.Error("sent: ", w.log)
		}
	})
	t.Run("a check is always from the beginning", func(t *testing.T) {
		w := reach(t, Started)
		must(t, w.e.g.Check(false))
		if l := w.log[len(w.log)-1]; l != "check NOCORRECT" {
			t.Error(l)
		}
	})
}

// A disk that disappears at the last moment makes the driver refuse, but also
// leaves it with changes it never saved.
func TestDiskPulledBeforeStart(t *testing.T) {
	w := reach(t, Stopped)
	w.unplug(1)
	before := string(w.file)
	if err := w.do(CmdStart, Args{}); !errors.Is(err, syscall.ENOENT) {
		t.Fatal(err)
	}
	if s := w.e.View().State; s != Unassigned || string(w.file) != before {
		t.Error("left in the state ", s)
	}
	must(t, w.do(CmdRescan, Args{}))
	p, err := w.e.Plan(CmdStart, Args{})
	must(t, err)
	if len(p.Risks) != 2 || !strings.HasPrefix(p.Risks[0], "disk 1 is missing") || !strings.Contains(p.Risks[1], "will lose its data") {
		t.Error("the plan doesn't warn: ", p.Risks)
	}
	must(t, w.e.Confirm(p.Token))
}

func TestPauseAtTheVeryStart(t *testing.T) {
	w := reach(t, Started)
	must(t, w.do(CmdCheck, Args{}))
	var no *Refused
	if err := w.do(CmdPause, Args{}); !errors.As(err, &no) {
		t.Error("should ask to wait: ", err)
	}
	w.sim.Advance(5)
	p, err := w.e.Plan(CmdPause, Args{})
	must(t, err)
	for w.sim.Advance(1000) { // it ends before the plan is confirmed
	}
	if err := w.e.Confirm(p.Token); !errors.Is(err, ErrMoved) {
		t.Error(err)
	}
	if s := w.e.View().State; s != Started {
		t.Error(s)
	}
}

func TestRebuiltIsJudgedByEvidence(t *testing.T) {
	before, after := &driver.Status{}, &driver.Status{}
	before.Slot[1] = driver.Slot{State: 6, SizeKB: 4096}
	reset := func() { *after = *before; after.Slot[1].State, after.Slot[1].Writes = 7, 1024 }
	reset()
	must(t, Rebuilt(before, after, 1))
	for name, spoil := range map[string]func(){
		"still running":      func() { after.ResyncKB = 1 },
		"paused":             func() { after.ResyncPosKB = 1 },
		"stopped early":      func() { after.SyncExit = driver.SyncInterruptedErr },
		"blocks lost":        func() { after.SyncErrors = 1 },
		"write errors":       func() { after.Slot[1].NumErrors = 1 },
		"nothing written":    func() { after.Slot[1].Writes = 0 },
		"one block too few":  func() { after.Slot[1].Writes = 1023 },
		"not marked as good": func() { after.Slot[1].State = 6 },
		"counters went back": func() { before.Slot[1].Writes = 2000 },
	} {
		reset()
		spoil()
		if Rebuilt(before, after, 1) == nil {
			t.Error("accepted: ", name)
		}
		before.Slot[1].Writes = 0
	}
}

func TestFailuresAreRecorded(t *testing.T) {
	w := reach(t, Started)
	w.inUse = true
	if err := w.do(CmdStop, Args{}); err == nil {
		t.Fatal("stopped while in use")
	}
	if s := w.e.View().State; s != Started { // nothing happened, so nothing to settle
		t.Error(s)
	}
	w = reach(t, Started)
	w.lazy = true // the driver misbehaves, but the array itself is as it was
	if err := w.do(CmdCheck, Args{}); !errors.Is(err, ErrNotStarted) {
		t.Fatal(err)
	}
	w = reach(t, Stopped)
	p, err := w.e.Plan(CmdStart, Args{})
	must(t, err)
	w.e.plans[p.Token].steps[1].do = func() error { return errors.New("the filesystem is damaged") }
	if w.e.Confirm(p.Token) == nil {
		t.Fatal("no error")
	}
	if s := w.e.View().State; s != Unsettled {
		t.Error("a change that failed halfway left the state ", s)
	}
	if f := w.e.Finding(); !strings.Contains(f, "Step 2 failed: the filesystem is damaged") || !strings.Contains(f, "now started") {
		t.Error(f)
	}
	must(t, w.do(CmdSettle, Args{}))
	if s := w.e.View().State; s != Started {
		t.Error(s)
	}
}

func TestImportUndoesItself(t *testing.T) {
	w := reach(t, Empty)
	for name, spoil := range map[string]func(){
		"a disk is missing":   func() { w.unplug(3) },
		"problems were found": func() { w.offer.Problems = []string{"disk 2 is disabled"} },
	} {
		spoil()
		if err := w.do(CmdImport, Args{From: "/copy"}); err == nil {
			t.Error("imported although ", name)
		}
		if s := w.e.View().State; s != Empty || w.file != nil {
			t.Errorf("%s: left in the state %s", name, s)
		}
	}
	var no *Refused
	if _, err := w.e.Plan(CmdImport, Args{}); !errors.As(err, &no) {
		t.Error(err)
	}
}

// Without the parity mark, the simulated driver reports the damage the real one does.
func TestParityMark(t *testing.T) {
	for name, slots := range map[string][]int{"no parity": {1, 2}, "second parity only": {1, 2, 29}, "first parity only": {0, 1, 2}} {
		w := newWorld(t, slots...)
		w.create(t)
		sb, err := superblock.Parse(w.file)
		must(t, err)
		for _, i := range []int{driver.SlotP, driver.SlotQ} {
			if sb.Disks[i].SizeKB == 0 {
				sb.Disks[i].State = 0
			}
		}
		bare := sb.Encode()

		w.file = bare
		w.boot(t)
		must(t, w.e.Boot())
		if err := w.do(CmdStart, Args{}); name != "first parity only" && !errors.Is(err, ErrUncertain) {
			t.Errorf("%s: started without the mark: %v", name, err)
		} else if name == "first parity only" {
			must(t, err) // the driver itself marks the second one
			continue
		}

		w.file = nil
		w.boot(t)
		w.offer = &Offer{File: bare, Disks: len(slots)}
		must(t, w.do(CmdImport, Args{From: "/copy"}))
		must(t, w.do(CmdStart, Args{}))
		d, err := w.sim.Open(1)
		must(t, err)
		if _, err := d.WriteAt(make([]byte, 4096), 0); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		must(t, d.Close())
		if v := w.e.View(); v.State != Started {
			t.Errorf("%s: %s %v", name, v.State, v.Err)
		}
	}
	w := reach(t, Stopped)
	if same, err := markParity(w.file); err != nil || string(same) != string(w.file) {
		t.Error("a good file was changed: ", err)
	}
}

func TestDaemonRestart(t *testing.T) {
	w := reach(t, Started)
	w.open = false
	w.restart(t)
	must(t, w.e.Boot())
	if s := w.e.View().State; s != Started || !w.open {
		t.Error("the running array was disturbed: ", s)
	}
	w.boot(t)
	must(t, w.e.Boot())
	if s := w.e.View().State; s != Stopped {
		t.Error("after a restart of the computer: ", s)
	}
}

func TestBrokenJournalStopsChanges(t *testing.T) {
	w := reach(t, Stopped)
	p, err := w.e.Plan(CmdStart, Args{})
	must(t, err)
	w.store.fail = true
	if w.e.Confirm(p.Token) == nil || len(w.log) != 0 {
		t.Error("changed the array without a journal: ", w.log)
	}
	w.store.fail = false
	if v := w.e.View(); v.Adrift == nil {
		t.Errorf("%+v", v)
	}
}

// TestPowerCuts does random things and cuts the power at random moments. What
// was confirmed as done must still be known, a change cut short must be noticed,
// and the driver must never be led into one of its traps.
func TestPowerCuts(t *testing.T) {
	cuts, unsettled, finished := 0, 0, 0
	for seed := int64(1); seed <= 600; seed++ {
		rnd := rand.New(rand.NewSource(seed))
		w := newWorld(t, 0, 1, 2, 3, 29)
		w.create(t)
		cmds := []Command{CmdStart, CmdStartMaintenance, CmdStop, CmdCheck, CmdPause, CmdResume, CmdCancel, CmdRescan, CmdSettle}
		for i := 0; i < 25; i++ {
			switch rnd.Intn(12) {
			case 0:
				w.sim.Advance(rnd.Intn(600))
			case 1:
				if st := w.e.View().State; len(w.away) == 0 && (st == Stopped || st == Unassigned) {
					w.unplug(1 + rnd.Intn(3))
				}
			}
			cut := rnd.Intn(6) == 0
			if cut {
				w.store.cut, w.store.rnd = 1+rnd.Intn(10), rnd
			}
			c := cmds[rnd.Intn(len(cmds))]
			err := func() (err error) {
				defer func() {
					if r := recover(); r != nil {
						if r != errPower {
							panic(r)
						}
						err = errPower
					}
				}()
				return w.do(c, Args{Correct: rnd.Intn(2) == 0})
			}()
			w.store.cut = 0
			if _, e := w.sim.Status(); e != nil {
				t.Fatalf("seed %d: %s: %v", seed, c, e)
			}
			var no *Refused
			pulled := errors.Is(err, syscall.ENOENT) && len(w.away) > 0 && w.e.View().State == Unassigned
			if err != nil && err != errPower && !errors.As(err, &no) && !pulled {
				t.Fatalf("seed %d: %s: %v", seed, c, err)
			}
			if err == nil {
				finished++
			}
			if err == errPower {
				cuts++
				done := w.e.j.Records()
				w.e = nil
				w.boot(t)
				got := w.e.History()
				must(t, w.e.Boot())
				if c, err := w.e.current(); err != nil || c != nil && c.Outcome != Parked {
					t.Fatalf("seed %d: after a power cut a check counts as %v (%v)", seed, c, err)
				}
				if len(got) < len(done) || len(got) > len(done)+1 {
					t.Fatalf("seed %d: %d journal entries became %d", seed, len(done), len(got))
				}
				for k := range done {
					if !reflect.DeepEqual(got[k], done[k]) {
						t.Fatalf("seed %d: entry %d changed: %v, %v", seed, k, done[k], got[k])
					}
				}
				if s := w.e.View().State; s == Unsettled {
					unsettled++
					if f := w.e.Finding(); !strings.Contains(f, "cut short") {
						t.Fatal(f)
					}
				} else if w.e.j.Unfinished() != nil {
					t.Fatalf("seed %d: not noticed", seed)
				}
			} else if rnd.Intn(15) == 0 {
				w.boot(t)
			} else if rnd.Intn(15) == 0 {
				w.restart(t)
			}
		}
	}
	t.Logf("%d power cuts, %d of them during a change; %d changes finished", cuts, unsettled, finished)
	if cuts < 300 || unsettled < 200 || finished < 2000 {
		t.Error("the test didn't do enough")
	}
}
