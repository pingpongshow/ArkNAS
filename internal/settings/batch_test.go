package settings

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

type fakeSettings struct {
	n, saves int
	fail     bool
	other    string // what someone else saved
}

func (f *fakeSettings) batch() *Batch {
	return &Batch{Quiet: 15 * time.Second, Most: 120 * time.Second,
		Pack: func() ([]byte, error) { return []byte(fmt.Sprint(f.n)), nil },
		Save: func() error {
			if f.fail {
				return errors.New("no stick")
			}
			f.saves++
			return nil
		},
		Saved: func(p []byte) bool { return f.other != "" && string(p) == f.other },
	}
}

// run looks every 2 s from t0 to t1 (in seconds), with change(s) called before each look.
func run(t *testing.T, b *Batch, t0, t1 int, change func(s int)) {
	at := time.Unix(1_000_000, 0)
	for s := t0; s <= t1; s += 2 {
		if change != nil {
			change(s)
		}
		if _, err := b.Look(at.Add(time.Duration(s) * time.Second)); err != nil && err.Error() != "no stick" {
			t.Fatal(err)
		}
	}
}

func TestBatchBurstGivesOneSave(t *testing.T) {
	f := &fakeSettings{}
	b := f.batch()
	run(t, b, 0, 0, nil)
	run(t, b, 2, 30, nil)
	if f.saves != 1 {
		t.Fatalf("the settings as they were at the start: %d saves, want 1", f.saves)
	}
	// 80 changes within 40 s, then quiet
	run(t, b, 32, 200, func(s int) {
		if s < 72 {
			f.n++
		}
	})
	if f.saves != 2 {
		t.Fatalf("a burst of changes: %d saves, want 1 more", f.saves)
	}
}

func TestBatchWaitsForQuiet(t *testing.T) {
	f := &fakeSettings{}
	b := f.batch()
	run(t, b, 0, 20, nil) // saved
	f.n++
	run(t, b, 22, 34, nil)
	if f.saves != 1 {
		t.Fatalf("saved after %d s of quiet, before 15 s", 12)
	}
	run(t, b, 36, 38, nil)
	if f.saves != 2 {
		t.Fatalf("not saved after 15 s of quiet: %d saves", f.saves)
	}
}

func TestBatchTrickleSavesBy120s(t *testing.T) {
	f := &fakeSettings{}
	b := f.batch()
	run(t, b, 0, 20, nil)
	start := 22
	saved := -1
	at := time.Unix(1_000_000, 0)
	for s := start; s <= 400; s += 2 {
		if s%10 == 0 {
			f.n++ // a change every 10 s: never 15 s of quiet
		}
		was := f.saves
		b.Look(at.Add(time.Duration(s) * time.Second))
		if f.saves > was && saved < 0 {
			saved = s
		}
	}
	// the first change was at 30 s
	if saved < 0 || saved-30 > 120 {
		t.Fatalf("a steady trickle was first saved at %d s, more than 120 s after its first change", saved)
	}
	if f.saves < 3 || f.saves > 4 {
		t.Fatalf("a trickle over 370 s gave %d saves, want one about every 2 minutes", f.saves)
	}
}

func TestBatchNowSavesAtOnce(t *testing.T) {
	f := &fakeSettings{}
	b := f.batch()
	run(t, b, 0, 20, nil)
	f.n++
	run(t, b, 22, 24, nil)
	if ok, err := b.Now(); !ok || err != nil || f.saves != 2 {
		t.Fatalf("shutdown: saved %v %v, %d saves", ok, err, f.saves)
	}
	if ok, _ := b.Now(); ok || f.saves != 2 {
		t.Fatal("nothing new, but saved again")
	}
	if _, w := b.Waiting(); w {
		t.Fatal("still waiting after the save")
	}
}

func TestBatchSavedBySomeoneElse(t *testing.T) {
	f := &fakeSettings{}
	b := f.batch()
	run(t, b, 0, 20, nil)
	f.n++
	run(t, b, 22, 24, nil)
	f.other = "1" // "arknas-system settings save" saved them
	run(t, b, 26, 200, nil)
	if f.saves != 1 {
		t.Fatalf("saved again what was saved already: %d saves", f.saves)
	}
	if ok, _ := b.Now(); ok {
		t.Fatal("shutdown saved what was saved already")
	}
}

func TestBatchKeepsTryingWithoutAStick(t *testing.T) {
	f := &fakeSettings{fail: true}
	b := f.batch()
	run(t, b, 0, 60, nil)
	if _, w := b.Waiting(); !w || f.saves != 0 {
		t.Fatal("a failed save isn't waiting any more")
	}
	f.fail = false
	run(t, b, 62, 62, nil)
	if f.saves != 1 {
		t.Fatalf("the stick is back, and the next look saves: %d saves", f.saves)
	}
}

func TestMark(t *testing.T) {
	a, b := []byte("one"), []byte("two")
	m := Mark(a, 2, "sdb")
	if m != Mark(a, 2, "sdb") {
		t.Fatal("the same settings give another mark, so a save of the same isn't left out")
	}
	for _, other := range []string{Mark(b, 2, "sdb"), Mark(a, 1, "sdb"), Mark(a, 2, "sdc")} {
		if other == m {
			t.Fatal("other settings, another format for the other copy, or another stick must be saved")
		}
	}
	if !Unchanged(m, a) || Unchanged(m, b) || Unchanged("", a) {
		t.Fatal("Unchanged")
	}
}
