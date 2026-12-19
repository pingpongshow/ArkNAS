package main

import (
	"errors"
	"os"
	"sync"
	"syscall"

	"arrayinspect/internal/guard"
	"arrayinspect/internal/stick"
)

// Another drive with ArkNAS, such as the spare, is read-only like every drive that isn't used:
// the drive guard locks it when it's found at the start. Writing it needs a window: only the
// partitions that are written are unlocked, and the drive is locked again when the last one who
// writes it is done.
//
// Before, each writer unlocked the whole drive and locked it again when it was done. The settings
// are saved to the spare by the watcher while a sync copies a version for minutes; the watcher
// then locked the drive in the middle of that, and the sync couldn't write the start choice.
// Now all of them wait for each other, here and in other programs.
type window struct {
	file   string                                    // locked between programs
	unlock func(drive string, parts ...string) error // through the guard's checks
	lock   func(drive string) error
	there  func(drive string) bool // a drive that was pulled out needs no lock

	mu     sync.Mutex
	held   *os.File
	n      int            // nested windows of this program
	drives map[string]int // how many of them write each drive
}

var windows = &window{file: runDir + "/drive-write.lock", unlock: guard.UnlockParts, lock: guard.LockNew, there: func(d string) bool {
	_, err := os.Stat("/sys/block/" + d)
	return err == nil
}}

// errWriting says that another program writes such a drive just now.
var errWriting = errors.New("another drive with ArkNAS is being written just now")

// open runs do while the partitions of drive can be written. parts are names such as "sda1".
// It waits for other programs that write such a drive.
func (w *window) open(drive string, parts []string, do func() error) error {
	return w.opened(drive, parts, true, do)
}

// try is open, but gives errWriting at once instead of waiting. Whoever holds the lock of the
// settings uses it: a copy that runs may wait for that lock.
func (w *window) try(drive string, parts []string, do func() error) error {
	return w.opened(drive, parts, false, do)
}

func (w *window) opened(drive string, parts []string, wait bool, do func() error) (err error) {
	w.mu.Lock()
	if w.n == 0 {
		how := syscall.LOCK_EX
		if !wait {
			how |= syscall.LOCK_NB
		}
		f, e := os.OpenFile(w.file, os.O_CREATE|os.O_RDWR, 0o600)
		if e == nil {
			if e = syscall.Flock(int(f.Fd()), how); e != nil {
				f.Close()
				if errors.Is(e, syscall.EWOULDBLOCK) {
					e = errWriting
				}
			}
		}
		if e != nil {
			w.mu.Unlock()
			return e
		}
		w.held = f
	}
	if w.drives == nil {
		w.drives = map[string]int{}
	}
	w.n++
	w.drives[drive]++
	w.mu.Unlock()
	defer func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		if w.drives[drive]--; w.drives[drive] == 0 {
			delete(w.drives, drive)
			if w.there(drive) {
				err = errors.Join(err, w.lock(drive))
			}
		}
		if w.n--; w.n == 0 {
			w.held.Close()
			w.held = nil
		}
	}()
	if err := w.unlock(drive, parts...); err != nil {
		return err
	}
	return do()
}

// part names a partition of drive, such as sda1 for 1.
func part(drive string, n int) (string, error) { return stick.Partition(drive, n) }

// writeParts opens a window for the partitions with these numbers.
func writeParts(drive string, numbers []int, do func() error) error {
	parts, err := partsOf(drive, numbers)
	if err != nil {
		return err
	}
	return windows.open(drive, parts, do)
}

// tryParts is writeParts without waiting.
func tryParts(drive string, numbers []int, do func() error) error {
	parts, err := partsOf(drive, numbers)
	if err != nil {
		return err
	}
	return windows.try(drive, parts, do)
}

func partsOf(drive string, numbers []int) ([]string, error) {
	var parts []string
	for _, n := range numbers {
		p, err := part(drive, n)
		if err != nil {
			return nil, err
		}
		parts = append(parts, p)
	}
	return parts, nil
}

// writeAll opens a window for the whole drive, for a new copy of everything.
func writeAll(drive string, do func() error) error {
	return windows.open(drive, nil, func() error {
		if err := guard.Unlock(drive); err != nil {
			return err
		}
		return do()
	})
}
