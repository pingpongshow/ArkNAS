package array

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"strings"
	"time"
)

// sums reads every disk of the array completely, by serial number.
func (l *lab) sums() map[string][32]byte {
	l.Helper()
	m := map[string][32]byte{}
	for i, d := range l.e.View().Status.Slot {
		if d.MemberKB != 0 {
			m[d.MemberID] = l.sum(i, 0, d.MemberKB)
		}
	}
	return m
}

// moved says that the files of one slot are in another one from now on.
func (l *lab) moved(to map[int]int) {
	files := map[string][32]byte{}
	for f, s := range l.files {
		for a, b := range to {
			if old := fmt.Sprintf("/mnt/disk%d/", a); strings.HasPrefix(f, old) {
				f = fmt.Sprintf("/mnt/disk%d/", b) + strings.TrimPrefix(f, old)
				break
			}
		}
		files[f] = s
	}
	l.files = files
}

func (l *lab) no(why string, c Command, a Args) {
	l.Helper()
	var no *Refused
	if _, err := l.e.Plan(c, a); !errors.As(err, &no) || !strings.Contains(no.Reason, why) {
		l.Errorf("should refuse because of %q: %v", why, err)
	} else {
		l.Log(err)
	}
}

// again is the end of the daemon without a word, and its return.
func (l *lab) again() {
	l.Helper()
	l.e.mu.Lock()
	m := l.e.memo
	var r, w *Job
	if m.Removing != nil {
		r = &m.Removing.Job
	}
	if m.Swap != nil {
		w = &m.Swap.Job
	}
	for _, j := range []*Job{r, w} {
		if j != nil {
			j.Why = "gone"
		}
	}
	l.e.mu.Unlock()
	l.e.jobs.Wait()
	for p, f := range l.y.held {
		f.Close()
		delete(l.y.held, p)
	}
	l.daemon()
}

func (l *lab) until2(what string, f func(View) bool) {
	l.Helper()
	for end := time.Now().Add(3 * time.Minute); !f(l.e.View()); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			l.Fatal("too late: ", what)
		}
	}
}

// layouts changes the layout of an array with one or two parity disks in every way.
func (l *lab) layouts() {
	defer func(n, m int64) { emptySafe, wipeSafe = n, m }(emptySafe, wipeSafe)
	emptySafe, wipeSafe = 8<<20, 8<<20
	two := l.e.View().Status.Slot[29].SizeKB != 0
	p, one, other := l.serial(0), l.serial(1), l.serial(2)

	l.Log("=== a new layout, and back")
	file, err := l.e.g.File()
	must(l.T, err)
	before := l.sums()
	must(l.T, l.do(CmdConfigNew, Args{Places: []Place{{"parity", p, p}, {"disk 1", other, ""}, {"disk 3", "NEWA", "NEWA"}}}))
	l.is(Empty)
	l.daemon()
	l.is(Empty)
	must(l.T, l.do(CmdConfigRestore, Args{}))
	l.is(Stopped)
	if now, _ := l.e.g.File(); !bytes.Equal(now, file) || !maps.Equal(l.sums(), before) {
		l.Fatal("something changed")
	}
	l.Log("IDENTICAL: the array file and all disks, after a new layout and back")

	l.Log("=== disks 1 and 2 change places, and parity is kept")
	a := Args{Trust: true, Places: []Place{{"parity", p, ""}, {"disk 1", other, ""}, {"disk 2", one, ""}}}
	if two {
		q := l.serial(29)
		three := l.serial(3)
		a.Places = append(a.Places, Place{"disk 3", three, ""}, Place{"parity 2", q, ""})
		l.no("parity isn't right", CmdConfigNew, a)
		a.Places = a.Places[:4] // without the second
	}
	must(l.T, l.do(CmdConfigNew, a))
	must(l.T, l.do(CmdStart, Args{}))
	l.is(Working)
	if w := work(l.e.View().Status); w != "parity check" {
		l.Fatal("the driver does a ", w)
	}
	l.wait()
	l.tick()
	if s := l.e.View().Status; s.SyncErrors != 0 || s.SyncExit != 0 {
		l.Fatalf("parity: %d errors, exit %d", s.SyncErrors, s.SyncExit)
	}
	l.moved(map[int]int{1: 2, 2: 1})
	compare(l.T, l.files)
	must(l.T, l.do(CmdStop, Args{}))
	l.no("has been started", CmdConfigRestore, Args{})

	l.Log("=== a disk more, and parity is worked out again")
	ps := []Place{{"parity", p, ""}, {"disk 1", other, ""}, {"disk 2", one, ""}, {"disk 4", "NEWA", "NEWA"}}
	if two {
		ps = append(ps, Place{"disk 3", a.Places[3].Disk, ""}, Place{"parity 2", "NEWQ", ""})
	}
	must(l.T, l.do(CmdConfigNew, Args{Places: ps}))
	must(l.T, l.do(CmdStart, Args{}))
	l.is(Working)
	compare(l.T, l.files)
	l.wait()
	l.tick()
	if v := l.e.View(); v.Rebuild == nil || v.Rebuild.Verdict != Good || two != (v.Rebuild.With != nil) || len(v.Faults) != 0 {
		l.Fatalf("%+v %+v", v.Rebuild, v.Faults)
	}
	l.parity()
	must(l.T, l.do(CmdDiskFormat, Args{Slot: "disk 4"}))
	l.write(4, "going")
	l.used()

	l.Log("=== disk 4 is emptied and leaves, and parity stays right")
	for f := range l.files {
		if strings.HasPrefix(f, "/mnt/disk4/") {
			delete(l.files, f)
		}
	}
	hold, err := os.Open("/mnt/disk4")
	must(l.T, err)
	rm := Args{Slot: "disk 4", Erase: "NEWA"}
	if err := l.do(CmdDiskRemove, rm); err == nil || !strings.Contains(err.Error(), "In use by") {
		l.Fatal("emptied a disk in use: ", err)
	}
	hold.Close()
	if l.e.View().State == Unsettled {
		must(l.T, l.do(CmdSettle, Args{}))
	}
	must(l.T, l.do(CmdDiskRemove, rm))
	going := func(v View) bool { return v.Removing != nil && v.Removing.PosKB > 40<<10 }
	l.until2("emptying begins", going)
	l.write(1, "meanwhile")
	must(l.T, l.do(CmdStop, Args{})) // while it's being emptied
	l.is(Stopped)
	at := l.e.View().Removing.PosKB
	must(l.T, l.do(CmdStart, Args{}))
	if _, err := os.Stat("/mnt/disk4"); err == nil {
		l.Error("the disk was mounted")
	}
	l.tick()
	l.until2("emptying goes on", func(v View) bool { return v.Removing.PosKB > at+20<<10 })
	l.again() // the daemon restarts while the array runs
	l.is(Started)
	l.tick()
	l.until2("emptying ends", func(v View) bool { l.tick(); return !v.Removing.going() })
	if r := l.e.View().Removing; !r.Done {
		l.Fatalf("%+v", r)
	}
	l.empty(4)
	l.parity()
	must(l.T, l.do(CmdStop, Args{}))
	must(l.T, l.do(CmdDiskRemove, rm))
	l.is(Stopped)
	must(l.T, l.do(CmdStart, Args{}))
	compare(l.T, l.files)
	l.parity()
	must(l.T, l.do(CmdStop, Args{}))
	l.Log("ADDED and removed: disk 4 is gone, all files are there, and parity matched all the time")

	l.Log("=== disk 1 is replaced by a disk that is larger than parity")
	slot := 0
	if two && l.e.View().Status.Slot[29].SizeKB < l.e.View().Status.Slot[0].SizeKB {
		slot = 29
	}
	o, old := l.original(slot), l.serial(slot)
	l.pull(1)
	l.no("larger than the smallest parity disk", CmdDiskReplace, Args{Slot: "disk 1", Disk: "BIGX"})
	must(l.T, l.do(CmdParitySwap, Args{Slot: "disk 1", Disk: "BIGX"}))
	l.until2("copying begins", func(v View) bool { return v.Swap.PosKB > 40<<10 })
	l.no("nothing may change", CmdStart, Args{})
	if _, err := os.OpenFile("/dev/"+l.member(old), os.O_RDONLY|os.O_EXCL, 0); err == nil {
		l.Error("the old parity disk isn't claimed")
	}
	l.again()
	if w := l.e.View().Swap; w.PosKB < 40<<10 && !w.Check {
		l.Errorf("doesn't go on where it was: %+v", w)
	}
	l.e.jobs.Wait()
	w := l.e.View().Swap
	if !w.Done {
		l.Fatalf("%+v", w)
	}
	l.is(Stopped)
	f, err := os.Open("/dev/" + l.member("BIGX"))
	must(l.T, err)
	h := sha256.New()
	io.Copy(h, io.NewSectionReader(f, 0, int64(o.kb)<<10))
	same := [32]byte(h.Sum(nil)) == o.sum
	rest, err := blank(f, int64(o.kb)<<10, int64(w.SizeKB)<<10)
	f.Close()
	if !same || !rest || err != nil {
		l.Fatal("the copy isn't identical ", err)
	}
	l.Logf("IDENTICAL copy of %s: %d KB, sha256 %x, and %d KB of zeros behind it", SlotName(slot), o.kb, o.sum[:8], w.SizeKB-o.kb)
	l.tick() // now the array starts by itself
	l.is(Working)
	compare(l.T, l.files)
	l.trusted()
	if s := l.e.View().Status; !strings.HasSuffix(s.Slot[slot].ID, "BIGX") || !strings.HasSuffix(s.Slot[1].ID, old) {
		l.Errorf("%s, %s", s.Slot[slot].ID, s.Slot[1].ID)
	}
	l.closed()
	compare(l.T, l.files)
	l.parity()
	l.used()
	must(l.T, l.do(CmdStop, Args{}))
}

// member finds the partition of a drive.
func (l *lab) member(serial string) string {
	l.Helper()
	c, err := l.y.Find(serial)
	must(l.T, err)
	p, err := partition(c.Name, c.Current.Start)
	must(l.T, err)
	return p
}
