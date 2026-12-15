package array

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	firstKey  = "test" // of the standard test arrays
	secretKey = "staple-and-some-more-0815"
)

// fresh is a new daemon that knows nothing but what is stored.
func (l *lab) fresh() {
	l.Helper()
	for _, f := range l.y.held {
		f.Close()
	}
	l.y = &System{Config: l.y.Config, Run: l.y.Run, Mnt: l.y.Mnt, Persist: l.y.Persist}
	l.daemon()
}

func (l *lab) shown(slot int) DiskInfo {
	l.Helper()
	ds, err := l.e.Disks()
	must(l.T, err)
	for _, d := range ds {
		if d.Slot == slot {
			return d
		}
	}
	l.Fatal("no disk ", slot)
	return DiskInfo{}
}

// overwrite damages the beginning of a disk through the array's device.
func (l *lab) overwrite(slot int, kb int) {
	l.Helper()
	must(l.T, os.WriteFile(l.dir+"/zeros", make([]byte, kb<<10), 0o600))
	must(l.T, tool("dd", "if="+l.dir+"/zeros", "of="+device(slot), "bs=1M", "oflag=direct", "conv=notrunc"))
	must(l.T, tool("blockdev", "--flushbufs", device(slot)))
	l.y.unknow(slot)
}

// sealedDisks goes through everything that can happen to an encrypted disk. Disk 1
// is encrypted in the test arrays, but has only noise inside, so it gets files first.
func (l *lab) sealedDisks() {
	// Watch the command lines and environments of all programs for the key.
	stop, seen := make(chan bool), make(chan string, 1)
	go func() {
		found := ""
		for {
			select {
			case <-stop:
				seen <- found
				return
			default:
			}
			m, _ := filepath.Glob("/proc/[0-9]*")
			for _, p := range m {
				for _, f := range []string{"/cmdline", "/environ"} {
					if b, _ := os.ReadFile(p + f); bytes.Contains(b, []byte(secretKey)) {
						found = p + f + ": " + strings.ReplaceAll(string(b[:min(40, len(b))]), "\x00", " ")
					}
				}
			}
		}
	}()
	key, next := Secret(firstKey), Secret(secretKey)

	l.Log("=== unlocking")
	must(l.T, l.do(CmdStart, Args{}))
	if d := l.shown(1); d.Where != "" || !d.Vault || d.Kind != Encrypted {
		l.Errorf("%+v", d)
	}
	l.no("doesn't open any", CmdUnlock, Args{Key: next})
	must(l.T, l.do(CmdUnlock, Args{Key: key}))
	all := []int{}
	vs, err := l.y.Vaults(l.e.View().Status)
	must(l.T, err)
	for _, v := range vs {
		if !v.Open {
			l.Fatalf("%+v", vs)
		}
		all = append(all, v.Slot)
		must(l.T, tool("mkfs.xfs", "-q", "-f", node(v.Slot)))
		l.y.unknow(v.Slot)
	}
	must(l.T, l.e.mount(false))
	for _, i := range all {
		if l.shown(i).Where == "" {
			l.Fatalf("%+v", l.shown(i))
		}
		l.write(i, "sealed")
	}
	l.parity()
	l.used() // the key is still in memory
	must(l.T, l.do(CmdStop, Args{}))
	if m, _ := filepath.Glob("/dev/mapper/arknas*"); len(m) != 0 {
		l.Error("still unlocked after the stop: ", m)
	}

	l.Log("=== a header backup, and another key")
	must(l.T, l.do(CmdStart, Args{}))
	file := l.dir + "/header-1"
	b, err := l.e.Header(1)
	must(l.T, err)
	must(l.T, os.WriteFile(file, b, 0o600))
	l.no("neither key opens", CmdChangeKey, Args{Key: Secret("something else"), NewKey: next})
	must(l.T, l.do(CmdChangeKey, Args{Key: key, NewKey: next}))
	compare(l.T, l.files)
	l.parity()
	must(l.T, l.do(CmdStop, Args{}))
	l.fresh()
	must(l.T, l.do(CmdStart, Args{}))
	if l.shown(1).Where != "" {
		l.Error("unlocked without a key")
	}
	l.no("doesn't open any", CmdUnlock, Args{Key: key})
	must(l.T, l.do(CmdUnlock, Args{Key: next}))
	compare(l.T, l.files)
	l.Logf("UNLOCKED with the new key only: %s", names(all))

	l.Log("=== the beginning of the disk is lost")
	must(l.T, l.do(CmdStop, Args{}))
	l.fresh()
	must(l.T, l.do(CmdStartMaintenance, Args{}))
	l.overwrite(1, 4)
	vs, err = l.y.Vaults(l.e.View().Status)
	must(l.T, err)
	l.Logf("after the first 4 KB: %+v", vs)
	if b[7] == 1 {
		l.overwrite(1, 2<<10) // all that LUKS 1 has in front
	} else {
		l.overwrite(1, 16<<10)
	}
	must(l.T, l.do(CmdDiskCheck, Args{Slot: "disk 1"}))
	l.Logf("after the whole header: %+v", l.shown(1))
	other := l.dir + "/not-a-header"
	must(l.T, os.WriteFile(other, []byte("text"), 0o600))
	if _, err := l.e.Plan(CmdHeaderRestore, Args{Slot: "disk 1", From: other, Key: key}); err == nil {
		l.Error("accepted any file")
	}
	l.no("doesn't open the backup", CmdHeaderRestore, Args{Slot: "disk 1", From: file, Key: next})
	if i := l.e.View().Status.Slot[2]; i.ID != "" && len(all) == 1 {
		l.no("another disk", CmdHeaderRestore, Args{Slot: "disk 2", From: file, Key: key})
	}
	if b[7] == 1 {
		// A little of the filesystem is lost too. The disk's own header is still known.
		keep, err := os.ReadFile("/dev/" + l.e.View().Status.Slot[1].Device)
		must(l.T, err)
		l.overwrite(1, 3<<10)
		p, err := l.e.Plan(CmdHeaderRestore, Args{Slot: "disk 1", From: file, Key: key})
		must(l.T, err)
		if !risky(p, "damaged too") {
			l.Errorf("%q", p.Risks)
		}
		must(l.T, os.WriteFile(l.dir+"/before", keep[:4<<20], 0o600))
		must(l.T, tool("dd", "if="+l.dir+"/before", "of="+device(1), "bs=1M", "oflag=direct", "conv=notrunc"))
		must(l.T, tool("blockdev", "--flushbufs", device(1)))
		l.y.unknow(1)
	}
	must(l.T, l.do(CmdHeaderRestore, Args{Slot: "disk 1", From: file, Key: key}))
	must(l.T, l.do(CmdUnlock, Args{Key: key}))
	must(l.T, l.do(CmdStop, Args{}))
	must(l.T, l.do(CmdStart, Args{}))
	must(l.T, func() error { // LUKS 1: both disks; disk 2 has the new key
		if len(all) > 1 {
			return l.do(CmdUnlock, Args{Key: next})
		}
		return nil
	}())
	compare(l.T, l.files)
	l.parity()
	l.Log("RESTORED header: all files can be read again")
	must(l.T, l.do(CmdChangeKey, Args{Key: key, NewKey: next})) // only where it's needed
	must(l.T, l.do(CmdStop, Args{}))

	l.Log("=== a locked disk is replaced by a larger one")
	l.fresh()
	l.pull(1)
	must(l.T, l.do(CmdDiskReplace, Args{Slot: "disk 1", Disk: "NEWA"}))
	l.wait()
	if err := l.e.followUp(); !errors.Is(err, ErrLocked) {
		l.Errorf("should wait for the key: %v", err)
	}
	v := l.e.View()
	if v.Rebuild.Verdict != Good || v.Rebuild.Closed {
		l.Fatalf("%+v", v.Rebuild)
	}
	l.Logf("%+v", v.Faults)
	must(l.T, l.do(CmdUnlock, Args{Key: next}))
	before := size(l.T, "/mnt/disk1")
	must(l.T, l.e.followUp())
	l.closed()
	if after := size(l.T, "/mnt/disk1"); after <= before {
		l.Errorf("the filesystem wasn't enlarged: %d, %d", before, after)
	}
	compare(l.T, l.files)
	l.parity()
	l.Log("rebuilt a locked disk, and its files are right")

	l.Log("=== a new encrypted disk, and it leaves again")
	must(l.T, l.do(CmdStop, Args{}))
	must(l.T, l.do(CmdDiskAdd, Args{Slot: "disk 5", Disk: "NEWB"}))
	l.wait()
	l.tick()
	must(l.T, l.do(CmdDiskFormat, Args{Slot: "disk 5", FS: "luks:btrfs"}))
	l.write(5, "sealed")
	l.parity()
	l.used()
	if f := l.e.View().Faults; len(f) == 0 || !strings.Contains(f[0].Text, "hasn't been backed up") {
		l.Errorf("%+v", f)
	}
	for f := range l.files {
		if strings.HasPrefix(f, "/mnt/disk5/") {
			delete(l.files, f)
		}
	}
	rm := Args{Slot: "disk 5", Erase: "NEWB"}
	must(l.T, l.do(CmdDiskRemove, rm))
	l.e.jobs.Wait()
	if r := l.e.View().Removing; !r.Done {
		l.Fatalf("%+v", r)
	}
	must(l.T, l.do(CmdStop, Args{}))
	must(l.T, l.do(CmdDiskRemove, rm))
	must(l.T, l.do(CmdStart, Args{}))
	compare(l.T, l.files)
	l.parity()

	d, err := l.e.Diagnostics()
	must(l.T, err)
	must(l.T, os.WriteFile(l.dir+"/run/report", d, 0o600))
	must(l.T, l.do(CmdStop, Args{}))
	time.Sleep(100 * time.Millisecond)
	close(stop)
	if x := <-seen; x != "" {
		l.Error("the key was visible to others: ", x)
	}
	out, _ := exec.Command("grep", "-rlF", secretKey, l.dir).CombinedOutput()
	klog, _ := exec.Command("dmesg").CombinedOutput()
	if len(out) != 0 || bytes.Contains(klog, []byte(secretKey)) {
		l.Errorf("the key was stored: %s", out)
	}
	l.Log("SILENT: the key is in no file, command line, environment or kernel message")
}
