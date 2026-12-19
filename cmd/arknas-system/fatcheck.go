package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"arrayinspect/internal/stick"
)

// fatDamage runs fsck.fat on a partition without changing anything, and gives what it found
// besides the flag that the filesystem wasn't closed.
func fatDamage(part string) ([]string, error) {
	ctx, done := context.WithTimeout(context.Background(), 2*time.Minute)
	defer done()
	out, err := exec.CommandContext(ctx, "fsck.fat", "-n", "/dev/"+part).CombinedOutput()
	var x *exec.ExitError
	if err != nil && !(errors.As(err, &x) && x.ExitCode() == 1) { // 1: it found something
		return nil, err
	}
	return stick.Damage(string(out)), nil
}

// mountedRW says whether a partition is mounted for writing.
func mountedRW(part string) bool {
	b, _ := os.ReadFile("/proc/self/mountinfo")
	for _, l := range strings.Split(string(b), "\n") {
		_, after, ok := strings.Cut(l, " - ")
		f := strings.Fields(after)
		if ok && len(f) >= 3 && f[1] == "/dev/"+part && strings.HasPrefix(strings.Fields(l)[5], "rw") {
			return true
		}
	}
	return false
}

// flagged says whether the first partition has the flag, so that nothing is unlocked for nothing.
func flagged(disk string) bool {
	part, err := stick.Partition(disk, 1)
	if err != nil {
		return false
	}
	f, err := os.Open("/dev/" + part)
	if err != nil {
		return false
	}
	defer f.Close()
	s, err := stick.Look(f)
	return err == nil && s.Dirty
}

// cleanFlag takes away the flag that the first partition wasn't closed, if fsck finds nothing
// else. Linux keeps that flag once it's set, also through mounts that end in order, and a copy
// of the drive has it too. Then it would warn for ever about a drive that is in order. The
// partition has to be writable.
func cleanFlag(disk string) error {
	part, err := stick.Partition(disk, 1)
	if err != nil {
		return err
	}
	f, err := os.Open("/dev/" + part)
	if err != nil {
		return err
	}
	s, err := stick.Look(f)
	f.Close()
	if err != nil || !s.Dirty || mountedRW(part) {
		return err
	}
	bad, err := fatDamage(part)
	if err != nil || len(bad) > 0 {
		return err // that one stays: the page says what fsck found
	}
	w, err := os.OpenFile("/dev/"+part, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer w.Close()
	if _, err := stick.Clean(w); err != nil {
		return err
	}
	if err := w.Sync(); err != nil {
		return err
	}
	syscall.Syscall(syscall.SYS_IOCTL, w.Fd(), 0x1261, 0) // BLKFLSBUF, so that what is read next comes from the drive
	return nil
}

// kernelErrors are the lines of the kernel's log since the start that say that reading or
// writing failed.
func kernelErrors() []string {
	ctx, done := context.WithTimeout(context.Background(), 20*time.Second)
	defer done()
	out, err := exec.CommandContext(ctx, "journalctl", "-k", "-b", "0", "-o", "cat", "--no-pager", "--grep", "I/O error").Output()
	if err != nil && len(out) == 0 {
		out, _ = exec.CommandContext(ctx, "dmesg").Output() // without the journal
	}
	var l []string
	for x := range bytes.SplitSeq(out, []byte("\n")) {
		if bytes.Contains(x, []byte("I/O error")) {
			l = append(l, string(x))
		}
	}
	return l
}
