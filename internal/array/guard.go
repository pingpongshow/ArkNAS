package array

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"arrayinspect/internal/driver"
	"arrayinspect/internal/superblock"
)

// Machine is a computer with an array driver: the real one, or a simulation.
type Machine interface {
	driver.Driver
	Reload() error         // loads the driver afresh, with the saved array file
	File() ([]byte, error) // the array file as it is on disk now
}

// Member is a physical disk offered to a slot.
type Member struct {
	Device   string // name under /dev of the disk or its data partition
	OffsetKB uint64 // where the array's data starts; the driver counts 512-byte sectors
	SizeKB   uint64
	ID       string
	Cleared  bool // known to hold only zeros
}

// Guard is the only way to the driver. The real driver accepts commands that
// lose data or crash the system, so this offers only whole, safe actions, and
// believes a result only after checking it. The reasons are in the tests of
// driver/script, which show each trap on the real driver.
type Guard struct {
	stripes int // how many blocks the driver keeps in memory, or 0 as it likes
	m       Machine
	mu      sync.Mutex // nobody may read the status while a check is starting
	// Sleep and patience may be shortened in tests.
	Sleep func(time.Duration)
	Tries int
}

func NewGuard(m Machine) *Guard { return &Guard{m: m, Sleep: time.Sleep, Tries: 500} }

var (
	ErrNotStarted = errors.New("the driver accepted the check but never started it")
	ErrUncertain  = errors.New("the driver isn't in the state it should be in")
)

// untouched marks an error that came up before any command was sent.
type untouched struct{ error }

func (u untouched) Unwrap() error { return u.error }

func (g *Guard) Status() (*driver.Status, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return driver.Get(g.m)
}

func (g *Guard) load() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.m.Reload()
}

func (g *Guard) File() ([]byte, error) { return g.m.File() }

func (g *Guard) command(format string, a ...any) error {
	line := fmt.Sprintf(format, a...)
	if len(line) > driver.MaxCommand {
		return fmt.Errorf("driver command is too long: %d bytes", len(line))
	}
	if err := g.m.Command(line); err != nil {
		return fmt.Errorf("the driver refused %q: %w", strings.Fields(line)[0], err)
	}
	return nil
}

func word(what, s string, most int) error {
	if s == "" || len(s) > most || strings.ContainsFunc(s, func(r rune) bool { return r <= ' ' || r == ',' || r == 0x7f }) {
		return fmt.Errorf("%s %q can't be given to the driver", what, s)
	}
	return nil
}

// Assign gives the driver a complete set of disks, starting from a fresh driver
// because a slot assigned twice is counted twice. Slots that aren't in the map
// are empty. It fails if any disk didn't really arrive.
func (g *Guard) Assign(members map[int]Member) error {
	for slot, m := range members {
		if slot < 0 || slot >= driver.Slots { // the driver would write outside its memory
			return fmt.Errorf("there is no slot %d", slot)
		}
		if err := errors.Join(word("device name", m.Device, driver.MaxName), word("disk ID", m.ID, driver.MaxID)); err != nil {
			return err
		}
		if m.SizeKB == 0 {
			return fmt.Errorf("%s has no size", SlotName(slot))
		}
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if s, err := driver.Get(g.m); err != nil {
		return err
	} else if s.State == driver.Started {
		return errors.New("the array is started")
	}
	// A damaged file would silently become an empty array.
	if f, err := g.m.File(); err != nil {
		return fmt.Errorf("the array file can't be read: %w", err)
	} else if f != nil {
		if _, err := superblock.Parse(f); err != nil {
			return fmt.Errorf("the array file is damaged: %w", err)
		}
	}
	if err := g.m.Reload(); err != nil {
		return err
	}
	for slot := 0; slot < driver.Slots; slot++ {
		var err error
		if m, ok := members[slot]; ok {
			cleared := 0
			if m.Cleared {
				cleared = 1
			}
			err = g.command("import %d %s %d %d %d %s", slot, m.Device, m.OffsetKB*2, m.SizeKB, cleared, m.ID)
		} else {
			err = g.command("import %d '' 0 0 0 ''", slot)
		}
		if err != nil {
			return err
		}
	}
	s, err := driver.Get(g.m)
	if err != nil {
		return err
	}
	for slot, m := range members {
		if d := s.Slot[slot]; d.MemberKB != m.SizeKB || d.MemberID != m.ID {
			return fmt.Errorf("%w: %s didn't arrive in %s", ErrUncertain, m.ID, SlotName(slot))
		}
	}
	return nil
}

// Start starts the array if the driver is in exactly the expected state. With
// "stopped" every disk must also be the one the array file names, because the
// driver itself would start without a disk and crash the system.
func (g *Guard) Start(expect string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	s, err := driver.Get(g.m)
	if err != nil {
		return err
	}
	if s.State != expect || strings.HasPrefix(expect, "ERROR") || expect == driver.Started {
		return untouched{fmt.Errorf("%w: it says %s, not %s", ErrUncertain, s.State, expect)}
	}
	if expect != driver.NewArray { // the driver marks them itself in a new array
		for _, i := range []int{driver.SlotP, driver.SlotQ} {
			if s.Slot[i].State&active == 0 {
				return untouched{fmt.Errorf("%w: the array file doesn't mark %s as a parity slot, and the driver would damage the system's memory", ErrUncertain, SlotName(i))}
			}
		}
	}
	if expect == driver.Stopped {
		if w := misplaced(s); len(w) > 0 {
			return untouched{fmt.Errorf("%w: %s", ErrUncertain, strings.Join(w, "; "))}
		}
	}
	if err := g.command("start %s", expect); err != nil {
		// The driver may have half changed its mind about the disks. None of that
		// was saved, so a fresh driver is back where we were.
		if e := g.m.Reload(); e != nil {
			return errors.Join(err, e)
		}
		return untouched{fmt.Errorf("%w. Check the disks and run \"array rescan\"", err)}
	}
	return g.expect(driver.Started)
}

func (g *Guard) expect(state string) error {
	s, err := driver.Get(g.m)
	if err == nil && s.State != state {
		err = fmt.Errorf("%w: it says %s, not %s", ErrUncertain, s.State, state)
	}
	return err
}

// Stop stops a started array. On one that isn't, the driver would forget why it
// can't start, so that is an error here.
func (g *Guard) Stop() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := g.expect(driver.Started); err != nil {
		return untouched{err}
	}
	if err := g.command("stop"); err != nil {
		return err
	}
	return g.expect(driver.Stopped)
}

// Check starts whatever the driver has to do: a check, rebuild or clear, always
// from the beginning. Started partway, the driver would mark the whole disk good.
func (g *Guard) Check(correct bool) error {
	if correct {
		return g.sync("check CORRECT")
	}
	return g.sync("check NOCORRECT")
}

// CheckFrom continues a parity check the driver has forgotten. Only a pure check
// may start partway: after a rebuild or clear the driver would call the whole
// disk good.
func (g *Guard) CheckFrom(correct bool, atKB uint64) error {
	s, err := g.Status()
	if err != nil {
		return err
	}
	unfinished := s.New != 0
	for _, d := range s.Slot {
		unfinished = unfinished || d.State&(enabled|valid) == enabled
	}
	if work(s) != "parity check" || unfinished || atKB%4 != 0 || atKB >= s.ResyncSizeKB {
		return untouched{fmt.Errorf("%w: a check can't continue from there", ErrUncertain)}
	}
	if correct {
		return g.sync(fmt.Sprintf("check CORRECT %d", atKB*2))
	}
	return g.sync(fmt.Sprintf("check NOCORRECT %d", atKB*2))
}

// Resume continues a paused one.
func (g *Guard) Resume() error { return g.sync("check RESUME") }

func (g *Guard) sync(line string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	s, err := driver.Get(g.m) // this also makes the driver work out the size
	if err != nil {
		return err
	}
	resume := strings.HasSuffix(line, "RESUME")
	if s.State != driver.Started || s.Syncing() || s.Paused() != resume {
		return untouched{fmt.Errorf("%w: it can't start a check now", ErrUncertain)}
	}
	before, err := g.m.File()
	if err != nil {
		return err
	}
	if err := g.command("%s", line); err != nil {
		return err
	}
	// Reading the status too early can make the original driver skip a rebuild and
	// call it a success. It saves its file once that danger has passed.
	for i := 0; i < g.Tries; i++ {
		now, err := g.m.File()
		if err == nil && !bytes.Equal(before, now) {
			return nil
		}
		g.Sleep(10 * time.Millisecond)
	}
	return ErrNotStarted
}

// Halt pauses or cancels what is running. Cancelling also works when paused.
func (g *Guard) Halt(pause bool) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	s, err := driver.Get(g.m)
	if err != nil {
		return err
	}
	if s.State != driver.Started || !s.Syncing() && (pause || !s.Paused()) {
		return untouched{fmt.Errorf("%w: nothing is running", ErrUncertain)}
	}
	line := "nocheck CANCEL"
	if pause {
		line = "nocheck PAUSE"
	}
	if err := g.command("%s", line); err != nil {
		return err
	}
	if s, err = driver.Get(g.m); err != nil {
		return err
	}
	if s.Syncing() || !pause && s.Paused() {
		return fmt.Errorf("%w: it's still running", ErrUncertain)
	}
	if pause && !s.Paused() { // position 0 and "not paused" look the same to the driver
		return untouched{errors.New("there was nothing to pause: it had just begun or just ended")}
	}
	return nil
}

// Rebuilt judges a finished rebuild from the status before and after it. The
// driver's own "success" isn't enough: it says that even if blocks were
// unreadable or nothing was written at all. It returns nil only for a rebuild
// that certainly wrote every block.
func Rebuilt(before, after *driver.Status, slots ...int) error {
	if after.Syncing() || after.Paused() || after.SyncExit != 0 {
		return errors.New("the rebuild didn't finish")
	}
	if after.SyncErrors != 0 {
		return fmt.Errorf("%d blocks could not be rebuilt", after.SyncErrors)
	}
	for _, i := range slots {
		b, a := before.Slot[i], after.Slot[i]
		if a.State != valid|enabled|active {
			return fmt.Errorf("%s isn't marked as rebuilt", SlotName(i))
		}
		if a.NumErrors != b.NumErrors {
			return fmt.Errorf("%s had errors during the rebuild", SlotName(i))
		}
		if a.Writes < b.Writes || (a.Writes-b.Writes)*driver.BlockSize/1024 < a.SizeKB {
			return fmt.Errorf("only %d of %d KB was written to %s", (a.Writes-b.Writes)*driver.BlockSize/1024, a.SizeKB, SlotName(i))
		}
	}
	return nil
}
