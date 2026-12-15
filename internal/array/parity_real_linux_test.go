package array

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestRealCheck checks parity on real drives with planted errors, across real
// restarts. test/os/checks.py runs it once for each PART and restarts the machine
// in between. Its settings folder is the system's own, kept on the boot stick.
func TestRealCheck(t *testing.T) {
	part := os.Getenv("ARKNAS_PART")
	if part == "" {
		t.Skip("needs a test machine")
	}
	var want []uint64 // the sectors where parity was damaged
	must(t, json.Unmarshal([]byte(os.Getenv("ARKNAS_PLACES")), &want))
	y := &System{Config: "/etc/arknas", Run: "/run/arknas/array", Mnt: "/mnt", Persist: func() error {
		return tool("/run/arknas-system", "settings", "save")
	}}
	f, err := os.OpenFile("/run/journal", os.O_RDWR|os.O_CREATE, 0o600)
	must(t, err)
	defer f.Close()
	must(t, f.Truncate(JournalSize))
	j, err := OpenJournal(f)
	must(t, err)
	e := NewEngine(NewGuard(y), j, y)
	must(t, e.Boot())
	do := func(c Command, a Args) {
		t.Helper()
		p, err := e.Plan(c, a)
		must(t, err)
		must(t, e.Confirm(p.Token))
	}
	off := Schedule{Every: "off"}
	look := func() Check {
		t.Helper()
		_, err := e.Tick(off)
		must(t, err)
		cs, _, err := e.Checks()
		must(t, err)
		return cs[len(cs)-1]
	}
	upTo := func(p int) {
		t.Helper()
		for end := time.Now().Add(10 * time.Minute); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
			if c := look(); percent(&c) >= p || !c.open() {
				if !c.open() {
					t.Fatalf("the check ended too early: %+v", c)
				}
				return
			}
		}
		t.Fatal("the check doesn't get anywhere")
	}
	finish := func(errors int, places []uint64, says string) Check {
		t.Helper()
		must(t, finishCheck(e))
		c := look()
		t.Logf("%+v", c)
		if c.Outcome != Finished || c.Errors != errors || !slices.Equal(c.Places, places) || !strings.Contains(c.Advice, says) {
			t.Errorf("wanted %d errors at %v", errors, places)
		}
		at := uint64(0)
		for _, s := range c.Sessions {
			if s.FromKB != at || s.ToKB <= at {
				t.Errorf("the sessions leave a gap: %+v", c.Sessions)
			}
			at = s.ToKB
		}
		if at != c.SizeKB {
			t.Errorf("compared %d of %d KB", at, c.SizeKB)
		}
		return c
	}

	switch part {
	case "begin":
		do(CmdImport, Args{From: os.Getenv("ARKNAS_REAL_ARRAY")})
		do(CmdStart, Args{})
		do(CmdCheck, Args{})
		upTo(10)
		do(CmdPause, Args{})
		do(CmdResume, Args{}) // the driver still knows this one
		upTo(30)
		do(CmdStop, Args{})
		if c := look(); c.Outcome != Parked || percent(&c) < 30 {
			t.Errorf("%+v", c)
		}
	case "continue": // after a restart of the computer
		if c := look(); c.Outcome != Parked {
			t.Fatalf("the check was forgotten: %+v", c)
		}
		do(CmdStart, Args{})
		if cmd, err := e.Tick(off); cmd != CmdResume || err != nil { // by itself
			t.Fatal(cmd, err)
		}
		if c := finish(len(want), want, "cause isn't known"); len(c.Sessions) != 3 {
			t.Errorf("%d sessions", len(c.Sessions))
		}
		do(CmdCheck, Args{})
		upTo(30)
		t.Log("ready for the power cut")
	case "after-cut":
		cs, unclean, err := e.Checks()
		must(t, err)
		if cs[len(cs)-1].Outcome != CutShort || unclean.IsZero() {
			t.Fatalf("the power cut wasn't noticed: %+v", cs[len(cs)-1])
		}
		time.Sleep(time.Second)
		do(CmdStart, Args{})
		if cmd, err := e.Tick(off); cmd != CmdCheck || err != nil {
			t.Fatal(cmd, err)
		}
		if c := finish(len(want), want, "normal after the server stopped"); c.Correct || c.By != ByPowerCut {
			t.Errorf("%+v", c)
		}
		do(CmdCheck, Args{Correct: true})
		finish(len(want), want, "was corrected")
		do(CmdCheck, Args{})
		finish(0, nil, "Everything matches")
		do(CmdStop, Args{})
	}
	zeros(t, part)
}
