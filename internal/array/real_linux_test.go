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
	"syscall"
	"testing"
	"time"

	"arrayinspect/internal"
	"arrayinspect/internal/disk"
	"arrayinspect/internal/driver"
	"arrayinspect/internal/report"
)

// TestRealArray takes over the array whose drives are connected, as an owner
// would. It writes to the drives, so it runs only in a test machine:
// ARKNAS_REAL_ARRAY is the folder with the copy of the Unraid settings.
func TestRealArray(t *testing.T) {
	from := os.Getenv("ARKNAS_REAL_ARRAY")
	if from == "" {
		t.Skip("needs a test machine")
	}
	want := os.Getenv("ARKNAS_WANT") // ready, warnings or not-ready
	dir := t.TempDir()
	if _, err := os.Stat("/proc/nmdstat"); err == nil {
		t.Fatal("the array driver is already in use")
	}
	saves := 0
	y := &System{Config: dir + "/config", Run: dir + "/run", Mnt: "/mnt", Persist: func() error {
		saves++
		return tool("/run/arknas-system", "settings", "save")
	}}
	fresh := func() *Engine {
		f, err := os.OpenFile(dir+"/journal", os.O_RDWR|os.O_CREATE, 0o600)
		must(t, err)
		t.Cleanup(func() { f.Close() })
		must(t, f.Truncate(JournalSize))
		j, err := OpenJournal(f)
		must(t, err)
		e := NewEngine(NewGuard(y), j, y)
		must(t, e.Boot())
		return e
	}
	e := fresh()
	is := func(s State) {
		t.Helper()
		if v := e.View(); v.State != s {
			t.Fatalf("the array is %s, not %s (%v)", v.State, s, v.Err)
		}
	}
	do := func(c Command, a Args) error {
		p, err := e.Plan(c, a)
		if err != nil {
			return err
		}
		t.Logf("%s: %q, risks %q", c, p.Steps, p.Risks)
		return e.Confirm(p.Token)
	}
	is(Empty)
	before := contents(t)

	err := do(CmdImport, Args{From: from})
	if want == "not-ready" {
		var no *Refused
		if !errors.As(err, &no) || !strings.Contains(err.Error(), "ReiserFS") {
			t.Fatal("not refused for the right reason: ", err)
		}
		t.Log(err)
		is(Empty)
		same(t, before, contents(t))
		locked(t, true)
		return
	}
	must(t, err)
	is(Stopped)
	locked(t, true)

	must(t, do(CmdStartMaintenance, Args{}))
	is(Maintenance)
	must(t, do(CmdStop, Args{}))
	is(Stopped)
	locked(t, true)
	same(t, before, contents(t)) // not one byte was written so far

	must(t, do(CmdStart, Args{}))
	is(Started)
	ds, err := e.Disks()
	must(t, err)
	files, mounted := map[string][32]byte{}, 0
	for _, d := range ds {
		t.Logf("%+v", d)
		if d.FS == "luks" {
			if d.Where != "" || d.Detail == "" {
				t.Error("an encrypted disk isn't reported as locked")
			}
			continue
		}
		if d.Where == "" {
			t.Errorf("disk %d isn't mounted: %s", d.Slot, d.Detail)
			continue
		}
		mounted++
		zeros(t, "mounting")
		files[d.Where+"/data.bin"] = sumFile(t, d.Where+"/data.bin")
		extra := fmt.Sprintf("%s/new-%d", d.Where, d.Slot)
		must(t, os.WriteFile(extra, []byte(strings.Repeat("ArkNAS ", 100_000+d.Slot)), 0o644))
		files[extra] = sumFile(t, extra)
		must(t, tool("sync"))
		zeros(t, "writing")
	}
	if len(ds) == 0 || mounted == 0 && want == "ready" {
		t.Fatal("nothing is mounted")
	}
	// Btrfs finds disks by their ID, and the raw disk has the same one.
	links, _ := filepath.Glob("/sys/fs/btrfs/*/devices/*")
	for _, l := range links {
		if !strings.HasPrefix(filepath.Base(l), "nmd") {
			t.Error("Btrfs uses a disk directly, past the driver: ", l)
		}
	}
	s := e.View().Status
	for i, d := range s.Slot {
		if d.MemberKB == 0 {
			continue
		}
		// EBUSY comes before the contents are looked at, so this works for any disk.
		if err := syscall.Mount("/dev/"+d.MemberName, dir, "xfs", syscall.MS_RDONLY, "norecovery"); !errors.Is(err, syscall.EBUSY) {
			if err == nil {
				syscall.Unmount(dir, 0)
			}
			t.Errorf("the raw disk of %s isn't protected from being mounted: %v", SlotName(i), err)
		}
	}

	// The daemon stops and starts again. The array must not notice.
	y.Lock() // what the kernel does with our claims, except that the disks stay writable
	must(t, y.Unlock(given(s)))
	e = fresh()
	is(Started)

	if mounted > 0 {
		var one string
		for f := range files {
			one = f
		}
		f, err := os.Open(one)
		must(t, err)
		err = do(CmdStop, Args{})
		if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("process %d", os.Getpid())) {
			t.Fatal("stopped, or didn't say who is in the way: ", err)
		}
		t.Log(err)
		is(Started)
		f.Close()
		compare(t, files) // everything is mounted again
	}

	if s.Slot[driver.SlotP].SizeKB+s.Slot[driver.SlotQ].SizeKB > 0 {
		must(t, do(CmdCheck, Args{}))
		must(t, finishCheck(e))
		if v := e.View(); v.Status.SyncErrors != 0 || v.Status.SyncExit != 0 {
			t.Errorf("the parity check found %d errors, exit %d", v.Status.SyncErrors, v.Status.SyncExit)
		}
	}
	zeros(t, "the parity check")
	is(Started)
	must(t, do(CmdStop, Args{}))
	is(Stopped)
	locked(t, true)
	if m := mounts(); len(m) > 0 {
		for at := range m {
			if strings.HasPrefix(at, "/mnt/disk") && !strings.HasPrefix(at, "/mnt/disks") { // that one is for drives of guests
				t.Error("still mounted: ", at)
			}
		}
	}

	// The inspector, which shares no code with the driver, must still agree.
	must(t, exec.Command("sh", "-c", "echo 3 > /proc/sys/vm/drop_caches").Run())
	copyDir := t.TempDir()
	must(t, os.CopyFS(copyDir, os.DirFS(from)))
	now, err := y.File()
	must(t, err)
	must(t, os.WriteFile(copyDir+"/super.dat", now, 0o600))
	flush(t)
	dr, err := disk.Scan("/sys")
	must(t, err)
	r := internal.Run(&internal.Options{ConfigDir: copyDir, Disks: dr, Live: true, Samples: 2000})
	closeAll(dr)
	if r.Verdict != want {
		t.Errorf("the inspector now says %s", r.Verdict)
		for _, f := range r.Findings {
			if f.Level >= report.Warn {
				t.Log(f.Title, f.Detail)
			}
		}
	}

	if os.Getenv("ARKNAS_MISSING") != "" {
		missing(t, e, do, files)
		is(Started)
	} else {
		must(t, do(CmdRescan, Args{}))
		must(t, do(CmdStart, Args{}))
		compare(t, files)
	}
	must(t, do(CmdStop, Args{}))
	is(Stopped)
	least := 2
	if s.Slot[driver.SlotP].SizeKB+s.Slot[driver.SlotQ].SizeKB == 0 {
		least = 1 // without a parity check the driver had nothing new to save
	}
	if kept, _ := filepath.Glob(y.Config + "/array/earlier/*.dat"); len(kept) < least || saves < 5 {
		t.Error("earlier array files kept: ", len(kept), ", saves: ", saves)
	}
	zeros(t, "everything")
	if h := e.History(); h[len(h)-1].Kind != Done {
		t.Error("the journal ends with ", h[len(h)-1])
	}
}

// missing pulls out data disk 1 and reads its files anyway.
func missing(t *testing.T, e *Engine, do func(Command, Args) error, files map[string][32]byte) {
	d, err := drive(e.View().Status.Slot[1].MemberName)
	must(t, err)
	must(t, os.WriteFile("/sys/block/"+d+"/device/delete", []byte("1"), 0))
	must(t, do(CmdRescan, Args{}))
	if s := e.View().State; s != Changed {
		t.Fatal("after pulling a disk: ", s)
	}
	p, err := e.Plan(CmdStart, Args{})
	must(t, err)
	if len(p.Risks) == 0 || !strings.HasPrefix(p.Risks[0], "disk 1 is missing") {
		t.Error("no warning: ", p.Risks)
	}
	must(t, e.Confirm(p.Token))
	compare(t, files)
	t.Log("disk 1 was pulled out, and all its files could still be read")
}

func finishCheck(e *Engine) error {
	for end := time.Now().Add(20 * time.Minute); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
		if v := e.View(); v.State != Working {
			return v.Err
		}
	}
	return errors.New("the check doesn't end")
}

// zeros fails if the page of zeros that all programs share has been written to.
// The driver uses that page for parity disks that don't exist.
func zeros(t *testing.T, when string) {
	t.Helper()
	m, err := syscall.Mmap(-1, 0, 4096, syscall.PROT_READ, syscall.MAP_PRIVATE|syscall.MAP_ANON)
	must(t, err)
	defer syscall.Munmap(m)
	for _, b := range m {
		if b != 0 {
			t.Fatal("the system's memory is damaged after ", when)
		}
	}
}

func drives(t *testing.T) (out []string) {
	m, _ := filepath.Glob("/sys/block/sd*/device/vpd_pg80")
	for _, p := range m {
		b, _ := os.ReadFile(p)
		if strings.Contains(string(b), "S") && strings.Contains(string(b), "T") && !strings.Contains(string(b), "TEST") {
			out = append(out, filepath.Base(filepath.Dir(filepath.Dir(p))))
		}
	}
	if len(out) == 0 {
		t.Fatal("no test drives found")
	}
	return out
}

// flush forgets what the system remembers of the raw drives.
func flush(t *testing.T) {
	for _, d := range drives(t) {
		must(t, tool("blockdev", "--flushbufs", "/dev/"+d))
	}
}

func contents(t *testing.T) map[string][32]byte {
	flush(t)
	m := map[string][32]byte{}
	for _, d := range drives(t) {
		m[d] = sumFile(t, "/dev/"+d)
	}
	return m
}

func same(t *testing.T, a, b map[string][32]byte) {
	t.Helper()
	if len(a) != len(b) {
		t.Error("the drives have changed")
	}
	for d := range a {
		if a[d] != b[d] {
			t.Errorf("%s was written to", d)
		}
	}
}

func compare(t *testing.T, files map[string][32]byte) {
	t.Helper()
	must(t, exec.Command("sh", "-c", "sync; echo 3 > /proc/sys/vm/drop_caches").Run())
	for f, h := range files {
		if sumFile(t, f) != h {
			t.Error("different contents: ", f)
		}
	}
}

func sumFile(t *testing.T, p string) [32]byte {
	t.Helper()
	f, err := os.Open(p)
	must(t, err)
	defer f.Close()
	h := sha256.New()
	_, err = io.Copy(h, f)
	must(t, err)
	return [32]byte(h.Sum(nil))
}

func locked(t *testing.T, want bool) {
	t.Helper()
	for _, d := range drives(t) {
		m, _ := filepath.Glob("/sys/block/" + d + "/" + d + "*/ro")
		for _, f := range append(m, "/sys/block/"+d+"/ro") {
			if b, _ := os.ReadFile(f); (strings.TrimSpace(string(b)) == "1") != want {
				t.Errorf("%s: locked should be %v", f, want)
			}
		}
	}
}
