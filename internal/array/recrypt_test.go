package array

import (
	"strings"
	"testing"
	"time"

	"arrayinspect/internal/driver"
	"arrayinspect/internal/parttable"
)

// form is what is on one disk while encryption is added or taken away.
type form struct {
	kept    bool   // its old start is saved
	start   string // "plain", "torn" or "header"
	tail    bool   // there is a header at the end
	dark    int    // how much of it is encrypted, in tenths
	touched bool   // the filesystem was used since its start was saved
	small   bool   // there is room for a header behind it
}

type turner struct {
	t     testing.TB
	forms map[int]*form
	works bool // the service runs
}

func (f *form) moving() bool { return f.start == "header" && f.dark < 10 || f.tail && f.dark > 0 }

// sync makes a disk look encrypted to everything else if it is.
func (w *world) sync() {
	for i, f := range w.forms {
		if f.start == "header" || f.tail && f.dark > 0 {
			if w.boxes[i] == nil {
				w.boxes[i] = &box{keys: []string{oldKey}}
			}
		} else if w.boxes[i] != nil && !w.boxes[i].open {
			delete(w.boxes, i)
		}
	}
}

func (w *world) usedForms() {
	for i, f := range w.forms {
		if b := w.boxes[i]; b != nil && !b.open {
			continue
		}
		if f.start == "torn" || f.start == "plain" && f.dark > 0 && !f.tail {
			w.turner.t.Fatalf("disk %d is mounted although it isn't ready: %+v", i, *f)
		}
		f.touched = true
	}
}

func (w *world) Shrink(_ *driver.Status, slot int) error {
	w.spark()
	if w.forms[slot] != nil {
		w.forms[slot].small = true
	}
	w.spark()
	return nil
}
func (w *world) Widen(_ *driver.Status, slot int) error {
	if f := w.forms[slot]; f != nil {
		if f.tail {
			w.turner.t.Error("grown over a header")
		}
		f.small = false
	}
	return nil
}
func (w *world) Stow(_ *driver.Status, slot int, encrypt bool) error {
	w.spark()
	f := w.forms[slot]
	f.kept, f.touched = true, false
	w.spark()
	return nil
}
func (w *world) Turn(_ *driver.Status, slot int, encrypt bool, k Secret) error {
	f := w.forms[slot]
	if !f.kept || f.touched || !f.small && encrypt {
		w.turner.t.Fatalf("it isn't prepared: %+v", *f)
	}
	w.spark()
	f.start = "torn"
	w.spark()
	if encrypt {
		f.start, f.dark = "header", 0
	} else {
		f.start = "plain"
		w.spark()
		f.tail = true
	}
	w.sync()
	w.spark()
	return nil
}
func (w *world) Undo(_ *driver.Status, slot int, encrypt bool) error {
	f := w.forms[slot]
	if f.touched || !f.kept {
		w.turner.t.Fatal("undone, although that isn't possible any more")
	}
	if w.boxes[slot] != nil {
		w.boxes[slot].open = false
	}
	w.spark()
	if encrypt {
		f.start, f.dark = "plain", 0
	} else {
		f.start, f.dark, f.tail = "header", 10, false
	}
	w.sync()
	w.spark()
	return nil
}
func (w *world) Convert(_ *driver.Status, slot int, encrypt bool, k Secret) error {
	if string(k) != oldKey || w.boxes[slot] == nil || !w.boxes[slot].open {
		w.turner.t.Fatal("it isn't unlocked")
	}
	w.spark()
	w.works = true
	return nil
}
func (w *world) Converted(_ *driver.Status, slot int, encrypt bool) (Turned, error) {
	w.spark()
	f := w.forms[slot]
	switch {
	case !f.moving():
		w.works = false
		return Turned{Done: true, Percent: 100}, nil
	case !w.works:
		return Turned{}, nil
	case f.tail:
		f.dark -= 5
	default:
		f.dark += 5
	}
	return Turned{Running: true, Percent: 50}, nil
}
func (w *world) Tidy(_ *driver.Status, slot int) error {
	f := w.forms[slot]
	if f.moving() {
		w.turner.t.Fatal("tidied too early")
	}
	if b := w.boxes[slot]; b != nil {
		b.open = false
	}
	w.spark()
	f.tail, f.kept = false, false
	w.sync()
	w.spark()
	return nil
}

func turnable(t *testing.T, encrypted bool) *world {
	w := vaults(t, 3)
	w.turner = turner{t: t, forms: map[int]*form{1: {start: "plain"}}}
	if encrypted {
		w.forms[1] = &form{start: "header", dark: 10}
	}
	w.sync()
	w.ring = []Secret{Secret(oldKey)}
	must(t, w.do(CmdStart, Args{}))
	return w
}

func (w *world) settled(t *testing.T) {
	t.Helper()
	for range 40 {
		if m, err := w.e.notes(); err != nil {
			t.Fatal(err)
		} else if m.Recrypt == nil {
			return
		}
		w.now = w.now.Add(2 * time.Minute)
		_, err := w.e.Tick(Schedule{})
		must(t, err)
	}
	t.Fatalf("it never ends: %+v %+v", w.e.View().Recrypt, *w.forms[1])
}

// Cut short at every step, and several times: the disk is always usable again, and the
// change is either undone completely or reaches its end.
func TestRecryptPowerCuts(t *testing.T) {
	cuts, undone := 0, 0
	for _, encrypt := range []bool{true, false} {
		cmd := map[bool]Command{true: CmdDiskEncrypt, false: CmdDiskDecrypt}[encrypt]
		for _, power := range []bool{true, false} {
			for at, ended := 1, false; !ended; at++ {
				w := turnable(t, !encrypt)
				run := func(f func()) (cut bool) {
					defer func() {
						if x := recover(); x != nil {
							if cut = true; x != errPower {
								panic(x)
							}
						}
					}()
					f()
					return false
				}
				w.fuse = at
				ended = !run(func() {
					must(t, w.do(cmd, Args{Slot: "disk 1", Key: Secret(oldKey)}))
					w.settled(t)
				})
				for n := 0; n < 3 && !ended; n++ {
					cuts++
					w.fuse = 0
					if power {
						w.works = false
						w.boot(t)
					} else {
						w.ring = nil
						w.dark = false
						w.restart(t)
					}
					w.sync()
					w.fuse = []int{at%9 + 1, at%13 + 5, 0}[n]
					if !run(func() {
						must(t, w.e.Boot())
						_, err := w.e.Recover(power, false)
						must(t, err)
						if w.e.View().State == Unsettled {
							must(t, w.do(CmdSettle, Args{}))
						}
						if w.e.View().State == Stopped {
							must(t, w.do(CmdStart, Args{}))
						}
						if err := w.do(CmdUnlock, Args{Key: Secret(oldKey)}); err != nil && !strings.Contains(err.Error(), "no disk is locked") {
							t.Fatal(err)
						}
						w.settled(t)
					}) {
						break
					}
				}
				w.fuse = 0
				f, b := w.forms[1], w.boxes[1]
				vault := f.start == "header" && f.dark == 10 && !f.tail
				if !vault && (f.start != "plain" || f.dark != 0 || f.tail) || vault != (b != nil) || !w.mounted || vault && !b.open {
					t.Fatalf("%s cut at %d (power %v): %+v, %+v", cmd, at, power, *f, b)
				}
				if vault != encrypt {
					if undone++; ended {
						t.Fatal("it did nothing")
					}
				}
			}
		}
	}
	t.Logf("%d cuts, %d changes were undone", cuts, undone)
	if cuts < 100 || undone == 0 {
		t.Error("the test didn't do enough")
	}
}

func TestRecryptRules(t *testing.T) {
	w := turnable(t, false)
	a := Args{Slot: "disk 1", Key: Secret(oldKey)}
	w.refuses(t, "isn't encrypted", CmdDiskDecrypt, a)
	w.refuses(t, "a key is needed", CmdDiskEncrypt, Args{Slot: "disk 1"})
	w.refuses(t, "too short", CmdDiskEncrypt, Args{Slot: "disk 1", Key: Secret("short")})
	w.refuses(t, "the same key", CmdDiskEncrypt, Args{Slot: "disk 1", Key: Secret("something else")})
	w.refuses(t, "parity disk", CmdDiskEncrypt, Args{Slot: "parity", Key: Secret(oldKey)})
	w.refuses(t, "encrypted already", CmdDiskEncrypt, Args{Slot: "disk 3", Key: Secret(oldKey)})
	if p := w.plan(t, CmdDiskEncrypt, a); !risky(p, "backup") || !risky(p, "header") {
		t.Errorf("%q", p.Risks)
	}
	w.inUse = true
	if err := w.do(CmdDiskEncrypt, a); err == nil || w.forms[1].small {
		t.Error("a disk in use was changed, or stays smaller:", err)
	}
	w.inUse = false
	must(t, w.do(CmdDiskEncrypt, a))
	_, err := w.e.Tick(Schedule{})
	must(t, err)
	w.refuses(t, "has to end first", CmdDiskEncrypt, Args{Slot: "disk 2", Key: Secret(oldKey)})
	for c, x := range map[Command]Args{CmdChangeKey: {Key: Secret(oldKey), NewKey: Secret(newKey)}, CmdDiskRemove: {Slot: "disk 1"}} {
		w.refuses(t, "has to end first", c, x)
	}
	if _, err := w.e.Header(1); err == nil {
		t.Error("a backup of a header that changes")
	}
	// The key is gone, and the service too.
	w.works = false
	w.e.host.Hold(nil)
	_, err = w.e.Tick(Schedule{})
	must(t, err)
	if r := w.e.View().Recrypt; r == nil || !strings.Contains(r.Why, "needs the key") {
		t.Errorf("%+v", r)
	}
	must(t, w.do(CmdUnlock, Args{Key: Secret(oldKey)}))
	w.settled(t)
	if f := w.e.View().Faults; len(f) != 1 || !strings.Contains(f[0].Text, "backed up") {
		t.Errorf("%+v", f)
	}
	must(t, w.do(CmdDiskDecrypt, a))
	w.inUse = true // it can't be finished yet
	for range 8 {
		_, err = w.e.Tick(Schedule{})
		must(t, err)
	}
	if r := w.e.View().Recrypt; r == nil || !strings.Contains(r.Why, "as soon as no program") {
		t.Errorf("%+v", r)
	}
	w.inUse = false
	w.settled(t)
	if w.boxes[1] != nil || w.forms[1].small || len(w.e.View().Faults) != 0 {
		t.Errorf("%+v %+v", *w.forms[1], w.e.View().Faults)
	}
}

// A disk with GPT has slightly less room than one of the same size with MBR. While it's
// being encrypted, its replacement has to get exactly the same room.
func TestFitExactly(t *testing.T) {
	ls := parttable.Layouts(400<<20, 512)
	c := &Candidate{Layouts: ls}
	mbr, gpt := ls[0].KB(), ls[1].KB()
	for _, x := range []struct {
		need, limit uint64
		kind        string
	}{{gpt, 0, "mbr"}, {gpt, gpt, "gpt"}, {mbr, mbr, "mbr"}, {gpt - 4, gpt - 4, ""}, {mbr + 4, mbr + 4, ""}} {
		if l, err := fit(c, false, x.need, x.limit); l.Kind != x.kind || (err == nil) != (x.kind != "") {
			t.Errorf("%+v: %+v, %v", x, l, err)
		}
	}
}
