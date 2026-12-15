package array

import (
	"fmt"

	"arrayinspect/internal/driver"
)

// How parity is brought up to date when something is written. The usual way reads the old
// block and the old parity first, so that only the disk and parity have to be awake. The
// other way reads the same block of all other disks instead. Then no disk has to wait for a
// turn of its platter, which is much faster for large files, but all of them are awake.
const (
	WritesUsual = "usual"
	WritesFast  = "fast"
	WritesAwake = "awake" // fast as long as all disks are awake anyway
)

// ValidWrites checks a setting.
func ValidWrites(s string) error {
	if s != WritesUsual && s != WritesFast && s != WritesAwake {
		return fmt.Errorf("%q isn't a way to write to the array", s)
	}
	return nil
}

// Writes tells the driver which way to use. The daemon's clock calls it every few seconds;
// asleep says whether a drive sleeps. The driver can change between them at any time.
func (e *Engine) Writes(how string, asleep func(device string) bool) error {
	if !e.change.TryLock() { // something more important is going on
		return nil
	}
	defer e.change.Unlock()
	s, err := e.g.Status()
	if err != nil || s.State != driver.Started {
		e.fast = nil // it's set again when the array runs
		return nil
	}
	fast := how == WritesFast
	if how == WritesAwake {
		fast = true
		for _, d := range s.Slot {
			if d.MemberKB != 0 && asleep(e.host.DriveOf(d.MemberName)) {
				fast = false
			}
		}
	}
	if e.fast != nil && *e.fast == fast {
		return nil
	}
	n := 0
	if fast {
		n = 1
	}
	if err := e.g.command("set md_write_method %d", n); err != nil {
		return err
	}
	e.fast = &fast
	return nil
}

// room tells the driver how many blocks it may keep in memory.
func (g *Guard) room() error {
	if g.stripes == 0 {
		return g.command("set md_num_stripes")
	}
	return g.command("set md_num_stripes %d", g.stripes)
}

// Stripes are what can be chosen: so many blocks of 4 KB for each disk. 0 is the driver's own number.
var Stripes = []int{0, 2048, 4096, 8192, 16384}

// Room sets how much memory the array uses for writing, in blocks of 4 KB for each disk. The
// clock calls it as it calls Writes.
func (e *Engine) Room(stripes int) error {
	if !e.change.TryLock() {
		return nil
	}
	defer e.change.Unlock()
	s, err := e.g.Status()
	if err != nil || s.State != driver.Started {
		e.room = nil
		return nil
	}
	if e.room != nil && *e.room == stripes {
		return nil
	}
	e.g.mu.Lock()
	defer e.g.mu.Unlock()
	if e.room == nil && stripes == 0 && e.g.stripes == 0 { // it has never been changed
		e.room = &stripes
		return nil
	}
	e.g.stripes = stripes
	if err := e.g.room(); err != nil {
		return err
	}
	e.room = &stripes
	return nil
}
