package array

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"arrayinspect/internal/driver"
	"arrayinspect/internal/superblock"
)

// TestRealFailures lets disks of a real array fail, with the real driver. It erases
// drives, so it runs only in a test machine, which test/os/failures.py sets up. That
// script also makes the drives fail: the emulated drive then really reports errors.
func TestRealFailures(t *testing.T) {
	from, what := os.Getenv("ARKNAS_REAL_ARRAY"), os.Getenv("ARKNAS_FAILURES")
	run := map[string]func(*lab){"one": (*lab).secondFails, "gone": (*lab).secondIsPulled, "two": (*lab).bothFail, "beyond": (*lab).thirdFails,
		"xfs": (*lab).xfsDamage, "btrfs": (*lab).btrfsDamage, "luks": (*lab).encrypted}[what]
	if from == "" || run == nil {
		t.Skip("needs a test machine")
	}
	if what == "one" || what == "gone" { // the same array with only one parity disk
		f := from + "/super.dat"
		b, err := os.ReadFile(f)
		must(t, err)
		sb, err := superblock.Parse(b)
		must(t, err)
		sb.Disks[driver.SlotQ].State, sb.Disks[driver.SlotQ].SizeKB, sb.Disks[driver.SlotQ].ID = active, 0, ""
		must(t, os.WriteFile(f, sb.Encode(), 0o600))
	}
	l := &lab{T: t, dir: t.TempDir(), files: map[string][32]byte{}}
	l.y = &System{Config: l.dir + "/config", Run: l.dir + "/run", Mnt: "/mnt", Persist: func() error { return nil }}
	l.daemon()
	must(t, l.do(CmdImport, Args{From: from}))
	must(t, l.do(CmdStart, Args{}))
	ds, err := l.e.Disks()
	must(t, err)
	for _, d := range ds {
		if d.Where == "" {
			l.Logf("disk %d isn't mounted: %s", d.Slot, d.Detail)
			continue
		}
		l.files[d.Where+"/data.bin"] = sumFile(t, d.Where+"/data.bin")
		l.write(d.Slot, "first")
	}
	must(t, l.do(CmdStop, Args{}))
	run(l)
	l.is(Stopped)
	locked(t, true)
	zeros(t, "everything")
	r, err := l.e.Diagnostics()
	must(t, err)
	for _, x := range []string{"T03S", "T05S", "NEW", "data.bin", "first-", "QEMU_", "SerialNumber"} {
		if bytes.Contains(r, []byte(x)) {
			t.Errorf("the diagnostics have %q in them", x)
		}
	}
	if len(r) < 1000 {
		t.Error("the diagnostics are empty")
	}
}

// host asks the script outside to change how a drive behaves: "dead SERIAL",
// "bad SERIAL SECTOR" or "good SERIAL".
func (l *lab) host(f string, a ...any) {
	l.Helper()
	what := fmt.Sprintf(f, a...)
	os.Remove("/run/answer")
	must(l.T, os.WriteFile("/run/ask.new", []byte(what), 0o600))
	must(l.T, os.Rename("/run/ask.new", "/run/ask"))
	for range 600 {
		if b, err := os.ReadFile("/run/answer"); err == nil && len(b) > 0 {
			if !strings.HasPrefix(string(b), "ok") {
				l.Fatalf("%s: %s", what, b)
			}
			l.Log("HOST " + what)
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	l.Fatal("no answer from the script")
}

func (l *lab) serial(slot int) string {
	id := l.e.View().Status.Slot[slot].MemberID
	return id[strings.LastIndexByte(id, '_')+1:]
}

// until lets the daemon's clock tick until something is so.
func (l *lab) until(what string, f func(View) bool) View {
	l.Helper()
	for end := time.Now().Add(5 * time.Minute); ; time.Sleep(200 * time.Millisecond) {
		if _, err := l.e.Tick(Schedule{Every: "off"}); err != nil {
			l.Log("the clock: ", err)
		}
		v := l.e.View()
		if f(v) {
			return v
		}
		if time.Now().After(end) {
			l.Fatalf("never happened: %s. The array is %s, %+v, %s", what, v.State, v.Faults, told(v.Recovery))
		}
	}
}

func (l *lab) at(percent uint64) {
	l.Helper()
	l.until("the rebuild gets there", func(v View) bool {
		if v.State != Working {
			l.Fatal("the rebuild ended too early: ", v.State)
		}
		return v.Status.ResyncPosKB*100 >= percent*v.Status.ResyncSizeKB
	})
}

// sectors counts what was written to a slot's drive, as the kernel sees it.
func (l *lab) sectors(slot int) string {
	d, err := drive(l.e.View().Status.Slot[slot].MemberName)
	if err != nil {
		return "gone"
	}
	b, _ := os.ReadFile("/sys/block/" + d + "/stat")
	if f := strings.Fields(string(b)); len(f) > 6 {
		return f[6]
	}
	return "unknown"
}

// frozen fails unless nothing can be written to any disk, and nothing is.
func (l *lab) frozen(slots ...int) {
	l.Helper()
	before := map[int]string{}
	for _, i := range slots {
		before[i] = l.sectors(i)
	}
	for at, dev := range mounts() {
		if !strings.HasPrefix(dev, "/dev/nmd") {
			continue
		}
		if !readonly(at) {
			l.Logf("%s is frozen, not read-only", at)
			continue
		}
		if err := os.WriteFile(at+"/not-allowed", []byte("x"), 0o644); err == nil {
			l.Error("a file could be written to ", at)
		}
	}
	exitless("sync")
	for range 10 {
		_, err := l.e.Tick(Schedule{Every: "month", Day: 1, Correct: true})
		must(l.T, err)
		time.Sleep(300 * time.Millisecond)
	}
	for _, i := range slots {
		if now := l.sectors(i); now != before[i] {
			l.Errorf("%s was written to: %s sectors before, %s now", SlotName(i), before[i], now)
		}
	}
	for c := range builders {
		v := l.e.View()
		var no *Refused
		if _, err := l.e.Plan(c, Args{Slot: "disk 1", Disk: "NEWB", Erase: "NEWB", Correct: true}); Permit(c, v.State) == nil && !errors.As(err, &no) &&
			!slices.Contains([]Command{CmdRescan, CmdStart, CmdStartMaintenance, CmdStop, CmdDiskCheck, CmdDiskRestore, CmdAllowWrites}, c) {
			l.Errorf("%s could be planned: %v", c, err)
		}
	}
}

func exitless(name string, a ...string) { _ = tool(name, a...) }

// readable counts the known files of a disk that can be read and are right.
func (l *lab) readable(slot int, not ...string) (good, all int) {
	l.Helper()
	must(l.T, os.WriteFile("/proc/sys/vm/drop_caches", []byte("3"), 0))
	dir := fmt.Sprintf("/mnt/disk%d/", slot)
	for f, want := range l.files {
		if !strings.HasPrefix(f, dir) || slices.Contains(not, f) {
			continue
		}
		all++
		if b, err := os.ReadFile(f); err != nil {
			l.Logf("%s: %v", f, err)
		} else if sha256.Sum256(b) != want {
			l.Logf("%s is wrong", f)
		} else {
			good++
		}
	}
	return good, all
}

func (l *lab) intact(slot int, not ...string) {
	l.Helper()
	if good, all := l.readable(slot, not...); good != all || all == 0 {
		l.Errorf("only %d of %d files on disk %d are intact", good, all, slot)
	} else {
		l.Logf("INTACT disk %d: %d files", slot, all)
	}
}

// F4, row 1: one parity disk.
func (l *lab) secondFails() {
	l.Log("=== disk 1 is being rebuilt when disk 2 dies. A program keeps writing to disk 3")
	two := l.serial(2)
	l.pull(1)
	must(l.T, l.do(CmdDiskReplace, Args{Slot: "disk 1", Disk: "NEWA"}))
	l.write(1, "meanwhile")
	stop, done := make(chan bool), make(chan error, 1)
	go func() {
		f, err := os.Create("/mnt/disk3/log")
		for err == nil {
			select {
			case <-stop:
				done <- f.Close()
				return
			default:
			}
			_, err = f.WriteString("one more line\n")
			err = errors.Join(err, f.Sync())
			time.Sleep(20 * time.Millisecond)
		}
		done <- err
	}()
	l.at(30)
	l.host("dead %s", two)
	failed := time.Now()
	v := l.until("the rebuild is stopped", func(v View) bool { return v.Recovery != nil && v.Recovery.Kind == SecondDuringRebuild })
	l.Logf("STOPPED after %.1f s at %d errors of the rebuild, disk 2 had %d errors, driver bits %d", time.Since(failed).Seconds(), v.Status.SyncErrors, v.Status.Slot[2].NumErrors, v.Status.Slot[2].State)
	l.Log(told(v.Recovery))
	if v.Status.Syncing() || !slices.Equal(v.Recovery.Safe, []int{3}) || !slices.Equal(v.Recovery.Doubtful, []int{2}) {
		l.Errorf("%+v", v.Recovery)
	}
	time.Sleep(time.Second)
	l.frozen(0, 1, 3)
	l.intact(3)
	good, all := l.readable(1)
	l.Logf("of disk 1, which comes from parity, %d of %d files can be read", good, all)
	close(stop)

	l.Log("=== it was a cable")
	must(l.T, l.do(CmdStop, Args{}))
	l.Log("the program that was writing: ", <-done)
	if err := l.do(CmdAllowWrites, Args{}); err == nil {
		l.Error("writing was allowed although disk 2 can't be read")
	} else {
		l.Log(err)
	}
	l.host("good %s", two)
	must(l.T, l.do(CmdRescan, Args{}))
	must(l.T, l.do(CmdAllowWrites, Args{}))
	must(l.T, l.do(CmdStart, Args{}))
	l.is(Working)
	l.trusted()
	compare(l.T, l.files)
	l.parity()

	l.Log("=== a single bad block on disk 2, and then the original of disk 1 goes back in")
	must(l.T, l.do(CmdStop, Args{}))
	one := l.original(1) // NEWA is the original now
	l.pull(1)
	must(l.T, l.do(CmdDiskReplace, Args{Slot: "disk 1", Disk: "NEWB", Erase: "NEWB"}))
	l.write(1, "too-late")
	late := "/mnt/disk1/too-late-1"
	l.host("bad %s %d", two, 64+300<<11) // 300 MB into the data
	v = l.until("the bad block is found", func(v View) bool { return v.Recovery != nil && v.Recovery.Kind == SecondDuringRebuild })
	l.Logf("STOPPED at %d errors of the rebuild, disk 2 had %d errors, driver bits %d", v.Status.SyncErrors, v.Status.Slot[2].NumErrors, v.Status.Slot[2].State)
	l.frozen(0, 1, 2, 3)
	l.intact(3)
	must(l.T, l.do(CmdStop, Args{}))
	l.plugIn("NEWA")
	l.host("dead %s", two) // now it fails completely
	must(l.T, l.do(CmdDiskRestore, Args{Slot: "disk 1", Disk: "NEWA"}))
	v = l.e.View()
	l.Log(told(v.Recovery))
	for _, f := range v.Faults {
		l.Log("FAULT ", f.Text)
	}
	if !slices.ContainsFunc(v.Faults, func(f Fault) bool { return f.Slot == 1 && strings.Contains(f.Text, "out of date") }) || v.Status.Slot[2].State != active {
		l.Errorf("%+v", v.Faults)
	}
	l.intact(1, late)
	if _, err := os.Stat(late); err == nil {
		l.Error("a file that was written after the disk was taken out is there")
	}
	l.intact(3)
	ds, err := l.e.Disks()
	must(l.T, err)
	for _, d := range ds {
		l.Logf("disk %d: %q %q %v %s", d.Slot, d.Where, d.Kind, d.Emulated, d.Detail)
	}
	good, all = l.readable(2)
	l.Logf("of disk 2, worked out from parity that is out of date, %d of %d files are right", good, all)
	l.frozen(0, 1, 3)
	l.identical(one) // not even a journal was touched
	delete(l.files, late)

	l.Log("=== disk 2 is repaired while it's emulated, replaced, and parity is settled")
	must(l.T, l.do(CmdStop, Args{}))
	must(l.T, l.do(CmdAllowWrites, Args{}))
	must(l.T, l.do(CmdStartMaintenance, Args{}))
	l.fix(2)
	must(l.T, l.do(CmdStop, Args{}))
	must(l.T, l.do(CmdDiskReplace, Args{Slot: "disk 2", Disk: "NEWC"}))
	l.wait()
	must(l.T, l.e.followUp())
	v = l.e.View()
	if v.Rebuild.Verdict != Good || len(v.Faults) != 1 {
		l.Errorf("%+v %+v", v.Rebuild, v.Faults)
	}
	l.intact(1)
	l.intact(3)
	good, all = l.readable(2)
	l.Logf("after the repair and the rebuild, %d of %d files of disk 2 are right", good, all)
	must(l.T, l.do(CmdCheck, Args{Correct: true}))
	v = l.until("the check ends", func(v View) bool { return v.State == Started })
	l.Logf("the correcting check: %d differences", v.Status.SyncErrors)
	if v = l.until("the array is in order", func(v View) bool { return len(v.Faults) == 0 }); v.Recovery != nil {
		l.Error(told(v.Recovery))
	}
	l.parity()
	must(l.T, l.do(CmdStop, Args{}))
}

// The same, but the drive disappears from the computer, as when its plug is pulled.
func (l *lab) secondIsPulled() {
	two := l.serial(2)
	l.pull(1)
	must(l.T, l.do(CmdDiskReplace, Args{Slot: "disk 1", Disk: "NEWA"}))
	l.write(1, "meanwhile")
	l.at(30)
	d, err := drive(l.e.View().Status.Slot[2].MemberName)
	must(l.T, err)
	must(l.T, os.WriteFile("/sys/block/"+d+"/device/delete", []byte("1"), 0))
	v := l.until("the rebuild is stopped", func(v View) bool { return v.Recovery != nil && v.Recovery.Kind == SecondDuringRebuild })
	l.Logf("STOPPED at %d errors of the rebuild, disk 2 had %d errors, driver bits %d", v.Status.SyncErrors, v.Status.Slot[2].NumErrors, v.Status.Slot[2].State)
	l.frozen(0, 1, 3)
	l.intact(3)
	must(l.T, l.do(CmdStop, Args{}))
	must(l.T, l.do(CmdRescan, Args{}))
	l.is(Blocked) // the new disk isn't complete, and now disk 2 is missing as well
	v = l.e.View()
	l.Log(told(v.Recovery))
	l.plugIn(two)
	must(l.T, l.do(CmdRescan, Args{}))
	must(l.T, l.do(CmdAllowWrites, Args{}))
	must(l.T, l.do(CmdStart, Args{}))
	l.trusted()
	compare(l.T, l.files)
	l.parity()
	must(l.T, l.do(CmdStop, Args{}))
}

// fix checks a disk and goes through the repairs that are offered, in their order.
func (l *lab) fix(slot int) (used []string) {
	l.Helper()
	a := Args{Slot: SlotName(slot)}
	for range 4 {
		must(l.T, l.do(CmdDiskCheck, a))
		x, ok := l.e.Examined(slot)
		l.Logf("EXAM %v %s %q journal %v fixable %v: %s", ok, x.FS, x.Kind, x.Journal, x.Fixable, x.Text)
		if x.Kind == "" {
			return used
		}
		err := l.do(CmdDiskRepair, a)
		used = append(used, "repair")
		l.Log("REPAIR ", err)
		if err != nil && strings.Contains(err.Error(), "loses the last changes") {
			if l.e.View().State == Unsettled {
				must(l.T, l.do(CmdSettle, Args{}))
			}
			must(l.T, l.do(CmdDiskCheck, a))
			must(l.T, l.do(CmdDiskRepair, Args{Slot: a.Slot, Discard: true}))
			used = append(used, "discard")
		} else {
			must(l.T, err)
		}
	}
	l.Fatal("it doesn't get better")
	return nil
}

// F4, row 2: two parity disks, both routes. Nothing is mounted for writing, so the
// new disks can be compared bit for bit.
func (l *lab) bothFail() {
	l.Log("=== disk 2 dies early in the rebuild of disk 1: both are rebuilt together")
	one, two := l.original(1), l.original(2)
	dead := l.serial(2)
	l.pull(1)
	must(l.T, l.unmounted(Args{Slot: "disk 1", Disk: "NEWA"}))
	l.at(5)
	l.host("dead %s", dead)
	v := l.until("the driver gives up on disk 2", func(v View) bool { return v.Recovery != nil })
	l.Log(told(v.Recovery))
	if v.State != Working || v.Recovery.Kind != TwoCovered || v.Recovery.Options[0].Command != CmdStop || v.Status.Slot[2].State != active {
		l.Errorf("%s, bits %d", v.State, v.Status.Slot[2].State)
	}
	must(l.T, l.do(CmdStop, Args{}))
	must(l.T, l.unmounted(Args{Slot: "disk 2", Disk: "NEWB", Erase: "NEWB"}))
	if r := l.e.View().Rebuild; len(r.each()) != 2 || r.Slot != 1 || r.With.Slot != 2 {
		l.Errorf("%+v", r)
	}
	l.trusted()
	l.identical(one)
	l.identical(two)
	l.parity()
	l.used()

	l.Log("=== parity 2 dies late in the rebuild of disk 3: that is finished first")
	must(l.T, l.do(CmdStop, Args{}))
	three, q := l.original(3), l.original(29)
	dead = l.serial(29)
	l.pull(3)
	must(l.T, l.unmounted(Args{Slot: "disk 3", Disk: "NEWC"}))
	l.at(65)
	l.host("dead %s", dead)
	v = l.until("the driver gives up on parity 2", func(v View) bool { return v.Recovery != nil || v.State != Working })
	l.Log(told(v.Recovery))
	if v.State != Working || v.Recovery.Kind != TwoCovered || v.Recovery.Options[0].Command != "" {
		l.Errorf("%s, bits %d", v.State, v.Status.Slot[29].State)
	}
	l.wait()
	must(l.T, l.e.followUp())
	if v := l.e.View(); v.Rebuild.Verdict != Good || len(v.Faults) != 1 || v.Faults[0].Slot != 29 {
		l.Fatalf("%+v %+v", v.Rebuild, v.Faults)
	}
	l.identical(three)
	must(l.T, l.do(CmdStop, Args{}))
	must(l.T, l.unmounted(Args{Slot: "parity 2", Disk: "NEWQ"}))
	l.trusted()
	l.identical(q)
	l.parity()
	l.used()

	l.Log("=== disk 1 and parity 2 are both missing")
	must(l.T, l.do(CmdStop, Args{}))
	one, q = l.original(1), l.original(29)
	l.pull(1)
	l.pull(29)
	must(l.T, l.unmounted(Args{Slot: "disk 1", Disk: "NEWD"}))
	must(l.T, l.do(CmdStop, Args{}))
	must(l.T, l.unmounted(Args{Slot: "parity 2", Disk: "NEWE"}))
	if r := l.e.View().Rebuild; len(r.each()) != 2 {
		l.Errorf("%+v", r)
	}
	l.trusted()
	l.identical(one)
	l.identical(q)
	l.parity()
	l.used()
	must(l.T, l.do(CmdStop, Args{}))
}

// F4, row 3: two parity disks, and a third failure.
func (l *lab) thirdFails() {
	third := l.serial(3)
	l.pull(1)
	l.pull(2)
	must(l.T, l.do(CmdDiskReplace, Args{Slot: "disk 1", Disk: "NEWA"}))
	must(l.T, l.do(CmdStop, Args{}))
	must(l.T, l.do(CmdDiskReplace, Args{Slot: "disk 2", Disk: "NEWB", Erase: "NEWB"}))
	if r := l.e.View().Rebuild; len(r.each()) != 2 {
		l.Errorf("%+v", r)
	}
	l.at(20)
	l.host("dead %s", third)
	v := l.until("everything is stopped", func(v View) bool { return v.Recovery != nil && v.Recovery.Kind == BeyondParity })
	l.Logf("STOPPED at %d errors of the rebuild, disk 3 had %d errors, driver bits %d", v.Status.SyncErrors, v.Status.Slot[3].NumErrors, v.Status.Slot[3].State)
	l.Log(told(v.Recovery))
	if v.Status.Syncing() || len(v.Recovery.Safe) != 0 || !slices.Equal(v.Recovery.FromParity, []int{1, 2}) {
		l.Errorf("%+v", v.Recovery)
	}
	l.frozen(0, 1, 2, 29)
	file, err := l.e.g.File()
	must(l.T, err)
	if r, _ := filepath.Glob(l.y.Config + "/array/reports/*.txt"); len(r) != 1 {
		l.Error("no report was kept")
	} else {
		b, err := os.ReadFile(r[0])
		must(l.T, err)
		l.Logf("REPORT %d bytes\n%s", len(b), b[:min(len(b), 6000)])
	}
	for p, f := range l.y.held {
		f.Close()
		delete(l.y.held, p)
	}
	l.y.readonly = false // as in a daemon that has just started
	l.daemon()
	l.frozen(0, 1, 2, 29)
	must(l.T, l.do(CmdStop, Args{}))
	must(l.T, l.do(CmdStart, Args{}))
	l.is(Started)
	l.frozen(0, 1, 2, 29)
	now, err := l.e.g.File()
	must(l.T, err)
	a, _ := superblock.Parse(file)
	b, _ := superblock.Parse(now)
	if a.Disks != b.Disks {
		l.Errorf("the array's state wasn't kept: %+v %+v", a.Disks, b.Disks)
	}
	must(l.T, l.do(CmdStop, Args{}))

	l.Log("=== the third disk works again")
	l.host("good %s", third)
	must(l.T, l.do(CmdAllowWrites, Args{}))
	must(l.T, l.do(CmdStart, Args{}))
	l.trusted()
	compare(l.T, l.files)
	l.parity()
	must(l.T, l.do(CmdStop, Args{}))
}

// direct opens the array's device for a disk, past the cache.
func (l *lab) direct(slot int) *os.File {
	l.Helper()
	f, err := os.OpenFile(device(slot), os.O_RDWR|os.O_SYNC, 0)
	must(l.T, err)
	must(l.T, tool("blockdev", "--flushbufs", device(slot)))
	return f
}

// crash leaves a filesystem as a power cut would: it copies the mounted disk right
// after a program asked for its file to be stored, and puts that copy back later.
func (l *lab) crash(slot int, name string) {
	l.Helper()
	must(l.T, l.do(CmdStart, Args{}))
	must(l.T, tool("sync"))
	f, err := os.Create(fmt.Sprintf("/mnt/disk%d/%s", slot, name))
	must(l.T, err)
	_, err = f.WriteString(strings.Repeat("stored ", 20_000))
	must(l.T, errors.Join(err, f.Sync()))
	must(l.T, tool("dd", "if="+device(slot), "of=/run/w/image", "bs=1M", "iflag=direct"))
	f.Close()
	must(l.T, l.do(CmdStop, Args{}))
	must(l.T, l.do(CmdStartMaintenance, Args{}))
	must(l.T, tool("dd", "if=/run/w/image", "of="+device(slot), "bs=1M", "oflag=direct", "conv=fsync"))
	must(l.T, os.Remove("/run/w/image"))
	l.files[f.Name()] = sha256.Sum256([]byte(strings.Repeat("stored ", 20_000)))
}

// shows starts the array normally and returns what is said about a disk.
func (l *lab) shows(slot int) DiskInfo {
	l.Helper()
	must(l.T, l.do(CmdStart, Args{}))
	defer func() { must(l.T, l.do(CmdStop, Args{})) }()
	ds, err := l.e.Disks()
	must(l.T, err)
	i := slices.IndexFunc(ds, func(d DiskInfo) bool { return d.Slot == slot })
	l.Logf("SHOWN disk %d: where %q, kind %q, emulated %v: %s", slot, ds[i].Where, ds[i].Kind, ds[i].Emulated, ds[i].Detail)
	return ds[i]
}

// mended checks everything after a repair: the files, and that parity followed.
func (l *lab) mended(slot int, want, got []string) {
	l.Helper()
	if !slices.Equal(want, got) {
		l.Errorf("repaired by %q, not %q", got, want)
	}
	must(l.T, l.do(CmdStop, Args{}))
	must(l.T, l.do(CmdStart, Args{}))
	l.is(Started)
	l.intact(slot)
	l.parity()
	must(l.T, l.do(CmdStop, Args{}))
}

// F5 with XFS.
func (l *lab) xfsDamage() {
	l.Log("=== the first block of disk 2 is gone")
	must(l.T, l.do(CmdStartMaintenance, Args{}))
	f := l.direct(2)
	_, err := f.WriteAt(bytes.Repeat([]byte("rubbish "), 512), 0)
	must(l.T, errors.Join(err, f.Close()))
	must(l.T, l.do(CmdStop, Args{}))
	if d := l.shows(2); d.Where != "" || d.Kind != Unrecognised || d.Emulated || !strings.Contains(d.Detail, "don't format it") {
		l.Errorf("%+v", d)
	}
	must(l.T, l.do(CmdStartMaintenance, Args{}))
	l.mended(2, []string{"repair"}, l.fix(2))

	l.Log("=== disk 2 wasn't closed properly")
	l.crash(2, "before-the-cut")
	l.mended(2, []string{"repair"}, l.fix(2))

	l.Log("=== and now its journal is damaged too")
	l.crash(2, "before-the-second-cut")
	out, _, err := run(exec.Command("xfs_db", "-r", "-c", "sb 0", "-c", "p logstart logblocks agblocks agblklog", device(2)))
	must(l.T, err)
	var start, blocks, ag, shift int64
	for _, x := range strings.Split(out, "\n") {
		fmt.Sscanf(x, "logstart = %d", &start)
		fmt.Sscanf(x, "logblocks = %d", &blocks)
		fmt.Sscanf(x, "agblocks = %d", &ag)
		fmt.Sscanf(x, "agblklog = %d", &shift)
	}
	at := ((start>>shift)*ag + start&(1<<shift-1)) * 4096
	l.Logf("the journal is at %d, %d blocks", at, blocks)
	f = l.direct(2)
	b := make([]byte, blocks*4096)
	_, err = f.ReadAt(b, at)
	must(l.T, err)
	hit := 0
	for i := 0; i < len(b); i += 512 { // spoil what is in each record, but leave its header
		if be32(b[i:]) == 0xfeedbabe && i+1024 < len(b) {
			copy(b[i+512+64:], bytes.Repeat([]byte{0xee}, 200))
			hit++
		}
	}
	_, err = f.WriteAt(b, at)
	must(l.T, errors.Join(err, f.Close()))
	l.Logf("%d records spoiled", hit)
	must(l.T, l.do(CmdStop, Args{}))
	if d := l.shows(2); d.Where != "" || d.Kind != DamagedFiles {
		l.Errorf("%+v", d)
	}
	delete(l.files, "/mnt/disk2/before-the-second-cut") // it was only in the journal
	must(l.T, l.do(CmdStartMaintenance, Args{}))
	l.mended(2, []string{"repair", "discard"}, l.fix(2))

	l.Log("=== the same on a disk that is emulated: repaired first, then rebuilt")
	must(l.T, l.do(CmdStartMaintenance, Args{}))
	f = l.direct(1)
	_, err = f.WriteAt(bytes.Repeat([]byte("rubbish "), 512), 0)
	must(l.T, errors.Join(err, f.Close()))
	must(l.T, l.do(CmdStop, Args{}))
	l.pull(1)
	a := Args{Slot: "disk 1", Disk: "NEWA"}
	if err := l.do(CmdDiskReplace, a); err == nil || !strings.Contains(err.Error(), "would copy that fault") {
		l.Error(err)
	}
	if d := l.shows(1); d.Where != "" || !d.Emulated || !strings.Contains(d.Detail, "its contents come from parity") {
		l.Errorf("%+v", d)
	}
	must(l.T, l.do(CmdStartMaintenance, Args{}))
	if u := l.fix(1); !slices.Equal(u, []string{"repair"}) {
		l.Error(u)
	}
	must(l.T, l.do(CmdStop, Args{}))
	must(l.T, l.do(CmdDiskReplace, a))
	l.trusted()
	l.intact(1)
	l.parity()
	must(l.T, l.do(CmdStop, Args{}))
}

func be32(b []byte) uint32 {
	return uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
}

// F5 with Btrfs.
func (l *lab) btrfsDamage() {
	l.Log("=== the header of disk 2 is damaged")
	must(l.T, l.do(CmdStartMaintenance, Args{}))
	f := l.direct(2)
	_, err := f.WriteAt(bytes.Repeat([]byte("rubbish "), 64), 64<<10+512)
	must(l.T, errors.Join(err, f.Close()))
	must(l.T, l.do(CmdStop, Args{}))
	if d := l.shows(2); d.Where != "" || d.Kind != DamagedFiles {
		l.Errorf("%+v", d)
	}
	must(l.T, l.do(CmdStartMaintenance, Args{}))
	l.mended(2, []string{"repair"}, l.fix(2))

	l.Log("=== it wasn't closed properly")
	l.crash(2, "before-the-cut")
	l.mended(2, []string{"repair"}, l.fix(2))

	l.Log("=== and its journal is damaged")
	l.crash(2, "before-the-second-cut")
	f = l.direct(2)
	head := make([]byte, 4096)
	_, err = f.ReadAt(head, 64<<10)
	must(l.T, err)
	root, hit := head[0x60:0x68], 0
	b := make([]byte, 16<<10)
	for at := int64(0); ; at += int64(len(b)) { // every copy of the journal's first block
		if _, err := f.ReadAt(b, at); err != nil {
			break
		}
		if bytes.Equal(b[48:56], root) && !bytes.Equal(root, make([]byte, 8)) {
			_, err := f.WriteAt(bytes.Repeat([]byte{0xee}, 4096), at+4096)
			must(l.T, err)
			hit++
		}
	}
	must(l.T, f.Close())
	l.Logf("%d copies of the journal spoiled", hit)
	must(l.T, l.do(CmdStop, Args{}))
	if d := l.shows(2); d.Where != "" || d.Kind != DamagedFiles {
		l.Errorf("%+v", d)
	}
	delete(l.files, "/mnt/disk2/before-the-second-cut")
	must(l.T, l.do(CmdStartMaintenance, Args{}))
	l.mended(2, []string{"repair", "discard"}, l.fix(2))
}

// F5: an encrypted disk isn't a damaged one.
func (l *lab) encrypted() {
	must(l.T, l.do(CmdStart, Args{}))
	ds, err := l.e.Disks()
	must(l.T, err)
	slot := -1
	for _, d := range ds {
		l.Logf("SHOWN disk %d: where %q, kind %q, emulated %v: %s", d.Slot, d.Where, d.Kind, d.Emulated, d.Detail)
		if d.Kind == Encrypted {
			slot = d.Slot
		}
	}
	if slot < 0 {
		l.Fatal("no disk is shown as encrypted")
	}
	must(l.T, l.do(CmdStop, Args{}))
	must(l.T, l.do(CmdStartMaintenance, Args{}))
	before := l.sectors(slot)
	a := Args{Slot: SlotName(slot)}
	must(l.T, l.do(CmdDiskCheck, a))
	for _, discard := range []bool{false, true} {
		a.Discard = discard
		var no *Refused
		if _, err := l.e.Plan(CmdDiskRepair, a); !errors.As(err, &no) || !strings.Contains(no.Reason, "needs its key") {
			l.Error(err)
		} else {
			l.Log(err)
		}
	}
	if l.sectors(slot) != before {
		l.Error("the disk was written to")
	}
	must(l.T, l.do(CmdStop, Args{}))
}
