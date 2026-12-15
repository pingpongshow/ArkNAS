package array

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestRealReplace replaces disks of a real array, with the real driver. It erases
// drives, so it runs only in a test machine, which test/os/replace.py sets up.
func TestRealReplace(t *testing.T) {
	from, what := os.Getenv("ARKNAS_REAL_ARRAY"), os.Getenv("ARKNAS_REPLACE")
	run := map[string]func(*lab){"one": (*lab).oneParity, "two": (*lab).twoParities, "btrfs": (*lab).btrfs, "add": (*lab).adding, "layout": (*lab).layouts, "layout2": (*lab).layouts, "luks2": (*lab).sealedDisks, "luks1": (*lab).sealedDisks}[what]
	if from == "" || run == nil {
		t.Skip("needs a test machine")
	}
	l := &lab{T: t, dir: t.TempDir(), files: map[string][32]byte{}}
	l.y = &System{Config: l.dir + "/config", Run: l.dir + "/run", Mnt: "/mnt", Persist: func() error { return nil }}
	l.daemon()
	must(t, l.do(CmdImport, Args{From: from}))
	must(t, l.do(CmdStart, Args{}))
	ds, err := l.e.Disks()
	must(t, err)
	for _, d := range ds {
		if d.Vault {
			continue
		}
		if d.Where == "" {
			t.Fatalf("disk %d isn't mounted: %s", d.Slot, d.Detail)
		}
		l.files[d.Where+"/data.bin"] = sumFile(t, d.Where+"/data.bin")
		l.write(d.Slot, "first")
	}
	must(t, l.do(CmdStop, Args{}))
	run(l)
	l.is(Stopped)
	locked(t, true)
	zeros(t, "everything")
}

type lab struct {
	*testing.T
	dir     string
	y       *System
	e       *Engine
	files   map[string][32]byte
	journal *os.File
}

// daemon starts the daemon, or starts it again without disturbing the array.
func (l *lab) daemon() {
	l.Helper()
	if l.journal == nil {
		f, err := os.OpenFile(l.dir+"/journal", os.O_RDWR|os.O_CREATE, 0o600)
		must(l.T, err)
		must(l.T, f.Truncate(JournalSize))
		l.journal = f
	}
	j, err := OpenJournal(l.journal)
	must(l.T, err)
	l.e = NewEngine(NewGuard(l.y), j, l.y)
	must(l.T, l.e.Boot())
}

func (l *lab) is(s State) {
	l.Helper()
	if v := l.e.View(); v.State != s {
		l.Fatalf("the array is %s, not %s (%v)", v.State, s, v.Err)
	}
}

func (l *lab) do(c Command, a Args) error {
	l.Helper()
	p, err := l.e.Plan(c, a)
	if err != nil {
		return err
	}
	l.Logf("%s %+v: %q\n  erases %q\n  risks %q", c, a, p.Steps, p.Erases, p.Risks)
	return l.e.Confirm(p.Token)
}

// unmounted replaces a disk but leaves out mounting the disks, because that
// writes a little to every filesystem. Only then can the new disk be identical to
// the old one, bit for bit.
func (l *lab) unmounted(a Args) error {
	l.Helper()
	p, err := l.e.Plan(CmdDiskReplace, a)
	if err != nil {
		return err
	}
	l.Logf("%+v: %q\n  erases %q\n  risks %q", a, p.Steps, p.Erases, p.Risks)
	for i := range l.e.plans[p.Token].steps {
		if s := &l.e.plans[p.Token].steps[i]; s.text == "Mount the disks" {
			s.do = func() error { l.y.forget(); return nil }
		}
	}
	return l.e.Confirm(p.Token)
}

func (l *lab) write(slot int, name string) {
	l.Helper()
	f := fmt.Sprintf("/mnt/disk%d/%s-%d", slot, name, slot)
	must(l.T, os.WriteFile(f, []byte(strings.Repeat(name+" ArkNAS ", 100_000+slot)), 0o644))
	must(l.T, tool("sync"))
	l.files[f] = sumFile(l.T, f)
}

// wait lets a rebuild or check end, like the daemon's clock would.
func (l *lab) wait() {
	l.Helper()
	for end := time.Now().Add(10 * time.Minute); l.e.View().State == Working; time.Sleep(100 * time.Millisecond) {
		must(l.T, l.e.followUp())
		if time.Now().After(end) {
			l.Fatal("it doesn't end")
		}
	}
}

// trusted fails unless the last rebuild counts as good and nothing is wrong.
func (l *lab) trusted() {
	l.Helper()
	l.wait()
	must(l.T, l.e.followUp())
	v := l.e.View()
	if v.Rebuild == nil || v.Rebuild.Verdict != Good || len(v.Faults) != 0 {
		l.Fatalf("the rebuild doesn't count: %+v %+v", v.Rebuild, v.Faults)
	}
	d := v.Status.Slot[v.Rebuild.Slot]
	l.Logf("rebuilt %s: %d KB, %d KB written, exit %d, errors %d", SlotName(v.Rebuild.Slot), d.SizeKB, (d.Writes-v.Rebuild.Writes)*4, v.Status.SyncExit, v.Status.SyncErrors)
}

// parity compares everything with parity, on the disks themselves.
func (l *lab) parity() {
	l.Helper()
	must(l.T, exec.Command("sh", "-c", "sync; echo 3 > /proc/sys/vm/drop_caches").Run())
	must(l.T, l.do(CmdCheck, Args{}))
	l.wait()
	if s := l.e.View().Status; s.SyncErrors != 0 || s.SyncExit != 0 {
		l.Errorf("parity: %d errors, exit %d", s.SyncErrors, s.SyncExit)
	}
}

// sum reads part of a slot's disk directly, past the driver.
func (l *lab) sum(slot int, fromKB, kb uint64) [32]byte {
	l.Helper()
	p := l.e.View().Status.Slot[slot].MemberName
	d, err := drive(p)
	must(l.T, err)
	must(l.T, errors.Join(tool("blockdev", "--flushbufs", "/dev/"+p), tool("blockdev", "--flushbufs", "/dev/"+d)))
	f, err := os.Open("/dev/" + p)
	must(l.T, err)
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, io.NewSectionReader(f, int64(fromKB)<<10, int64(kb)<<10))
	must(l.T, err)
	if n != int64(kb)<<10 {
		l.Fatal("the disk is too short: ", n)
	}
	return [32]byte(h.Sum(nil))
}

type original struct {
	slot int
	kb   uint64
	sum  [32]byte
}

func (l *lab) original(slot int) original {
	l.Helper()
	kb := l.e.View().Status.Slot[slot].SizeKB
	return original{slot, kb, l.sum(slot, 0, kb)}
}

// identical compares with the hash taken before the old disk was pulled out. A
// larger disk must have nothing but zeros behind that.
func (l *lab) identical(o original) {
	l.Helper()
	now := l.e.View().Status.Slot[o.slot].SizeKB
	if l.sum(o.slot, 0, o.kb) != o.sum {
		l.Fatalf("%s isn't identical to the original", SlotName(o.slot))
	}
	if now > o.kb {
		h := sha256.New()
		io.CopyN(h, zero{}, int64(now-o.kb)<<10)
		if l.sum(o.slot, o.kb, now-o.kb) != [32]byte(h.Sum(nil)) {
			l.Fatalf("the added space on %s isn't empty", SlotName(o.slot))
		}
	}
	l.Logf("IDENTICAL %s: %d KB, sha256 %x, and %d KB of zeros behind it", SlotName(o.slot), o.kb, o.sum[:8], now-o.kb)
}

type zero struct{}

func (zero) Read(p []byte) (int, error) { clear(p); return len(p), nil }

// pull takes a slot's drive out while the computer runs.
func (l *lab) pull(slot int) {
	l.Helper()
	d, err := drive(l.e.View().Status.Slot[slot].MemberName)
	must(l.T, err)
	must(l.T, os.WriteFile("/sys/block/"+d+"/device/delete", []byte("1"), 0))
	must(l.T, l.do(CmdRescan, Args{}))
	l.is(Changed)
}

// plugIn makes Linux look for drives again.
func (l *lab) plugIn(serial string) *Candidate {
	l.Helper()
	m, _ := filepath.Glob("/sys/class/scsi_host/host*/scan")
	for _, f := range m {
		os.WriteFile(f, []byte("- - -"), 0)
	}
	for i := 0; i < 100; i++ {
		if c, err := l.y.Find(serial); err == nil {
			must(l.T, tool("udevadm", "settle"))
			return c
		}
		time.Sleep(100 * time.Millisecond)
	}
	l.Fatal("the drive doesn't come back")
	return nil
}

func (l *lab) refused(why string, a Args) {
	l.Helper()
	var no *Refused
	if _, err := l.e.Plan(CmdDiskReplace, a); !errors.As(err, &no) || !strings.Contains(no.Reason, why) {
		l.Errorf("should refuse because of %q: %v", why, err)
	} else {
		l.Log(err)
	}
}

// partitioned checks the new partition with other programs than ours.
func (l *lab) partitioned(slot int, kind string) {
	l.Helper()
	d, err := drive(l.e.View().Status.Slot[slot].MemberName)
	must(l.T, err)
	out, err := exec.Command("sfdisk", "-d", "/dev/"+d).CombinedOutput()
	must(l.T, err)
	text := strings.ReplaceAll(string(out), " ", "")
	if !strings.Contains(text, "label:"+kind) || strings.Count(text, "start=") != 1 || !strings.Contains(text, "start=64,") {
		l.Errorf("unexpected partitions: %s", out)
	}
	if kind == "gpt" {
		if out, err := exec.Command("sgdisk", "-v", "/dev/"+d).CombinedOutput(); err != nil || !strings.Contains(string(out), "No problems found") {
			l.Errorf("sgdisk: %v %s", err, out)
		}
	}
	l.Logf("%s", strings.TrimSpace(string(out)))
}

// used stops the array, starts it the normal way and reads every file.
func (l *lab) used() {
	l.Helper()
	must(l.T, l.do(CmdStop, Args{}))
	l.is(Stopped)
	must(l.T, l.do(CmdStart, Args{}))
	l.is(Started)
	must(l.T, l.e.followUp())
	compare(l.T, l.files)
}

func (l *lab) closed() {
	l.Helper()
	if r := l.e.View().Rebuild; !r.Closed || r.Files != "" {
		l.Errorf("the files weren't checked: %+v", r)
	}
}

func size(t *testing.T, dir string) uint64 {
	t.Helper()
	n, err := blocks(dir)
	must(t, err)
	return n
}

// One parity disk: a pulled disk, a working disk in use and interrupted, the same
// disk again, and a block that can't be read.
func (l *lab) oneParity() {
	l.Log("=== disk 1 is pulled out and replaced")
	o := l.original(1)
	l.pull(1)
	must(l.T, l.unmounted(Args{Slot: "disk 1", Disk: "NEWA"}))
	if f := l.e.View().Faults; len(f) != 1 || !f[0].FromParity || f[0].Slot != 1 {
		l.Errorf("%+v", f)
	}
	l.trusted()
	l.identical(o)
	l.partitioned(1, "dos")
	l.closed() // xfs_repair found nothing wrong
	l.parity()
	l.used()

	l.Log("=== disk 2 is replaced while it's in use, and the rebuild is stopped")
	must(l.T, l.do(CmdStop, Args{}))
	l.refused("isn't empty", Args{Slot: "disk 2", Disk: "NEWB"})
	must(l.T, l.do(CmdDiskReplace, Args{Slot: "disk 2", Disk: "NEWB", Erase: "NEWB"}))
	l.is(Working)
	l.write(2, "meanwhile")
	compare(l.T, l.files)
	must(l.T, l.do(CmdStop, Args{}))
	if v := l.e.View(); v.State != Stopped || len(v.Faults) != 1 {
		l.Fatalf("%s %+v", v.State, v.Faults)
	}
	if n := l.e.View().Status; n.SyncExit == 0 {
		l.Error("the rebuild was over before it could be stopped")
	}
	must(l.T, l.do(CmdStart, Args{})) // and this begins it again
	l.is(Working)
	if r := l.e.View().Rebuild; r.Verdict != Running || r.Old == r.ID || r.Old == "" {
		l.Errorf("%+v", r)
	}
	l.write(2, "again")
	for p, f := range l.y.held { // what the kernel does with the claims of a program that ends
		f.Close()
		delete(l.y.held, p)
	}
	l.daemon() // the daemon restarts, and the rebuild goes on
	l.is(Working)
	must(l.T, l.do(CmdCancel, Args{}))
	l.is(Started)
	if r := l.e.View().Rebuild; l.e.followUp() != nil || l.e.View().Rebuild.Verdict != Unfinished {
		l.Errorf("%+v", r)
	}
	must(l.T, l.do(CmdDiskRebuild, Args{}))
	l.trusted()
	l.closed() // checked while mounted
	l.write(2, "afterwards")
	compare(l.T, l.files)
	l.parity()

	l.Log("=== the same disk after its cable was loose")
	must(l.T, l.do(CmdStop, Args{}))
	o = l.original(1)
	l.pull(1)
	must(l.T, l.do(CmdStartMaintenance, Args{})) // nothing is written
	must(l.T, l.do(CmdStop, Args{}))
	c := l.plugIn("NEWA")
	l.spoil(c.Name) // so that only a real rebuild can make it right
	l.refused("isn't empty", Args{Slot: "disk 1", Disk: "NEWA"})
	must(l.T, l.unmounted(Args{Slot: "disk 1", Disk: "NEWA", Erase: "NEWA"}))
	l.trusted()
	l.identical(o)
	l.partitioned(1, "dos")
	l.parity()
	l.used()

	l.Log("=== a block that can't be read during the rebuild")
	must(l.T, l.do(CmdStop, Args{}))
	o = l.original(2)
	a := Args{Slot: "disk 2", Disk: "NEWA2", Erase: "NEWA2"}
	must(l.T, l.unmounted(a))
	must(l.T, l.y.Command("set rderror 1"))
	l.wait()
	must(l.T, l.e.followUp())
	v := l.e.View()
	l.Logf("the driver: exit %d, %d errors, state %d; we: %+v", v.Status.SyncExit, v.Status.SyncErrors, v.Status.Slot[2].State, v.Rebuild)
	if v.Rebuild.Verdict != Doubtful || len(v.Faults) != 1 {
		l.Errorf("trusted: %+v", v.Faults)
	}
	if _, err := l.e.Plan(CmdCheck, Args{Correct: true}); err == nil {
		l.Error("parity could have been overwritten")
	}
	must(l.T, l.do(CmdStop, Args{}))
	must(l.T, l.unmounted(a))
	l.trusted()
	l.identical(o)
	l.parity()
	l.used()
	must(l.T, l.do(CmdStop, Args{}))
}

// spoil writes rubbish all over a drive that isn't in the array at the moment,
// but leaves its partition table.
func (l *lab) spoil(name string) {
	l.Helper()
	must(l.T, tool("blockdev", "--setrw", "/dev/"+name))
	f, err := os.OpenFile("/dev/"+name, os.O_RDWR, 0)
	must(l.T, err)
	defer f.Close()
	for at := int64(2 << 20); at < 300<<20; at += 10 << 20 {
		_, err := f.WriteAt([]byte(strings.Repeat("rubbish ", 1000)), at)
		must(l.T, err)
	}
	must(l.T, f.Sync())
	must(l.T, tool("blockdev", "--flushbufs", "/dev/"+name))
	must(l.T, tool("blockdev", "--setro", "/dev/"+name))
}

// Two parity disks: a larger disk, both parity disks, and a disk that the driver
// itself gave up on.
func (l *lab) twoParities() {
	l.Log("=== disk 3 is replaced with a larger one")
	o := l.original(3)
	l.pull(3)
	l.refused("larger than the smallest parity disk", Args{Slot: "disk 3", Disk: "NEWX"})
	l.refused("too small", Args{Slot: "disk 3", Disk: "NEWS"})
	must(l.T, l.unmounted(Args{Slot: "disk 3", Disk: "NEWL"}))
	l.wait() // without the files yet: the filesystem can only grow while it's mounted
	l.identical(o)
	l.partitioned(3, "gpt") // MBR would have been larger than parity
	l.parity()
	must(l.T, l.do(CmdStop, Args{}))
	must(l.T, l.do(CmdStart, Args{}))
	before := size(l.T, "/mnt/disk3")
	l.trusted()
	l.closed()
	after := size(l.T, "/mnt/disk3")
	l.Logf("the filesystem grew from %d to %d bytes", before, after)
	if after < before+80<<20 {
		l.Error("the filesystem wasn't enlarged")
	}
	l.write(3, "grown")
	compare(l.T, l.files)
	l.parity()

	l.Log("=== the first parity disk is replaced, although it works, and then the second")
	must(l.T, l.do(CmdStop, Args{}))
	o = l.original(0)
	must(l.T, l.unmounted(Args{Slot: "parity", Disk: "NEWP"}))
	l.trusted()
	l.identical(o)
	l.partitioned(0, "dos")
	must(l.T, l.do(CmdStop, Args{}))
	o = l.original(29)
	l.pull(29)
	must(l.T, l.unmounted(Args{Slot: "parity 2", Disk: "NEWQ"}))
	l.trusted()
	l.identical(o)
	l.parity()
	l.used()

	l.Log("=== emptying the driver's cache while the disks are busy")
	stop, done := make(chan bool), make(chan error, 3)
	for _, slot := range []int{1, 2, 3} {
		go func() {
			b, f := []byte(strings.Repeat("busy ", 100_000)), fmt.Sprintf("/mnt/disk%d/busy", slot)
			for {
				select {
				case <-stop:
					done <- os.Remove(f)
					return
				default:
				}
				if err := errors.Join(os.WriteFile(f, b, 0o644), tool("sync", f)); err != nil {
					done <- err
					return
				}
			}
		}()
	}
	for range 500 {
		must(l.T, l.e.g.emptyCache())
	}
	close(stop)
	for range 3 {
		must(l.T, <-done)
	}
	compare(l.T, l.files)
	l.parity()

	l.Log("=== a write to disk 2 fails")
	old := l.e.View().Status.Slot[2].ID
	must(l.T, l.y.Command("set wrerror 2"))
	l.write(2, "failing")
	v := l.e.View()
	if len(v.Faults) != 1 || v.Faults[0].Slot != 2 || v.Faults[0].ID != old || !v.Faults[0].FromParity {
		l.Fatalf("the failed disk isn't shown: %+v", v.Faults)
	}
	l.Log(v.Faults[0].Text)
	l.write(2, "without-the-disk")
	compare(l.T, l.files)
	must(l.T, l.do(CmdStop, Args{}))
	serial := old[strings.LastIndexByte(old, '_')+1:]
	must(l.T, l.do(CmdDiskReplace, Args{Slot: "disk 2", Disk: serial, Erase: serial}))
	l.trusted()
	l.closed()
	compare(l.T, l.files)
	l.parity()
	must(l.T, l.do(CmdStop, Args{}))
}

// Btrfs: a larger disk, with an interruption by a stop.
func (l *lab) btrfs() {
	o := l.original(2)
	l.pull(2)
	must(l.T, l.unmounted(Args{Slot: "disk 2", Disk: "NEWB"}))
	l.is(Working)
	must(l.T, l.do(CmdStop, Args{}))
	if v := l.e.View(); v.Rebuild.Verdict != Running && v.Rebuild.Verdict != Unfinished || v.Status.SyncExit == 0 {
		l.Errorf("%+v, exit %d", v.Rebuild, v.Status.SyncExit)
	}
	must(l.T, l.do(CmdStartMaintenance, Args{}))
	l.is(Working)
	l.wait()
	l.identical(o)
	must(l.T, l.do(CmdStop, Args{}))
	must(l.T, l.do(CmdStart, Args{}))
	before := size(l.T, "/mnt/disk2")
	l.trusted()
	l.closed()
	if after := size(l.T, "/mnt/disk2"); after < before+20<<20 {
		l.Errorf("the filesystem wasn't enlarged: %d, %d", before, after)
	}
	l.write(2, "grown")
	compare(l.T, l.files)
	l.parity()
	links, _ := filepath.Glob("/sys/fs/btrfs/*/devices/*")
	for _, x := range links {
		if !strings.HasPrefix(filepath.Base(x), "nmd") {
			l.Error("Btrfs uses a disk directly, past the driver: ", x)
		}
	}
	l.Log("=== and a working Btrfs disk, in use")
	must(l.T, l.do(CmdStop, Args{}))
	must(l.T, l.do(CmdDiskReplace, Args{Slot: "disk 1", Disk: "NEWC"}))
	l.write(1, "meanwhile")
	l.trusted()
	l.closed()
	compare(l.T, l.files)
	l.parity()
	must(l.T, l.do(CmdStop, Args{}))
}
