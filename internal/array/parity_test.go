package array

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// damage changes a block of a disk behind the driver's back.
func (w *world) damage(t *testing.T, slot int, blocks ...int64) {
	for _, b := range blocks {
		_, err := w.disks[w.bays[slot]].WriteAt([]byte{0xA5, 1, 2, 3}, 32*1024+b*4096)
		must(t, err)
		w.places = append(w.places, uint64(b*8))
	}
}

func (w *world) toEnd(t *testing.T) *Check {
	t.Helper()
	for w.sim.Advance(1000) {
	}
	return w.look(t)
}

// look lets the daemon notice what happened, without doing anything by itself.
func (w *world) look(t *testing.T) *Check {
	t.Helper()
	_, err := w.e.Tick(Schedule{Every: "off"})
	must(t, err)
	cs, _, err := w.e.Checks()
	must(t, err)
	if len(cs) == 0 {
		return nil
	}
	return &cs[len(cs)-1]
}

func TestPlantedErrors(t *testing.T) {
	w := reach(t, Started)
	w.damage(t, 1, 3, 200, 500)
	must(t, w.do(CmdCheck, Args{}))
	c := w.toEnd(t)
	if c.Outcome != Finished || c.Errors != 3 || !slices.Equal(c.Places, []uint64{24, 1600, 4000}) || !strings.Contains(c.Advice, "cause isn't known") {
		t.Errorf("%+v", c)
	}
	must(t, w.do(CmdCheck, Args{}))
	if c = w.toEnd(t); c.Errors != 3 || !strings.Contains(c.Advice, "same places") {
		t.Errorf("%+v", c)
	}
	w.damage(t, 2, 77) // another place, as if the memory were faulty
	must(t, w.do(CmdCheck, Args{}))
	if c = w.toEnd(t); c.Errors != 4 || !strings.Contains(c.Advice, "don't correct") {
		t.Errorf("%+v", c)
	}
	must(t, w.do(CmdCheck, Args{Correct: true}))
	if c = w.toEnd(t); c.Errors != 4 || !c.Correct || !strings.Contains(c.Advice, "was corrected") {
		t.Errorf("%+v", c)
	}
	w.places = nil
	must(t, w.do(CmdCheck, Args{}))
	if c = w.toEnd(t); c.Errors != 0 || c.Advice != "Everything matches." {
		t.Errorf("%+v", c)
	}
}

// A check is spread over several stops, a daemon restart and a restart of the
// computer, and still finds each error exactly once.
func TestCheckSurvivesRestarts(t *testing.T) {
	w := reach(t, Started)
	w.damage(t, 1, 10, 150, 300, 450)
	must(t, w.do(CmdCheck, Args{}))
	w.sim.Advance(100) // past block 10
	must(t, w.do(CmdStop, Args{}))
	must(t, w.do(CmdStart, Args{}))
	if v := w.e.View(); v.State != Started || v.Status.ResyncPosKB != 0 {
		t.Fatal("the driver should have forgotten the check")
	}
	must(t, w.do(CmdResume, Args{}))
	w.sim.Advance(100) // past 150
	w.restart(t)       // only the daemon
	must(t, w.e.Boot())
	if c := w.look(t); c.Outcome != Ongoing || c.PosKB != 800 || c.Errors != 2 {
		t.Fatalf("%+v", c)
	}
	must(t, w.do(CmdPause, Args{}))
	must(t, w.do(CmdStop, Args{}))
	w.boot(t)
	must(t, w.e.Boot())
	must(t, w.do(CmdStart, Args{}))
	must(t, w.do(CmdResume, Args{}))
	c := w.toEnd(t)
	if c.Outcome != Finished || c.Errors != 4 || len(c.Sessions) != 3 {
		t.Fatalf("%+v", c)
	}
	at := uint64(0)
	for _, s := range c.Sessions {
		if s.FromKB != at || s.ToKB <= s.FromKB || s.End.IsZero() {
			t.Errorf("sessions leave a gap: %+v", c.Sessions)
		}
		at = s.ToKB
	}
	if at != c.SizeKB {
		t.Errorf("only %d of %d KB was compared", at, c.SizeKB)
	}
	var no *Refused
	if err := w.do(CmdResume, Args{}); !errors.As(err, &no) {
		t.Error("a finished check was continued: ", err)
	}
}

func TestPowerCutDuringCheck(t *testing.T) {
	for _, pause := range []bool{false, true} {
		w := reach(t, Started)
		must(t, w.do(CmdCheck, Args{}))
		w.sim.Advance(100)
		if pause {
			must(t, w.do(CmdPause, Args{}))
		}
		w.boot(t) // without stopping the array
		must(t, w.e.Boot())
		cs, unclean, err := w.e.Checks()
		must(t, err)
		if cs[0].Outcome != CutShort || unclean.IsZero() {
			t.Fatalf("not noticed: %+v", cs)
		}
		must(t, w.do(CmdStart, Args{}))
		if w.do(CmdResume, Args{}) == nil {
			t.Fatal("went on although the first part may no longer be true")
		}
		w.now = w.now.Add(time.Minute)
		w.damage(t, 1, 5)
		if c, err := w.e.Tick(Schedule{Every: "off"}); c != CmdCheck || err != nil {
			t.Fatalf("no check after a power cut: %q %v", c, err)
		}
		c := w.toEnd(t)
		if c.By != ByPowerCut || c.Correct || c.Errors != 1 || !strings.Contains(c.Advice, "normal after the server stopped") {
			t.Errorf("%+v", c)
		}
		if _, unclean, _ = w.e.Checks(); !unclean.IsZero() {
			t.Error("still counts as unclean")
		}
	}
	// A power cut with the array running, but no check, is noticed too.
	w := reach(t, Started)
	w.boot(t)
	must(t, w.e.Boot())
	if _, unclean, _ := w.e.Checks(); unclean.IsZero() {
		t.Error("not noticed")
	}
	// A clean stop isn't one.
	w = reach(t, Started)
	must(t, w.do(CmdStop, Args{}))
	w.boot(t)
	must(t, w.e.Boot())
	if _, unclean, _ := w.e.Checks(); !unclean.IsZero() {
		t.Error("a clean stop was taken for a power cut")
	}
}

func TestResumeNeedsTheSameDisks(t *testing.T) {
	w := reach(t, Started)
	must(t, w.do(CmdCheck, Args{}))
	w.sim.Advance(100)
	must(t, w.do(CmdStop, Args{}))
	w.unplug(2)
	must(t, w.do(CmdRescan, Args{}))
	must(t, w.do(CmdStart, Args{}))
	var no *Refused
	if err := w.do(CmdResume, Args{}); !errors.As(err, &no) || !strings.Contains(no.Reason, "disks have changed") {
		t.Error(err)
	}
	if c, err := w.e.Tick(Schedule{Every: "month", Day: 1}); c != "" || err != nil {
		t.Errorf("a scheduled check began without a failed disk: %q %v", c, err)
	}
	// The old one was given up by itself, so it doesn't stand in the way of later ones.
	if c := w.look(t); c.Outcome != Broken || !strings.Contains(c.Advice, "disks of the array changed") {
		t.Errorf("%+v", c)
	}
}

// The most dangerous thing a driver start position can do is leave a rebuilt
// disk partly empty and marked as good.
func TestNeverPartway(t *testing.T) {
	w := reach(t, Started)
	must(t, w.do(CmdStop, Args{}))
	w.spare("N2", testKB)
	must(t, w.do(CmdDiskReplace, Args{Slot: "disk 2", Disk: "N2"}))
	must(t, w.do(CmdCancel, Args{}))
	s, err := w.e.g.Status()
	must(t, err)
	if work(s) != "rebuild" {
		t.Fatal("not a rebuild: ", s.Action)
	}
	w.log = nil
	if err := w.e.g.CheckFrom(false, 400); !errors.Is(err, ErrUncertain) || len(w.log) != 0 {
		t.Error("a rebuild was started partway: ", err, w.log)
	}
	w = reach(t, Started)
	for _, at := range []uint64{1, testKB, 1 << 40} {
		if w.e.g.CheckFrom(false, at) == nil {
			t.Error("accepted the position ", at)
		}
	}
}

func day(y int, m time.Month, d, h, min int) time.Time {
	return time.Date(y, m, d, h, min, 0, 0, time.Local)
}

func TestScheduleDates(t *testing.T) {
	for _, x := range []struct {
		s         Schedule
		now, want time.Time
	}{
		{Schedule{Every: "month", Day: 1, From: 60}, day(2027, 3, 10, 12, 0), day(2027, 3, 1, 1, 0)},
		{Schedule{Every: "month", Day: 1, From: 60}, day(2027, 3, 1, 0, 59), day(2027, 2, 1, 1, 0)},
		{Schedule{Every: "month", Day: 31, From: 60}, day(2027, 3, 1, 12, 0), day(2027, 2, 28, 1, 0)},
		{Schedule{Every: "month", Day: 31}, day(2028, 2, 29, 12, 0), day(2028, 2, 29, 0, 0)},
		{Schedule{Every: "week", Weekday: time.Sunday, From: 120}, day(2027, 1, 15, 12, 0), day(2027, 1, 10, 2, 0)},
		{Schedule{Every: "quarter", Day: 5, Month: 2}, day(2027, 4, 30, 12, 0), day(2027, 2, 5, 0, 0)},
		{Schedule{Every: "year", Day: 24, Month: 6}, day(2027, 6, 23, 12, 0), day(2026, 6, 24, 0, 0)},
	} {
		if got, ok := x.s.Latest(x.now); !ok || !got.Equal(x.want) {
			t.Errorf("%+v at %v: %v, want %v", x.s, x.now, got, x.want)
		}
	}
	for _, bad := range []Schedule{{Every: "hour"}, {Every: "month"}, {Every: "month", Day: 32}, {Every: "year", Day: 1}, {Every: "week", Weekday: 7},
		{Every: "month", Day: 1, From: 1440}, {Every: "month", Day: 1, To: -1}} {
		if bad.Valid() == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

// TestNights lets the clock run. The check may run only from 1:00 to 3:00 and
// needs three nights; a person's own pause and cancel are respected.
func TestNights(t *testing.T) {
	s := Schedule{Every: "month", Day: 1, From: 60, To: 180}
	w := reach(t, Started)
	w.now = day(2027, 3, 1, 12, 0)
	must(t, w.do(CmdCheck, Args{})) // so the first date is 1 April
	w.toEnd(t)
	run := func(until time.Time, perMinute int) (log []string) {
		step := time.Minute
		for ; w.now.Before(until); w.now = w.now.Add(step) {
			if step = time.Minute; w.now.Hour() > 3 && w.now.Hour() < 23 && w.now.Minute() == 0 {
				step = time.Hour // nothing is meant to happen during the day
			}
			w.sim.Advance(perMinute * int(step/time.Minute))
			c, err := w.e.Tick(s)
			must(t, err)
			if c != "" {
				log = append(log, w.now.Format("02 15:04 ")+string(c))
			}
		}
		return log
	}
	want := []string{"01 01:00 parity check", "01 03:00 parity pause", "02 01:00 parity resume", "02 03:00 parity pause", "03 01:00 parity resume"}
	if got := run(day(2027, 4, 20, 0, 0), 2); !reflect.DeepEqual(got, want) {
		t.Fatalf("%q", got)
	}
	if c := w.look(t); c.Outcome != Finished || c.By != BySchedule || len(c.Sessions) != 3 {
		t.Fatalf("%+v", c)
	}
	// A person pauses it in May: it stays paused until June.
	run(day(2027, 5, 1, 1, 30), 2)
	must(t, w.do(CmdPause, Args{}))
	if got := run(day(2027, 6, 1, 0, 59), 2); len(got) != 0 {
		t.Errorf("didn't respect the pause: %q", got)
	}
	if got := run(day(2027, 6, 1, 1, 2), 2); !slices.Equal(got, []string{"01 01:00 parity resume"}) {
		t.Errorf("%q", got)
	}
	must(t, w.do(CmdCancel, Args{}))
	// The check from May began before June's date, so June's check still runs.
	if got := run(day(2027, 6, 1, 1, 10), 2); !slices.Equal(got, []string{"01 01:02 parity check"}) {
		t.Errorf("%q", got)
	}
	must(t, w.do(CmdCancel, Args{}))
	if got := run(day(2027, 7, 1, 0, 59), 2); len(got) != 0 {
		t.Errorf("didn't respect the cancel: %q", got)
	}
	// A person's own check isn't bound to the hours.
	must(t, w.do(CmdCheck, Args{}))
	if got := run(day(2027, 7, 1, 8, 0), 2); len(got) != 0 {
		t.Errorf("%q", got)
	}
	if c := w.look(t); c.Outcome != Finished || c.By != ByPerson {
		t.Errorf("%+v", c)
	}
	// The server was off on the date: the check runs on the next night.
	must(t, w.do(CmdStop, Args{}))
	if got := run(day(2027, 8, 9, 12, 0), 0); len(got) != 0 {
		t.Errorf("%q", got)
	}
	must(t, w.do(CmdStart, Args{}))
	if got := run(day(2027, 8, 10, 1, 5), 2); !slices.Equal(got, []string{"10 01:00 parity check"}) {
		t.Errorf("%q", got)
	}
}

func TestWindowOverMidnight(t *testing.T) {
	s := Schedule{Every: "month", Day: 1, From: 23 * 60, To: 5 * 60}
	for h, want := range map[int]bool{22: false, 23: true, 0: true, 4: true, 5: false, 12: false} {
		if s.inWindow(day(2027, 1, 2, h, 0)) != want {
			t.Error(h)
		}
	}
}

func TestPlacesFromKernelMessages(t *testing.T) {
	got := places([]string{
		"6,1,100,-;nmd: recovery thread: check P Q ...\n", "6,2,101,-;nmd: recovery thread: P incorrect, sector=8\n",
		"6,3,200,-;nmd: recovery thread: check P Q ...\n", "4,4,201,-;something else, sector=99\n",
		"6,5,202,-;nmd: recovery thread: PQ incorrect, sector=1600\n SUBSYSTEM=x\n", "6,6,203,-;nmd: recovery thread: Q corrected, sector=4000\n",
		"6,7,204,-;nmd: recovery thread: stopped logging\n", "6,8,205,-;nmd: recovery thread: exit status: 0\n"})
	if !slices.Equal(got, []uint64{1600, 4000}) {
		t.Error(got)
	}
}

func TestDamagedHistory(t *testing.T) {
	w := reach(t, Stopped)
	w.ledger = []byte(`{"checks":[{`)
	w.restart(t)
	must(t, w.e.Boot())
	if _, unclean, err := w.e.Checks(); err != nil || unclean.IsZero() {
		t.Error("should assume the worst: ", unclean, err)
	}
	must(t, w.do(CmdStart, Args{}))
	if len(w.e.History()) == 0 {
		t.Error("the array can't be used")
	}
	for i := 0; i < keptChecks+20; i++ {
		must(t, w.e.edit(func(b *book) { b.Checks = append(b.Checks, Check{Outcome: Finished, Errors: i}) }))
	}
	cs, _, _ := w.e.Checks()
	if len(cs) != keptChecks || cs[len(cs)-1].Errors != keptChecks+19 {
		t.Error(len(cs))
	}
}
