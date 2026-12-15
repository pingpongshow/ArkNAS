package array

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"testing"
	"time"

	"arrayinspect/internal/driver"
	"arrayinspect/internal/driver/sim"
)

// world is a whole computer for the tests: disks, a simulated driver, an array
// file, a journal, and the parts of the system that mount disks.
type world struct {
	disks       map[string]*sim.Disk // connected now
	away        map[string]*sim.Disk // unplugged
	bays        map[int]string       // which disk belongs in which slot
	sim         *sim.Sim
	file        []byte
	log         []string // commands that reached the driver
	dead        bool     // the driver doesn't answer
	lazy        bool     // the driver accepts checks but doesn't start them
	store       *flash
	maintenance bool
	mounted     bool
	takes       int    // how often a filesystem check calls pulse
	meanwhile   func() // and what happens then
	sealed      Secret // the key of the last disk that was formatted
	inUse       bool
	left        int // how often a working disk stayed out of the array
	kept        int
	offer       *Offer
	notes       []byte // about rebuilds
	ledger      []byte // the check history
	places      []uint64
	open        bool // the disks may be written
	now         time.Time
	e           *Engine
	stick       *kept // the settings as saved
	trouble           // what failures need, in failures_test.go
	safe
	vitals // the health of the disks, in health_test.go
	spares // what replacing disks needs, in replace_test.go
	turner // changes of encryption, in recrypt_test.go
}

type kept struct{ file, notes, ledger []byte }

const testKB = 2048

func newWorld(t testing.TB, slots ...int) *world {
	w := &world{disks: map[string]*sim.Disk{}, away: map[string]*sim.Disk{}, bays: map[int]string{}, store: &flash{}, now: time.Unix(1_800_000_000, 0)}
	for _, s := range slots {
		n := fmt.Sprintf("sd%c", 'a'+s)
		w.bays[s], w.disks[n] = n, sim.NewDisk(testKB*1024+64*512)
		if !isParity(s) {
			format(w.disks[n], s)
		}
	}
	w.boot(t)
	return w
}

// boot is a restart of the computer: the driver and everything mounted is gone.
func (w *world) boot(t testing.TB) {
	if w.dark && w.stick != nil { // what wasn't saved is lost
		w.file, w.notes, w.ledger = bytes.Clone(w.stick.file), bytes.Clone(w.stick.notes), bytes.Clone(w.stick.ledger)
	}
	w.dark = false
	w.sim = nil
	w.mounted, w.maintenance, w.inUse, w.open = false, false, false, false
	w.ring = nil
	w.lockAll()
	w.held, w.writable = false, false
	if err := w.Reload(); err != nil {
		t.Fatal(err)
	}
	w.restart(t)
}

// restart is a restart of the daemon alone.
func (w *world) restart(t testing.TB) {
	j, err := OpenJournal(w.store)
	if err != nil {
		t.Fatal(err)
	}
	g := NewGuard(w)
	g.Sleep, g.Tries = func(time.Duration) {}, 3
	w.e = NewEngine(g, j, w)
	w.e.Patience = 0
	w.e.Now = func() time.Time { return w.now }
}

func (w *world) Command(l string) error {
	if !w.open && len(l) > 6 && l[:6] == "import" && l[len(l)-8:] != "0 0 0 ''" {
		return errors.New("test: a disk was given to the driver while locked")
	}
	if w.dead {
		return errors.New("no such file")
	}
	w.spark()
	defer w.spark()
	w.log = append(w.log, l)
	if w.lazy && len(l) > 5 && l[:5] == "check" {
		return nil
	}
	return w.sim.Command(l)
}

func (w *world) Status() (string, error) {
	if w.dead {
		return "", errors.New("no such file")
	}
	return w.sim.Status()
}

func (w *world) Reload() error {
	if w.sim != nil {
		if s, err := driver.Get(w.sim); err == nil && s.State == driver.Started {
			return errors.New("the driver is in use")
		}
	}
	w.sim = sim.Load("array.dat", w.file, w.disks)
	w.sim.Save = func(b []byte) { w.file = b }
	w.sim.Now = func() time.Time { return w.now }
	return nil
}

func (w *world) File() ([]byte, error) { return w.file, nil }

func (w *world) member(slot int) Member {
	return Member{Device: w.bays[slot], OffsetKB: 32, SizeKB: testKB, ID: fmt.Sprintf("Maker_Model_S%d", slot)}
}

func (w *world) Members() (map[int]Member, error) {
	w.looked++
	m, _ := w.filed() // none without an array file
	return m, nil
}

// first is every disk in its own bay.
func (w *world) first() map[int]Member {
	m := map[int]Member{}
	for s, n := range w.bays {
		if w.disks[n] != nil {
			m[s] = w.member(s)
		}
	}
	return m
}

func (w *world) Maintenance() bool { return w.maintenance }
func (w *world) Mount(_ *driver.Status, m bool) error {
	w.maintenance, w.mounted = m, !m
	w.unlockAll()
	w.writable = !m && !w.held
	if !m {
		w.usedForms()
	}
	return nil
}
func (w *world) Unmount(*driver.Status) error {
	if w.inUse {
		return errors.New("a program is using disk 1")
	}
	w.mounted, w.maintenance, w.writable = false, false, false
	return nil
}
func (w *world) Keep([]byte) error      { w.kept++; return nil }
func (w *world) Install(b []byte) error { w.spark(); w.file = b; w.spark(); return nil }

// Save copies the settings, which are only in memory, to the stick as one piece.
func (w *world) Save() error {
	w.spark()
	if w.store.fail {
		return errors.New("the stick can't be written")
	}
	w.stick = &kept{bytes.Clone(w.file), bytes.Clone(w.notes), bytes.Clone(w.ledger)}
	w.spark()
	return nil
}
func (w *world) Unlock([]string) error { w.open = true; return nil }
func (w *world) Lock() error           { w.open = false; return nil }
func (w *world) Disks(s *driver.Status) (out []DiskInfo) {
	for i := 1; i < driver.SlotQ && w.boxes != nil && s.State == driver.Started; i++ {
		if b := w.boxes[i]; b != nil && !b.open {
			out = append(out, DiskInfo{Slot: i, FS: "luks", Vault: true, Kind: Encrypted, Detail: "Encrypted."})
		} else if s.Slot[i].SizeKB != 0 && w.mounted {
			out = append(out, DiskInfo{Slot: i, FS: "xfs", Vault: b != nil, Where: fmt.Sprintf("/mnt/disk%d", i)})
		}
	}
	return out
}
func (w *world) Book() ([]byte, error) { return w.ledger, nil }
func (w *world) SetBook(b []byte) error {
	w.spark()
	w.ledger = b
	w.spark()
	return nil
}
func (w *world) Marks(s *driver.Status) map[int]string {
	out := map[int]string{}
	for i, n := range w.bays {
		if d := w.disks[n]; d != nil && !isParity(i) {
			b := make([]byte, 64<<10)
			d.ReadAt(b, 64*512)
			out[i] = fmt.Sprintf("%x", sha256.Sum256(b))
		}
	}
	return out
}
func (w *world) ErrorPlaces() []uint64          { return w.places }
func (w *world) Inspect(string) (*Offer, error) { return w.offer, nil }

func (w *world) unplug(slot int) {
	n := w.bays[slot]
	w.away[n] = w.disks[n]
	delete(w.disks, n)
}

// create sets up a new array directly, without "config new".
func (w *world) create(t testing.TB) {
	m := w.first()
	w.open = true
	must(t, w.e.g.Assign(m))
	must(t, w.sim.Command("start NEW_ARRAY"))
	w.finish(t)
	must(t, w.sim.Command("stop"))
	must(t, w.e.g.Assign(m))
	w.open, w.log = false, nil
}

// finish runs whatever the driver has to do to the end.
func (w *world) finish(t testing.TB) {
	if _, err := w.sim.Status(); err != nil {
		t.Fatal(err)
	}
	must(t, w.sim.Command("check CORRECT"))
	for w.sim.Advance(1000) {
	}
}

func (w *world) do(c Command, a Args) error {
	p, err := w.e.Plan(c, a)
	if err != nil {
		return err
	}
	return w.e.Confirm(p.Token)
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// reach builds a world that is really in the given state.
func reach(t testing.TB, s State) *world {
	w := newWorld(t, 0, 1, 2, 3)
	if s == Empty {
		other := newWorld(t, 0, 1, 2, 3)
		other.create(t)
		w.offer = &Offer{File: other.file, Disks: 4}
		return w
	}
	w.create(t)
	switch s {
	case Unknown:
		w.dead = true
	case Unsettled:
		_, err := w.e.note(Record{Kind: Begin, Command: CmdStart})
		must(t, err)
	case Unassigned:
		must(t, w.Reload())
	case Changed:
		w.unplug(2)
		must(t, w.do(CmdRescan, Args{}))
	case Blocked:
		w.unplug(2)
		w.unplug(3)
		must(t, w.do(CmdRescan, Args{}))
	case Started:
		must(t, w.do(CmdStart, Args{}))
	case Maintenance:
		must(t, w.do(CmdStartMaintenance, Args{}))
	case Working, Paused:
		must(t, w.do(CmdStart, Args{}))
		must(t, w.do(CmdCheck, Args{}))
		w.sim.Advance(10)
		if s == Paused {
			must(t, w.do(CmdPause, Args{}))
		}
	}
	if got := w.e.View().State; got != s {
		t.Fatalf("wanted the state %q, got %q", s, got)
	}
	w.log = nil
	return w
}
