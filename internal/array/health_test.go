package array

import (
	"context"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"arrayinspect/internal/driver/sim"
	"arrayinspect/internal/health"
)

// vitals is the part of the fake computer that knows how its disks are.
type vitals struct {
	monitor *health.Monitor
	ills    map[string]*health.Reading // by kernel name; the others are fine
	tests   []string                   // what was asked of the disks
	records []byte
	sampled []int // slots whose files were read back
	broken  int   // slot whose filesystem check fails by itself
	unread  int   // files that can't be read
	looked  int   // how often drives were opened to look for a missing one
}

func (w *world) Health() *health.Monitor {
	if w.monitor == nil {
		w.monitor = health.New((*medic)(w), nil, health.Defaults())
		w.monitor.Now = func() time.Time { return w.now }
		w.monitor.Go = func(f func()) { go f() }
	}
	return w.monitor
}
func (w *world) DriveOf(device string) string { return device }
func (w *world) DriveNamed(serial string) string {
	return w.find(strings.TrimPrefix(serial, "Maker_Model_"))
}
func (w *world) Connected() string { return strings.Join(slices.Sorted(maps.Keys(w.disks)), " ") }
func (w *world) SampleFiles(slot int) (int, int, error) {
	w.sampled = append(w.sampled, slot)
	return 10, w.unread, nil
}

// medic is the world as the monitor sees it.
type medic world

func (w *medic) Drives() (out []health.Drive, _ error) {
	for _, n := range slices.Sorted(maps.Keys(w.disks)) {
		out = append(out, health.Drive{Name: n, ID: (*world)(w).serial(n), Kind: health.HDD})
	}
	return out, nil
}
func (w *medic) Count(string) (uint64, bool, error) { return 0, false, nil }
func (w *medic) Read(_ context.Context, d health.Drive) (*health.Reading, error) {
	if r := w.ills[d.Name]; r != nil {
		c := *r
		return &c, nil
	}
	return &health.Reading{Judged: true, Hours: 1000, Log: []health.Entry{{Kind: health.Extended, Outcome: health.Passed, Hours: 900}},
		Minutes: map[health.TestKind]int{health.Short: 2, health.Extended: 600}}, nil
}
func (w *medic) Power(context.Context, health.Drive) (health.Power, error) { return health.Awake, nil }
func (w *medic) Sleep(context.Context, health.Drive) error                 { return nil }
func (w *medic) Wake(context.Context, health.Drive) error                  { return nil }
func (w *medic) Test(_ context.Context, d health.Drive, k health.TestKind) error {
	w.tests = append(w.tests, string(k)+" "+d.Name)
	return nil
}
func (w *medic) StopTest(_ context.Context, d health.Drive) error {
	w.tests = append(w.tests, "stop "+d.Name)
	return nil
}
func (w *medic) Watch([]health.Drive)    {}
func (w *medic) Who(health.Drive) string { return "" }
func (w *medic) Load() ([]byte, error)   { return w.records, nil }
func (w *medic) Store(b []byte) error    { w.records = b; return nil }

func TestDiskTest(t *testing.T) {
	w := reach(t, Started)
	w.ills = map[string]*health.Reading{"sdc": {Judged: true, Temp: 44, Counts: health.Counts{Replaced: 70}}}
	for _, a := range []Args{{}, {Slot: "disk 9"}, {Slot: "disk 1", Test: "thorough"}, {Disk: "S77"}} {
		w.refuses(t, "", CmdDiskTest, a)
	}
	p := w.plan(t, CmdDiskTest, Args{Slot: "disk 1", Test: "extended"})
	if p.Estimate != 10*time.Hour || len(p.Erases) != 0 || len(w.tests) != 0 {
		t.Error(p, w.tests)
	}
	must(t, w.e.Confirm(p.Token))
	w.refuses(t, "already", CmdDiskTest, Args{Disk: "S1"})
	w.refuses(t, "no test is running", CmdDiskTestStop, Args{Slot: "disk 2"})
	must(t, w.do(CmdDiskTestStop, Args{Slot: "disk 1"}))
	if !slices.Equal(w.tests, []string{"extended sdb", "stop sdb"}) {
		t.Error(w.tests)
	}
	w.vigil(t)
	b, err := w.e.Diagnostics()
	must(t, err)
	if s := string(b); !strings.Contains(s, "extended test of") || !strings.Contains(s, "44 degrees") || strings.Contains(s, "Maker") {
		t.Error(s)
	}
	must(t, w.Health().Tick(health.Use{Labels: map[string]string{"sdc": "pool holidays"}}))
	if b, err = w.e.Diagnostics(); err != nil || strings.Contains(string(b), "holidays") || !strings.Contains(string(b), "a pool") {
		t.Error(err, string(b))
	}
	if got := w.Health().List()[1].Results; len(got) != 1 || got[0].Outcome != health.Aborted || got[0].By != health.Person {
		t.Errorf("%+v", got)
	}
}

// vigil lets the background finish whatever it does.
func (w *world) vigil(t testing.TB) {
	t.Helper()
	for range 20 {
		must(t, w.e.Watch())
		time.Sleep(time.Millisecond)
	}
}

// Work on the array stops tests on its disks and lets none begin.
func TestWorkStopsTests(t *testing.T) {
	w := newWorld(t, 0, 1, 2, 3)
	w.create(t)
	w.spare("N1", testKB)
	must(t, w.do(CmdStart, Args{}))
	must(t, w.do(CmdDiskTest, Args{Slot: "disk 2", Test: "extended"}))
	must(t, w.do(CmdCheck, Args{})) // both can go on together
	w.vigil(t)
	if b := w.e.use().Busy; len(b) != 4 || b["sdc"].Alone || len(w.tests) != 1 {
		t.Errorf("%+v %v", b, w.tests)
	}
	must(t, w.do(CmdStop, Args{}))
	must(t, w.do(CmdDiskReplace, Args{Slot: "disk 1", Disk: "N1"}))
	w.vigil(t)
	if b := w.e.use().Busy; len(b) != 4 || !b["sdc"].Alone || !slices.Equal(w.tests, []string{"extended sdc", "stop sdc"}) {
		t.Errorf("%+v %v", b, w.tests)
	}
	w.refuses(t, "the rebuild", CmdDiskTest, Args{Slot: "disk 2"})
	w.end(t)
	w.tick(t)
	if b := w.e.use().Busy; len(b) != 0 {
		t.Errorf("%+v", b)
	}
	if !slices.Equal(w.sampled, []int{1}) || w.e.View().Rebuild.Sampled != 10 || len(w.e.View().Faults) != 0 {
		t.Error("the files weren't sampled: ", w.sampled, w.e.View().Faults)
	}
}

func TestUnreadableSample(t *testing.T) {
	w := newWorld(t, 0, 1, 2, 3)
	w.create(t)
	w.unread = 2
	w.spare("N1", testKB)
	must(t, w.do(CmdDiskReplace, Args{Slot: "disk 1", Disk: "N1"}))
	w.end(t)
	w.tick(t)
	w.tick(t)
	if f := w.e.View().Faults; len(f) != 1 || !strings.Contains(f[0].Text, "2 of 10 files") || len(w.sampled) != 1 {
		t.Errorf("%+v %v", f, w.sampled)
	}
}

// Every plan that gives a disk a place in the array says what is known about it.
func TestAdviceInPlans(t *testing.T) {
	failing := &health.Reading{Judged: true, Failing: true, Hours: 9000, Log: []health.Entry{{Kind: health.Extended, Outcome: health.Passed, Hours: 8999}}}
	untested := &health.Reading{Judged: true, Hours: 9000}
	for _, c := range []struct {
		cmd Command
		a   Args
		kb  int64
	}{
		{CmdDiskAdd, Args{Disk: "N1"}, testKB},
		{CmdDiskReplace, Args{Slot: "disk 2", Disk: "N1"}, testKB},
		{CmdParitySwap, Args{Slot: "disk 2", Disk: "N1"}, testKB + 1024},
		{CmdConfigNew, Args{Places: []Place{{"parity", "S0", "S0"}, {"disk 1", "S1", ""}, {"disk 2", "S2", ""}, {"disk 3", "N1", "N1"}}, Lose: []string{"disk 3"}}, testKB},
	} {
		for want, x := range map[string]*health.Reading{"will fail soon": failing, "No extended test": untested, "": nil} {
			w := newWorld(t, 0, 1, 2, 3)
			w.create(t)
			w.spare("N1", c.kb)
			w.ills = map[string]*health.Reading{"newN1": x}
			p := w.plan(t, c.cmd, c.a)
			if got := risky(p, "The disk N1: "); got != (want != "") || want != "" && !risky(p, want) {
				t.Errorf("%s, %q: %q", c.cmd, want, p.Risks)
			}
		}
	}
}

func TestArrayAlerts(t *testing.T) {
	w := newWorld(t, 0, 1, 2, 3)
	w.create(t)
	must(t, w.do(CmdStart, Args{}))
	if a := w.e.use().Other; len(a) != 0 {
		t.Fatalf("%+v", a)
	}
	w.at(1, func(d *sim.Device) error { _, err := d.WriteAt(make([]byte, 4096), 40*4096); return err })
	w.disks["sda"].WriteAt(slices.Repeat([]byte{7}, 4096), 32<<10+50*4096)
	must(t, w.do(CmdCheck, Args{}))
	for w.sim.Advance(1000) {
	}
	w.tick(t)
	a := w.e.use().Other
	if len(a) != 1 || a[0].What != "parity check" || a[0].Level != health.Warning || a[0].Do == "" {
		t.Fatalf("%+v", a)
	}
	must(t, w.do(CmdStop, Args{}))
	w.unplug(2)
	must(t, w.do(CmdRescan, Args{}))
	a = w.e.use().Other
	if !slices.ContainsFunc(a, func(a health.Alert) bool { return a.What == "disk 2" && a.Level == health.Urgent }) {
		t.Errorf("%+v", a)
	}
}

// While a copy of parity waits for a missing disk, the clock must not read every
// drive again and again, because that would keep all of them awake.
func TestWaitingDoesntReadDrives(t *testing.T) {
	w := newWorld(t, 0, 1, 2, 3)
	w.create(t)
	w.spare("N1", testKB+1024)
	must(t, w.do(CmdParitySwap, Args{Slot: "disk 2", Disk: "N1"}))
	w.e.jobs.Wait()
	gone := w.disks["newN1"] // the copy is done, and the new disk is pulled out before it's used
	delete(w.disks, "newN1")
	w.tick(t)
	n := w.looked
	for range 50 {
		w.now = w.now.Add(5 * time.Second)
		w.tick(t)
	}
	if n == 0 || w.looked != n {
		t.Errorf("drives were read %d times, and then %d times more", n, w.looked-n)
	}
	w.disks["newN1"] = gone
	w.tick(t)
	if w.looked == n || w.e.View().Swap != nil {
		t.Error("it didn't go on when the disk came back")
	}
}

// A filesystem check that can't run reads a lot each time, so it's tried rarely. It
// doesn't hold up the other disk.
func TestFailingFileCheck(t *testing.T) {
	w := newWorld(t, 0, 1, 2, 3, 29)
	w.create(t)
	w.spare("N1", testKB)
	w.spare("N2", testKB)
	must(t, w.do(CmdDiskReplace, Args{Slot: "disk 1", Disk: "N1"}))
	must(t, w.do(CmdStop, Args{}))
	must(t, w.do(CmdDiskReplace, Args{Slot: "disk 2", Disk: "N2"}))
	for w.sim.Advance(1000) {
	}
	w.broken = 1
	if err := w.e.followUp(); err == nil {
		t.Fatal("it should say that the check failed")
	}
	rs := w.e.View().Rebuild.each()
	if len(rs) != 2 || rs[0].Closed == rs[1].Closed || w.checked != 2 {
		t.Fatalf("%+v, %d checks", rs, w.checked)
	}
	for range 100 {
		w.now = w.now.Add(5 * time.Second)
		w.tick(t)
	}
	if f := w.e.View().Rebuild.each()[0].Files + w.e.View().Rebuild.each()[1].Files; w.checked != 2 || !strings.Contains(f, "can't run") {
		t.Errorf("tried %d times, and it says %q", w.checked, f)
	}
	w.broken = 0
	w.now = w.now.Add(time.Hour)
	w.tick(t)
	if f := w.e.View().Rebuild.each()[0]; w.checked != 3 || !f.Closed || f.Files != "" || len(w.e.View().Faults) != 0 {
		t.Error("it wasn't tried again: ", w.checked, w.e.View().Faults)
	}
}
