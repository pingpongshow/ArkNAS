package array

import (
	"strings"
	"testing"
)

func TestVisited(t *testing.T) {
	touch := func(w *world, slot int) {
		w.disks[w.bays[slot]].WriteAt([]byte("mounted somewhere else"), 64*512+4096)
	}
	w := newWorld(t, 0, 1, 2)
	w.create(t)
	w.boot(t)
	must(t, w.e.Boot())
	must(t, w.do(CmdStart, Args{}))
	must(t, w.do(CmdStop, Args{}))
	if len(w.e.book.Marks) != 2 {
		t.Fatal(w.e.book.Marks)
	}
	again := func() string { // the server starts
		t.Helper()
		w.boot(t)
		must(t, w.e.Boot())
		news, err := w.e.Recover(true, true)
		must(t, err)
		return news
	}
	if n := again(); n != "" || w.e.View().State != Started {
		t.Fatal("it doesn't start by itself:", n)
	}
	must(t, w.do(CmdStop, Args{}))
	touch(w, 2)
	n := again()
	if w.e.View().State != Stopped || !strings.Contains(n, "Disk 2 was used by another system") {
		t.Fatal(w.e.View().State, n)
	}
	if n := again(); !strings.Contains(n, "Disk 2 was used") {
		t.Fatal("it's forgotten:", n)
	}
	must(t, w.do(CmdStart, Args{}))
	if _, unclean, _ := w.e.Checks(); unclean.IsZero() {
		t.Error("no parity check follows")
	}
	must(t, w.do(CmdStop, Args{}))
	if n := again(); n != "" || w.e.View().State != Started {
		t.Fatal("it asks again:", n)
	}
	// After a crash, nothing is known.
	touch(w, 1)
	must(t, w.sim.Command("stop"))
	w.mounted = false
	if n := again(); strings.Contains(n, "another system") {
		t.Fatal(n)
	}
}
