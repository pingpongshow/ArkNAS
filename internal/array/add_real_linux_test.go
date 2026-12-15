package array

import (
	"crypto/sha256"
	"io"
	"os"
	"strings"
	"time"
)

func (l *lab) tick() {
	l.Helper()
	_, err := l.e.Tick(Schedule{Every: "off"})
	must(l.T, err)
}

// empty reads all of a slot's disk, past the driver.
func (l *lab) empty(slot int) {
	l.Helper()
	kb := l.e.View().Status.Slot[slot].SizeKB
	h := sha256.New()
	io.CopyN(h, zero{}, int64(kb)<<10)
	if l.sum(slot, 0, kb) != [32]byte(h.Sum(nil)) {
		l.Fatalf("%s isn't empty everywhere", SlotName(slot))
	}
}

func (l *lab) added(slot int) {
	l.Helper()
	l.tick()
	v := l.e.View()
	d := v.Status.Slot[slot]
	if v.State != Started || v.Adding == nil || v.Adding.Verdict != Good || d.State != 7 || len(v.Faults) != 0 {
		l.Fatalf("not added: %s %+v %+v", v.State, v.Adding, v.Faults)
	}
	l.empty(slot)
	l.Logf("ADDED %s: %d KB, all zeros; the driver wrote %d KB", SlotName(slot), d.SizeKB, (d.Writes-v.Adding.Writes)*4)
}

func (l *lab) formatted(slot int, fs string) {
	l.Helper()
	must(l.T, l.do(CmdDiskFormat, Args{Slot: SlotName(slot), FS: fs}))
	l.write(slot, "new")
	if err := l.do(CmdDiskFormat, Args{Slot: SlotName(slot), FS: fs}); err == nil {
		l.Fatal("formatted a disk with files")
	}
	l.parity()
}

// adding adds disks in every way to an array with one parity disk and two data
// disks, and then shows that what is on them is protected.
func (l *lab) adding() {
	defer func(n int64) { wipeSafe = n }(wipeSafe)
	wipeSafe = 16 << 20

	l.Log("=== a disk with old files is cleared by the driver, while the array is used")
	if err := l.do(CmdDiskAdd, Args{Disk: "NEWA"}); err == nil || !strings.Contains(err.Error(), "photos") {
		l.Fatal("should say what is on it: ", err)
	}
	must(l.T, l.do(CmdDiskAdd, Args{Disk: "NEWA", Erase: "NEWA"}))
	l.is(Working)
	l.write(1, "meanwhile")
	l.write(2, "meanwhile")
	must(l.T, l.do(CmdPause, Args{}))
	l.tick()
	l.is(Paused)
	must(l.T, l.do(CmdResume, Args{}))
	l.wait()
	l.added(3)
	l.parity()
	l.partitioned(3, "dos")
	l.formatted(3, "xfs")
	l.used()

	l.Log("=== a disk is cleared outside the array, with a restart of the daemon, and added at once")
	must(l.T, l.do(CmdDiskClear, Args{Disk: "NEWB"}))
	half := func() bool { x := l.e.View().Wipes; return len(x) == 1 && x[0].PosKB > 100<<10 }
	for end := time.Now().Add(time.Minute); !half() && time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
	}
	if c, err := l.y.Find("NEWB"); err != nil || len(c.Refuse) == 0 {
		l.Error("the disk isn't claimed while it's cleared")
	}
	l.e.mu.Lock() // the old daemon's work ends here, without a word in the notes
	for _, w := range l.e.memo.Wipes {
		w.Why = "gone"
	}
	l.e.mu.Unlock()
	l.e.jobs.Wait()
	l.daemon()
	if x := l.e.View().Wipes[0]; !x.running() || x.PosKB < 100<<10 {
		l.Errorf("doesn't go on where it was: %+v", x)
	}
	l.e.jobs.Wait()
	if x := l.e.View().Wipes[0]; !x.Clean {
		l.Fatalf("%+v", x)
	}
	must(l.T, l.do(CmdStop, Args{}))
	must(l.T, l.do(CmdDiskAdd, Args{Disk: "NEWB"}))
	l.is(Started)
	l.added(4)
	l.parity()
	l.formatted(4, "btrfs")
	must(l.T, l.do(CmdStop, Args{}))

	l.Log("=== clearing is cut short by stopping the array, and begins again")
	must(l.T, l.do(CmdDiskAdd, Args{Disk: "NEWC", Slot: "disk 7"}))
	time.Sleep(time.Second)
	l.is(Working)
	must(l.T, l.do(CmdStop, Args{}))
	l.daemon()
	l.is(Stopped)
	must(l.T, l.do(CmdStart, Args{}))
	l.is(Working)
	l.wait()
	l.added(7)
	l.parity()
	must(l.T, l.do(CmdStop, Args{}))

	l.Log("=== the new disk can't be written")
	must(l.T, l.do(CmdDiskAdd, Args{Disk: "NEWD", Slot: "disk 5"}))
	time.Sleep(500 * time.Millisecond)
	must(l.T, os.WriteFile("/proc/nmdcmd", []byte("set wrerror 5"), 0))
	for i := 0; l.e.View().State == Working && i < 100; i++ {
		time.Sleep(100 * time.Millisecond)
	}
	v := l.e.View()
	l.Logf("the driver: %s, position %d KB, exit %d, slot state %d", v.State, v.Status.ResyncPosKB, v.Status.SyncExit, v.Status.Slot[5].State)
	l.tick()
	if v = l.e.View(); v.State != Started || v.Status.Slot[5].State != 0 || len(v.Faults) != 1 || !strings.Contains(v.Faults[0].Text, "wasn't added") {
		l.Errorf("%s %+v", v.State, v.Faults)
	}
	l.parity()
	must(l.T, l.do(CmdStop, Args{}))
	must(l.T, l.do(CmdRescan, Args{}))
	l.is(Stopped)

	l.Log("=== a second parity disk")
	must(l.T, l.do(CmdDiskAdd, Args{Disk: "NEWQ", Slot: "parity 2"}))
	l.wait()
	l.tick()
	if v := l.e.View(); v.State != Started || v.Rebuild == nil || v.Rebuild.Verdict != Good {
		l.Fatalf("%s %+v", v.State, v.Rebuild)
	}
	l.parity()
	l.used()
	must(l.T, l.do(CmdStop, Args{}))

	l.Log("=== two data disks at once are gone, one of them new")
	l.pull(1)
	d, err := drive(l.e.View().Status.Slot[3].MemberName)
	must(l.T, err)
	must(l.T, os.WriteFile("/sys/block/"+d+"/device/delete", []byte("1"), 0))
	must(l.T, l.do(CmdRescan, Args{}))
	must(l.T, l.do(CmdStart, Args{}))
	l.is(Started)
	compare(l.T, l.files)
	l.Log("ADDED disks are protected: all files of two missing disks come from parity")
	must(l.T, l.do(CmdStop, Args{}))
}
