package array

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

// These cover where parity checks and replacing disks meet.

func risky(p *Plan, says string) bool { return strings.Contains(strings.Join(p.Risks, "\n"), says) }

func TestReplaceWarnsAboutParity(t *testing.T) {
	// After a power cut, before any check.
	w := reach(t, Started)
	w.boot(t)
	must(t, w.e.Boot())
	w.spare("N2", testKB)
	a := Args{Slot: "disk 2", Disk: "N2"}
	if p := w.plan(t, CmdDiskReplace, a); !risky(p, "stopped without warning") {
		t.Errorf("%q", p.Risks)
	}
	// After a check with errors, also once the driver has forgotten them.
	w = reach(t, Started)
	w.damage(t, 1, 7)
	must(t, w.do(CmdCheck, Args{}))
	w.toEnd(t)
	must(t, w.do(CmdStop, Args{}))
	w.boot(t)
	must(t, w.e.Boot())
	w.spare("N2", testKB)
	if p := w.plan(t, CmdDiskReplace, a); !risky(p, "found 1 errors") {
		t.Errorf("%q", p.Risks)
	}
	if p := w.plan(t, CmdDiskReplace, Args{Slot: "parity", Disk: "N2"}); risky(p, "found 1 errors") {
		t.Error("parity is worked out again, so its errors don't matter")
	}
	// After a clean check, nothing.
	w = reach(t, Started)
	must(t, w.do(CmdCheck, Args{}))
	w.toEnd(t)
	must(t, w.do(CmdStop, Args{}))
	w.spare("N2", testKB)
	if p := w.plan(t, CmdDiskReplace, a); risky(p, "the rebuilt disk") {
		t.Errorf("%q", p.Risks)
	}
}

// A check that was stopped partway mustn't go on after a rebuild, even if the same
// disk was put back and everything looks as before.
func TestRebuildEndsAnEarlierCheck(t *testing.T) {
	w := reach(t, Started)
	must(t, w.do(CmdCheck, Args{}))
	w.sim.Advance(100)
	must(t, w.do(CmdStop, Args{}))
	must(t, w.do(CmdDiskUnassign, Args{Slot: "disk 2"}))
	must(t, w.do(CmdStart, Args{}))
	must(t, w.do(CmdStop, Args{}))
	must(t, w.do(CmdDiskReplace, Args{Slot: "disk 2", Disk: "S2", Erase: "S2"}))
	w.end(t)
	if c := w.look(t); c.Outcome != Cancelled || !strings.Contains(c.Advice, "replaced or rebuilt") {
		t.Errorf("%+v", c)
	}
	var no *Refused
	if err := w.do(CmdResume, Args{}); !errors.As(err, &no) {
		t.Error(err)
	}
}

// The daemon's clock does everything: the schedule waits for the rebuild, the
// files are checked, and only then does the check run.
func TestScheduleAndRebuild(t *testing.T) {
	s := Schedule{Every: "month", Day: 1, From: 60, To: 180, Correct: true}
	w := reach(t, Started)
	w.now = day(2027, 3, 31, 12, 0)
	must(t, w.do(CmdCheck, Args{}))
	w.toEnd(t)
	must(t, w.do(CmdStop, Args{}))
	w.spare("N2", testKB)
	must(t, w.do(CmdDiskReplace, Args{Slot: "disk 2", Disk: "N2"}))
	w.now = day(2027, 4, 1, 1, 30)
	for range 3 {
		w.sim.Advance(10)
		if c, err := w.e.Tick(s); c != "" || err != nil || w.e.View().State != Working {
			t.Fatalf("%q %v", c, err)
		}
	}
	for w.sim.Advance(1000) {
	}
	w.writers = true // the file check has to wait, but that doesn't hold up the schedule
	if c, err := w.e.Tick(s); c != CmdCheck || !errors.Is(err, ErrInUse) {
		t.Fatalf("%q %v", c, err)
	}
	w.writers = false
	if c := w.toEnd(t); c.Outcome != Finished || c.Errors != 0 {
		t.Errorf("%+v", c)
	}
	if r := w.e.View().Rebuild; r.Verdict != Good || !r.Closed || w.checked != 1 {
		t.Errorf("%+v", r)
	}
}

// After a rebuild that can't be trusted, nothing starts by itself.
func TestScheduleWaitsForDoubt(t *testing.T) {
	w := reach(t, Started)
	w.now = day(2027, 3, 31, 12, 0)
	must(t, w.do(CmdStop, Args{}))
	w.spare("N2", testKB)
	must(t, w.do(CmdDiskReplace, Args{Slot: "disk 2", Disk: "N2"}))
	must(t, w.e.keep(func(m *memo) { m.Rebuild.Writes += 1 << 30 })) // as if hardly anything was written
	for w.sim.Advance(1000) {
	}
	w.now = day(2027, 4, 1, 1, 30)
	for range 3 {
		if c, err := w.e.Tick(Schedule{Every: "month", Day: 1, Correct: true}); c != "" || err != nil {
			t.Fatalf("%q %v", c, err)
		}
		w.now = w.now.Add(time.Minute)
	}
	if r := w.e.View().Rebuild; r.Verdict != Doubtful {
		t.Errorf("%+v", r)
	}
}

func TestBlank(t *testing.T) {
	const size = 1 << 30
	for _, x := range []struct {
		at   int64 // one 8 MB stretch of data, or none
		want bool
	}{{-1, true}, {3 << 20, false}, {100 << 20, false}, {size - 4096, false}, {size / 2, false}} {
		got, err := blank(&hole{x.at, size}, 0, size)
		if err != nil || got != x.want {
			t.Errorf("data at %d: %v %v", x.at, got, err)
		}
	}
	if ok, err := blank(bytes.NewReader(make([]byte, 5000)), 0, 5000); !ok || err != nil {
		t.Error(ok, err)
	}
}

type hole struct{ at, size int64 }

func (h *hole) ReadAt(b []byte, off int64) (int, error) {
	if off >= h.size {
		return 0, io.EOF
	}
	for i := range b {
		b[i] = 0
		if x := off + int64(i); h.at >= 0 && x >= h.at && x < h.at+8<<20 {
			b[i] = 1
		}
	}
	return len(b), nil
}

// A new check right after another ended, before the daemon's clock noticed.
func TestCheckAfterCheck(t *testing.T) {
	w := reach(t, Started)
	for range 2 {
		must(t, w.do(CmdCheck, Args{}))
		for w.sim.Advance(1000) {
		}
	}
	w.look(t)
	cs, _, err := w.e.Checks()
	must(t, err)
	if len(cs) != 2 || cs[0].Outcome != Finished || cs[1].Outcome != Finished {
		t.Errorf("%+v", cs)
	}
}
