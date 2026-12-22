package array

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"time"

	"arrayinspect/internal/driver"
	"arrayinspect/internal/parttable"
)

// DiskHost is what replacing a disk needs from the rest of the computer.
type DiskHost interface {
	Find(disk string) (*Candidate, error)                     // a connected drive, by serial number or full ID; only reads
	Prepare(c *Candidate, l parttable.Layout) (Member, error) // erases it and gives it one partition
	Peek(s *driver.Status, slot int) error                    // are the files readable? Writes nothing
	// CheckFiles is a full check that changes nothing. It may take hours, so it calls
	// pulse every few seconds and ends when that fails.
	CheckFiles(s *driver.Status, slot int, pulse func() error) (f FileCheck, err error)
	Grow(s *driver.Status, slot int) error // lets the filesystem fill the disk
	Recall() ([]byte, error)               // what Remember stored, or nil
	Remember([]byte) error                 // kept like the array file
}

// Candidate is a connected drive that might go into a slot.
type Candidate struct {
	Name, Model, Serial string
	ID                  string // the ID Unraid would give it
	Bytes               int64
	Holds               []string // what would be lost. Empty only for a blank drive
	Usable              bool     // what is on it can be used in an array as it is
	Bare                bool     // its only partition begins with zeros, so it has no filesystem
	Refuse              []string // reasons it may never be used, even with a confirmation
	Other               string   // another system starts from it, such as "Unraid 7.4.1 boot stick"
	Layouts             []parttable.Layout
	Current             *parttable.Layout        // the only partition it has now
	Same                func(slotID string) bool // is it the disk with this ID?
	// Linux can't read it as it's formatted, such as with sectors of 520 bytes. It can be
	// formatted anew to sectors of this size; 0 is not.
	Reformat   int64
	Formatting *float64 // it's being formatted, this far from 0 to 100, or -1 if it doesn't say
}

// FileCheck is the result of a filesystem check.
type FileCheck struct {
	Problem string
	Room    bool // the disk is larger than its filesystem
}

// CmdFollowUp is what the daemon does by itself after a rebuild. Nobody can ask for it.
const CmdFollowUp Command = "follow up"

var errGaveWay = errors.New("the check was stopped, because something else was more urgent. Nothing was changed. Run it again later")

func (e *Engine) filesBegin(c Command) {
	e.yield.Store(false)
	e.looking.Store(&c)
}

// ask makes a long check give way to a command: one that runs by itself to any, and
// one that a person asked for only to stopping the array.
func (e *Engine) ask(c Command) {
	if l := e.looking.Load(); l != nil && (*l == CmdFollowUp && c != "" || c == CmdStop) {
		e.yield.Store(true)
	}
}

// Leave ends a long check, because the daemon has to end.
func (e *Engine) Leave() { e.leaving.Store(true) }

// pulse is called during a long check. e.change is held, so the regular look after the
// array doesn't happen. A disk that fails can't wait for the end of the check.
func (e *Engine) pulse() error {
	if e.leaving.Load() || e.yield.Load() {
		return errGaveWay
	}
	s, err := e.g.Status()
	if err != nil {
		return nil // the check itself finds out what that means
	}
	if m, err := e.notes(); err == nil && m.Hold == nil && s.State == driver.Started && verdict(e.seen, s, m) != nil {
		return errGaveWay // the next look, in a moment, stops the writing
	}
	return nil
}

// ErrInUse means a check has to wait until nobody writes to the disk.
var ErrInUse = errors.New("the check waits until nothing writes to this disk")

// ---- what is remembered

// memo is kept next to the array file. The driver forgets the ID of a disk it
// gave up on, and it calls every rebuild that reached the end a success.
type memo struct {
	Was     map[int]string `json:"was,omitempty"` // the last disk seen in each slot
	Rebuild *Rebuild       `json:"rebuild,omitempty"`
	additions
	layouts
	encryption
	// What failures.go and repair.go remember.
	Hold  *Hold            `json:"hold,omitempty"`
	Old   map[int]Returned `json:"old,omitempty"`
	Exams map[int]Exam     `json:"exams,omitempty"`
	Trial *Trial           `json:"trial,omitempty"`
	// Recrypt is in recrypt.go.
	Recrypt *Recrypt `json:"recrypt,omitempty"`
}

// Trial is a disk that was left out of the array only to see whether its files can be read
// from parity. While this is here, no disk has been written to since, so the array file
// from before still holds, and the disk can be put back.
type Trial struct {
	Slot int    `json:"slot"`
	ID   string `json:"id"`
	File []byte `json:"file"`
}

// Verdict says whether a rebuild can be trusted.
type Verdict string

const (
	Running    Verdict = "running"
	Unfinished Verdict = "unfinished" // has to start from the beginning
	Doubtful   Verdict = "doubtful"   // the driver says it's good, but the evidence doesn't
	Good       Verdict = "good"
)

// Rebuild is the latest rebuild of a disk.
type Rebuild struct {
	Slot    int       `json:"slot"`
	ID      string    `json:"id"`            // the disk that is written
	Old     string    `json:"old,omitempty"` // the one it replaces, which must be kept until this is done
	SizeKB  uint64    `json:"size_kb"`
	Began   time.Time `json:"began"`
	Ended   time.Time `json:"ended"`
	Verdict Verdict   `json:"verdict"`
	Why     string    `json:"why,omitempty"`
	Files   string    `json:"files,omitempty"`   // result of the filesystem check afterwards
	Sampled int       `json:"sampled,omitempty"` // how many files were read back then
	Closed  bool      `json:"closed,omitempty"`  // nothing is left to do
	// The driver's counters when it began.
	Writes uint64 `json:"writes"`
	Errors uint64 `json:"errors"`
	// With is the second disk of a rebuild that does two at once.
	With *Rebuild `json:"with,omitempty"`
	// Others are the error counts of the other disks when it began, and Held says
	// that writing was stopped because of it. See failures.go.
	Others map[int]uint64 `json:"others,omitempty"`
	Held   bool           `json:"held,omitempty"`
}

// each lists the one or two disks of a rebuild.
func (r *Rebuild) each() (out []*Rebuild) {
	for ; r != nil; r = r.With {
		out = append(out, r)
	}
	return out
}

// recall returns a copy. e.mu must be held.
func (e *Engine) recall() (memo, error) {
	if e.memo == nil {
		b, err := e.host.Recall()
		m := memo{}
		if err == nil && b != nil {
			err = json.Unmarshal(b, &m)
		}
		if err != nil {
			return memo{}, fmt.Errorf("the notes about earlier rebuilds can't be read: %w", err)
		}
		e.memo = &m
	}
	b, err := json.Marshal(e.memo)
	if err != nil {
		return memo{}, err
	}
	m := memo{}
	err = json.Unmarshal(b, &m)
	if m.Wipes == nil {
		m.Wipes = map[string]*Wipe{}
	}
	return m, err
}

func (e *Engine) notes() (memo, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.recall()
}

// keep changes the notes and stores them. Nothing changes if they can't be stored.
func (e *Engine) keep(change func(*memo)) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	m, err := e.recall()
	if err != nil {
		return err
	}
	change(&m)
	b, err := json.Marshal(m)
	if err == nil {
		err = e.host.Remember(b)
	}
	if err != nil {
		return err
	}
	e.memo = &m
	return e.save()
}

// noteDisks remembers which disks are in the array, before a change.
func (e *Engine) noteDisks(s *driver.Status) error {
	m, err := e.notes()
	if err != nil {
		return err
	}
	now := maps.Clone(m.Was)
	if now == nil {
		now = map[int]string{}
	}
	for i, d := range s.Slot {
		// A disk that is still being rebuilt hasn't taken the old one's place yet.
		if d.State&active != 0 && d.ID != "" && d.State&(enabled|valid) != enabled {
			now[i] = d.ID
		}
	}
	if maps.Equal(now, m.Was) {
		return nil
	}
	return e.keep(func(m *memo) { m.Was = now })
}

// ---- judging disks

// fault says what is wrong with a disk of the array, or "".
func fault(s *driver.Status, m memo, i int) string {
	d := s.Slot[i]
	switch {
	case d.State&active == 0 || d.SizeKB == 0: // no such disk
		return ""
	case d.State&enabled == 0:
		return "is out of use"
	case d.State&valid == 0:
		return "still has to be rebuilt"
	case d.MemberKB == 0:
		return "is missing"
	case d.MemberID != d.ID || d.MemberKB != d.SizeKB:
		return "isn't the disk that belongs there"
	}
	for _, r := range m.Rebuild.each() {
		if r.Slot == i && r.ID == d.ID && r.Verdict != Good {
			return "was rebuilt, but not reliably"
		}
	}
	return ""
}

// others lists what is wrong with the disks in every slot but one.
func others(s *driver.Status, m memo, slot int) (bad []string) {
	for i := range s.Slot {
		if f := fault(s, m, i); f != "" && i != slot {
			bad = append(bad, SlotName(i)+" "+f)
		}
	}
	return bad
}

// parities counts the parity disks in order, leaving out one slot.
func parities(s *driver.Status, m memo, slot int) (n int) {
	for _, i := range []int{driver.SlotP, driver.SlotQ} {
		if i != slot && s.Slot[i].SizeKB != 0 && fault(s, m, i) == "" {
			n++
		}
	}
	return n
}

// Fault is a disk that isn't in order, as people should see it.
type Fault struct {
	Slot       int
	ID         string // model and serial number
	Text       string
	FromParity bool // its contents are worked out from parity and the other disks
}

func (e *Engine) faults(s *driver.Status) (out []Fault, _ *Rebuild) {
	if s == nil {
		return nil, nil
	}
	m, err := e.notes()
	if err != nil {
		out = append(out, Fault{Slot: -1, Text: err.Error()})
	}
	lost, good := 0, parities(s, m, -1)
	for i, d := range s.Slot {
		if !isParity(i) && d.SizeKB != 0 && d.State&active != 0 && (d.State&valid == 0 || d.MemberKB == 0) {
			lost++
		}
	}
	running := s.Syncing() && work(s) == "rebuild"
	for i, d := range s.Slot {
		what := fault(s, m, i)
		if what == "" {
			continue
		}
		f := Fault{Slot: i, ID: d.ID}
		if f.ID == "" {
			f.ID = m.Was[i]
		}
		gone := d.State&valid == 0 || d.MemberKB == 0
		if gone && d.State&enabled != 0 && d.MemberKB != 0 && running {
			what = "is being rebuilt"
		}
		f.Text = fmt.Sprintf("%s (%s) %s. ", SlotName(i), f.ID, what)
		switch {
		case isParity(i) && gone && good == 0:
			f.Text += "It holds no files, but until it's replaced or rebuilt, the next disk that fails loses its data"
		case isParity(i) && gone:
			f.Text += "It holds no files, but the array can now survive one failed disk fewer"
		case gone && m.Hold != nil:
			f.FromParity = true
			f.Text += "Its contents have to come from parity, and that can't be relied on now. Don't write anything to the array, and keep every disk that was ever in it"
		case gone && lost <= good:
			f.FromParity = true
			f.Text += "Its contents come from parity and the other disks, so its files can still be used. "
			if lost == good {
				f.Text += "If another disk fails now, data will be lost"
			} else {
				f.Text += "The array can survive one more failed disk"
			}
		case gone:
			f.Text += "There isn't enough parity to work out its contents. Don't write anything to the array, and keep every disk that was ever in it"
		}
		for _, r := range m.Rebuild.each() {
			if gone || r.Slot != i || r.ID != d.ID || r.Verdict == Good {
				continue
			}
			f.Text += "Don't count on its contents: " + r.Why + "."
			if r.Old != "" && r.Old != r.ID {
				f.Text += " Keep the old disk (" + r.Old + ") as it is. Run \"disk replace\" again to repeat the rebuild"
			}
		}
		f.Text = strings.TrimSpace(f.Text)
		out = append(out, f)
	}
	for _, r := range m.Rebuild.each() {
		if r.Closed && r.Files != "" && s.Slot[r.Slot].ID == r.ID {
			out = append(out, Fault{Slot: r.Slot, ID: r.ID, Text: fmt.Sprintf("%s (%s): %s", SlotName(r.Slot), r.ID, r.Files)})
		}
	}
	return append(out, outdated(s, m)...), m.Rebuild
}

// doubt refuses commands that would destroy what is still needed to repair a
// rebuild that can't be trusted. The driver itself sees nothing wrong then.
func (e *Engine) doubt(c Command, a Args, s *driver.Status) error {
	if err := e.held(c, s); err != nil {
		return err
	}
	if m, err := e.notes(); err == nil && m.Recrypt != nil {
		if why := m.Recrypt.conflicts(c); why != "" {
			return refuse(c, why)
		}
	}
	if c != CmdDiskAdd && c != CmdParitySwap && !(c == CmdCheck && a.Correct) {
		return nil
	}
	m, err := e.notes()
	if err != nil {
		return refuse(c, err.Error())
	}
	for _, r := range m.Rebuild.each() {
		if s.Slot[r.Slot].ID == r.ID && fault(s, m, r.Slot) != "" {
			return refuse(c, fmt.Sprintf("the rebuild of %s can't be trusted, so parity must stay as it is until that is repeated", SlotName(r.Slot)))
		}
	}
	return nil
}

// stale says why parity may not match the disks, or "". The driver doesn't know:
// it forgets the result of a check when the array stops.
func (e *Engine) stale() (string, error) {
	cs, unclean, err := e.Checks()
	if err != nil {
		return "", err
	}
	if m, err := e.notes(); err != nil || len(m.Old) > 0 {
		return "A disk that had been taken out was put back, and parity doesn't match it everywhere. In those places the rebuilt disk will be wrong", err
	}
	if !unclean.IsZero() {
		return "The server stopped without warning, and no parity check has finished since. Where parity doesn't match, the rebuilt disk will be wrong", nil
	}
	for i := len(cs) - 1; i >= 0; i-- {
		if c := cs[i]; c.Outcome == Finished {
			if c.Errors > 0 && !c.Correct {
				return fmt.Sprintf("The last parity check, on %s, found %d errors that weren't corrected. In those places the rebuilt disk may be wrong", c.Ended.Format("2 January 2006"), c.Errors), nil
			}
			break
		}
	}
	return "", nil
}

// blank samples a stretch of a disk: the first 4 MB, the last 64 KB and 200 places
// in between. Without a partition table, data further on would otherwise be missed.
func blank(r io.ReaderAt, from, to int64) (bool, error) {
	const size = 64 << 10
	b := make([]byte, size)
	var at []int64
	for x := from; x < min(to, from+4<<20); x += size {
		at = append(at, x)
	}
	for i := range int64(200) {
		at = append(at, (from+(to-from)/200*i)&^4095)
	}
	for _, x := range append(at, max(from, to-size)&^4095) {
		n, err := r.ReadAt(b[:min(size, max(0, to-x))], x)
		if err != nil && err != io.EOF {
			return false, err
		}
		if slices.ContainsFunc(b[:n], func(c byte) bool { return c != 0 }) {
			return false, nil
		}
	}
	return true, nil
}

// ---- the rebuild

// targets lists the disks that are waiting to be rebuilt.
func targets(s *driver.Status) (slots []int) {
	for i, d := range s.Slot {
		if d.State&active != 0 && d.MemberKB != 0 && (d.State&(valid|enabled) == enabled || d.Status == driver.DiskDisabledNew) {
			slots = append(slots, i)
		}
	}
	return slots
}

// rebuildable says why these disks can't be rebuilt now, or nil.
func rebuildable(s *driver.Status, m memo, slots []int) (bad []string) {
	for _, i := range slots {
		for _, f := range uncovered(s, m, i) {
			if !slices.Contains(bad, f) {
				bad = append(bad, f)
			}
		}
		if !isParity(i) && parities(s, m, i) == 0 {
			bad = append(bad, "there is no working parity disk")
		}
	}
	return bad
}

// rebuildStep adds the rebuild of the disks that are waiting for it, and its risks.
func rebuildStep(e *Engine, s *driver.Status, d *draft) []step {
	slots := targets(s)
	if len(slots) == 0 && s.Invalid <= s.Disabled {
		return nil
	}
	m, err := e.notes()
	if err == nil && m.Hold != nil {
		d.risks = append(d.risks, "A disk still has to be rebuilt. That isn't done while the array can only be read")
		return nil
	}
	if err != nil || len(slots) == 0 || len(rebuildable(s, m, slots)) > 0 {
		d.risks = append(d.risks, "A disk still has to be rebuilt. That isn't done now, because other disks aren't in order")
		return nil
	}
	return []step{rebuilding(e, s, slots, 0, d)}
}

// rebuilding describes and begins a rebuild. kb is the size of a disk that the
// driver doesn't have yet.
func rebuilding(e *Engine, s *driver.Status, slots []int, kb uint64, d *draft) step {
	var names []string
	files := false
	for _, i := range slots {
		names = append(names, SlotName(i))
		kb = max(kb, s.Slot[i].MemberKB)
		files = files || !isParity(i)
	}
	name := strings.Join(names, " and ")
	d.estimate = estimate(kb)
	text := fmt.Sprintf("Rebuild %s from the beginning. The array can be used meanwhile, but is slower", name)
	if len(slots) > 1 {
		text = fmt.Sprintf("Rebuild %s together from the beginning. The array can be used meanwhile, but is slower", name)
	}
	left := spare(s, slots...)
	if !files {
		if left <= 0 {
			d.risks = append(d.risks, "Until the rebuild is done the array has no working parity. If a disk fails before that, its data is lost")
		} else {
			d.risks = append(d.risks, "Until the rebuild is done the array can survive one failed disk, not two")
		}
	} else {
		text += ". Afterwards its files are checked without changing anything, and then the filesystem is enlarged if the disk has room"
		if left <= 0 {
			d.risks = append(d.risks, fmt.Sprintf("If another disk fails before the rebuild is done, the data of both %s and that disk can't be worked out any more. The files on the remaining disks stay safe", name))
		} else {
			d.risks = append(d.risks, "If another disk fails before the rebuild is done, the second parity disk still covers it. A third would lose data")
		}
	}
	d.risks = append(d.risks, "If the rebuild is stopped or the power fails, it starts from the beginning. No data is lost by that")
	return step{text: text, do: func() error { return e.rebuild(slots) }}
}

// rebuild begins one. The notes are stored first, so that a rebuild nobody saw
// the end of is never taken for a good one. The driver rebuilds every disk that is
// waiting, so slots must be all of them.
func (e *Engine) rebuild(slots []int) error {
	s, err := e.g.Status()
	if err != nil {
		return err
	}
	slices.Sort(slots)
	if len(slots) == 0 || work(s) != "rebuild" || !slices.Equal(targets(s), slots) {
		return fmt.Errorf("%w: other disks are waiting to be rebuilt than expected", ErrUncertain)
	}
	m, err := e.notes()
	if err != nil {
		return err
	}
	if m.Hold != nil {
		return errors.New("the rebuild wasn't begun: the array can only be read")
	}
	if bad := rebuildable(s, m, slots); len(bad) > 0 {
		return fmt.Errorf("the rebuild wasn't begun: %s", strings.Join(bad, "; "))
	}
	for _, slot := range slots {
		if s.Slot[slot].State&enabled == 0 {
			return fmt.Errorf("%w: %s isn't waiting to be rebuilt", ErrUncertain, SlotName(slot))
		}
		if isParity(slot) {
			continue
		}
		if err := e.host.Peek(s, slot); err != nil {
			return fmt.Errorf("the rebuild wasn't begun, because the files of %s can't be read, and it would copy that fault: %w", SlotName(slot), err)
		}
	}
	// Reading worked-out blocks also writes them to the new disk. Those writes
	// must not count as part of the rebuild. See also emptyCache.
	if s, err = e.g.Status(); err != nil {
		return err
	}
	e.filesAt = nil
	var first *Rebuild
	for _, slot := range slices.Backward(slots) {
		d := s.Slot[slot]
		r := &Rebuild{Slot: slot, ID: d.ID, Old: m.Was[slot], SizeKB: d.SizeKB, Began: e.Now().UTC(), Verdict: Running, Writes: d.Writes, Errors: d.NumErrors, With: first}
		for _, p := range m.Rebuild.each() {
			if p.Slot == slot && p.ID == r.ID { // once more: the old disk is still the one before
				r.Old = p.Old
			}
		}
		first = r
	}
	first.Others = map[int]uint64{}
	for i, d := range s.Slot {
		if d.State == valid|enabled|active {
			first.Others[i] = d.NumErrors
		}
	}
	if err := e.keep(func(m *memo) { m.Rebuild = first }); err != nil {
		return err
	}
	// What an unfinished parity check compared earlier no longer says anything.
	if err := e.edit(func(b *book) {
		if c := b.current(); c != nil {
			c.rest(e.Now())
			c.Outcome, c.Ended = Cancelled, e.Now()
			c.Advice = "A disk was replaced or rebuilt. The check has to start from the beginning."
		}
	}); err != nil {
		return err
	}
	if err := e.g.emptyCache(); err != nil {
		return err
	}
	// Without "correct", parity can't be changed. The disk is written either way.
	return e.g.Check(false)
}

// emptyCache makes the driver forget the blocks it has in memory. It keeps 1,280 of
// them, and a rebuild doesn't write a block again that was written shortly before,
// for example because someone read it. That's harmless, but then "every block was
// written" can't be proved. Making the cache smaller drops the oldest blocks. Doing
// that twice drops all of them, and never leaves too few for normal use.
func (g *Guard) emptyCache() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := g.expect(driver.Started); err != nil {
		return err
	}
	for range 2 {
		if err := errors.Join(g.command("set md_num_stripes 64"), g.room()); err != nil {
			return err
		}
	}
	return nil
}

// judge looks whether the rebuild has ended, and how. It must run before
// anything that resets the driver's counters, and e.change must be held. If the
// verdict can't be stored, the next call tries again.
func (e *Engine) judge() error {
	m, err := e.notes()
	if err != nil || m.Rebuild == nil || m.Rebuild.Verdict != Running {
		return err
	}
	s, err := e.g.Status()
	if err != nil {
		return err
	}
	if s.Syncing() || s.Paused() {
		return nil
	}
	for _, r := range m.Rebuild.each() {
		var before driver.Status
		before.Slot[r.Slot] = driver.Slot{Writes: r.Writes, NumErrors: r.Errors}
		d := s.Slot[r.Slot]
		err = Rebuilt(&before, s, r.Slot)
		r.Ended = e.Now().UTC()
		switch {
		case d.State&valid == 0 || d.ID != r.ID:
			r.Verdict, r.Why = Unfinished, "the rebuild was cut short"
		case err != nil:
			r.Verdict, r.Why = Doubtful, err.Error()
			if s.SyncErrors == 0 && (d.Writes < r.Writes || d.Writes == 0) {
				r.Why = "the server restarted before the end of the rebuild could be checked"
			}
		case d.SizeKB != r.SizeKB:
			r.Verdict, r.Why = Doubtful, "the disk's size changed meanwhile"
		default:
			r.Verdict, r.Closed = Good, isParity(r.Slot)
		}
	}
	return e.keep(func(x *memo) { x.Rebuild = m.Rebuild })
}

// followUp notices the end of a rebuild and then does what its plan promised: check
// the files, and let the filesystem fill a larger disk. It does nothing while
// something else is going on.
func (e *Engine) followUp() error {
	if !e.change.TryLock() {
		return nil
	}
	defer e.change.Unlock()
	if err := e.judge(); err != nil {
		return err
	}
	v := e.View()
	if m, err := e.notes(); err != nil || m.Hold != nil || v.State != Started {
		return err
	}
	var bad []error
	for _, r := range v.Rebuild.each() {
		if d := v.Status.Slot[r.Slot]; r.Verdict == Good && !r.Closed && d.ID == r.ID && d.State == valid|enabled|active {
			bad = append(bad, e.finish(v, r))
		}
	}
	return errors.Join(bad...)
}

// finish checks and enlarges the filesystem of one rebuilt disk. r is part of
// v.Rebuild, which is stored as a whole.
func (e *Engine) finish(v View, r *Rebuild) error {
	if e.Now().Sub(e.filesAt[r.Slot]) < time.Hour {
		return nil // it would read the whole filesystem again and again
	}
	e.setBusy(CmdFollowUp)
	defer e.setBusy("")
	e.filesBegin(CmdFollowUp)
	f, err := e.host.CheckFiles(v.Status, r.Slot, e.pulse)
	e.looking.Store(nil)
	if errors.Is(err, errGaveWay) { // not its fault, so it tries again soon
		if e.filesAt == nil {
			e.filesAt = map[int]time.Time{}
		}
		e.filesAt[r.Slot] = e.Now().Add(-55 * time.Minute)
		return nil
	}
	if err != nil {
		if !errors.Is(err, ErrInUse) && !errors.Is(err, ErrLocked) { // these two are found out at once
			if e.filesAt == nil {
				e.filesAt = map[int]time.Time{}
			}
			e.filesAt[r.Slot] = e.Now()
		}
		if r.Files != err.Error() {
			r.Files = shorten(err.Error())
			err = errors.Join(err, e.keep(func(m *memo) { m.Rebuild = v.Rebuild }))
		}
		return err
	}
	r.Files, r.Closed = "", true
	switch {
	case f.Problem != "":
		r.Files = "The disk was rebuilt completely, but its filesystem has damage that was there before. Keep the old disk, and don't format this one. The check says: " + shorten(f.Problem)
	case f.Room && !e.recryptingSlot(r.Slot): // a header may be in that room
		p := &pending{state: v.State, basis: fingerprint(v.Status), Plan: Plan{Command: CmdDiskRebuild, Args: Args{Slot: SlotName(r.Slot)}}}
		p.draft.steps = []step{{text: "Enlarge the filesystem of " + SlotName(r.Slot) + " to fill the disk", expect: v.State,
			do: func() error { return e.host.Grow(v.Status, r.Slot) }}}
		if err = e.run(p); err != nil {
			r.Files = "The disk was rebuilt and its files are in order, but the filesystem couldn't be enlarged: " + shorten(err.Error())
		}
	}
	if r.Files == "" {
		read, bad, e2 := e.host.SampleFiles(r.Slot)
		if r.Sampled = read; e2 != nil || bad > 0 {
			r.Files = fmt.Sprintf("The disk was rebuilt, but %d of %d files that were tried couldn't be read. Keep the old disk", bad, read)
			if e2 != nil {
				r.Files = "The disk was rebuilt, but its files couldn't be tried: " + shorten(e2.Error())
			}
		}
	}
	return errors.Join(err, e.keep(func(m *memo) { m.Rebuild = v.Rebuild }))
}

// ---- commands

// ParseSlot reads a slot's name, such as "disk 1", "disk1", "parity" or "parity 2".
func ParseSlot(s string) (int, error) {
	short := strings.ReplaceAll(strings.ToLower(s), " ", "")
	if short != "" && strings.Trim(short, "0123456789") == "" {
		short = "disk" + short // a number alone is a data disk, as the help says "disk format SLOT"
	}
	for i := range driver.Slots {
		if short == strings.ReplaceAll(SlotName(i), " ", "") {
			return i, nil
		}
	}
	return 0, fmt.Errorf("%q isn't a slot. Use a name such as \"disk 1\" or \"parity\"", s)
}

func gb(bytes int64) string {
	if bytes >= 1e12 {
		return fmt.Sprintf("%.1f TB", float64(bytes)/1e12)
	}
	return fmt.Sprintf("%.1f GB", float64(bytes)/1e9)
}

// chosen checks what replacing and unassigning have in common.
func chosen(e *Engine, v View, c Command, a Args) (int, memo, error) {
	slot, err := ParseSlot(a.Slot)
	if err != nil {
		return 0, memo{}, refuse(c, err.Error())
	}
	m, err := e.notes()
	if err != nil {
		return 0, m, refuse(c, err.Error())
	}
	if d := v.Status.Slot[slot]; d.State&active == 0 || d.SizeKB == 0 {
		return 0, m, refuse(c, SlotName(slot)+" isn't in use")
	}
	bad := others(v.Status, m, slot)
	if c == CmdDiskReplace {
		bad = uncovered(v.Status, m, slot)
	}
	if len(bad) > 0 {
		return 0, m, refuse(c, "every other disk has to be in order first, but "+strings.Join(bad, ", and "))
	}
	if !isParity(slot) && parities(v.Status, m, slot) == 0 {
		return 0, m, refuse(c, "there is no working parity disk, so the contents of "+SlotName(slot)+" can't be worked out")
	}
	return slot, m, nil
}

// assigned is what the driver has been given now.
func assigned(s *driver.Status) map[int]Member {
	m := map[int]Member{}
	for i, d := range s.Slot {
		if d.MemberKB != 0 {
			m[i] = Member{Device: d.MemberName, OffsetKB: d.MemberOffset / 2, SizeKB: d.MemberKB, ID: d.MemberID}
		}
	}
	return m
}

// place gives the driver the connected disks, with only one slot different. A nil
// disk leaves that slot empty.
func (e *Engine) place(slot int, disk *Member) (*driver.Status, error) {
	m, err := e.host.Members()
	if err != nil {
		return nil, err
	}
	delete(m, slot)
	if disk != nil {
		m[slot] = *disk
		// From now on it may hold data, so it no longer counts as cleared.
		if err := e.keep(func(m *memo) {
			delete(m.Wipes, disk.ID)
			if a := m.Adding; a != nil && !a.Closed && a.ID == disk.ID && a.Slot != slot {
				a.Closed, a.Why = true, "it was used for another slot"
			}
		}); err != nil {
			return nil, err
		}
	}
	if err := e.give(m); err != nil {
		return nil, err
	}
	s, err := e.g.Status()
	if err != nil {
		return nil, err
	}
	n, err := e.notes()
	if err != nil {
		return nil, err
	}
	if bad := uncovered(s, n, slot); len(bad) > 0 {
		return nil, fmt.Errorf("%w: %s", ErrUncertain, strings.Join(bad, "; "))
	}
	return s, nil
}

func planUnassign(e *Engine, v View, a Args) (*draft, error) {
	if d := dropNew(e, v, a); d != nil {
		return d, nil
	}
	slot, m, err := chosen(e, v, CmdDiskUnassign, a)
	if err != nil {
		return nil, err
	}
	name, d := SlotName(slot), v.Status.Slot[slot]
	if d.MemberKB == 0 {
		return nil, refuse(CmdDiskUnassign, name+" has no disk now")
	}
	expect := Changed
	if d.State&(enabled|valid) != enabled|valid {
		expect = Stopped // the array had already given up on it
	}
	risks := []string{"This isn't final until the array is started. Before that, \"array rescan\" puts the disk back",
		"Once the array has been started, the disk has to be rebuilt to be used in it again. Keep it as it is until then"}
	switch left := parities(v.Status, m, slot); {
	case isParity(slot) && left == 0:
		risks = append(risks, "Without it the array has no parity. If a disk fails, its data is lost")
	case isParity(slot):
		risks = append(risks, "Without it the array can survive one failed disk, not two")
	case left == 1:
		risks = append(risks, "The files of "+name+" will come from parity and the other disks. If another disk fails then, data will be lost")
	default:
		risks = append(risks, "The files of "+name+" will come from parity and the other disks. The array can then survive one more failed disk")
	}
	return &draft{risks: risks, steps: []step{{
		text: fmt.Sprintf("Take %s (%s) out of the array. Nothing is written to it", name, d.MemberID), expect: expect,
		do: func() error { _, err := e.place(slot, nil); return err },
	}}}, nil
}

func planRebuild(e *Engine, v View, a Args) (*draft, error) {
	if work(v.Status) != "rebuild" || len(targets(v.Status)) == 0 {
		return nil, refuse(CmdDiskRebuild, "no disk is waiting to be rebuilt")
	}
	d := &draft{}
	if d.steps = rebuildStep(e, v.Status, d); d.steps == nil {
		return nil, refuse(CmdDiskRebuild, d.risks...)
	}
	return d, nil
}

// replaced checks the start of an array in which a disk was replaced, after that
// was cut short between giving it to the driver and starting.
func replaced(e *Engine, s *driver.Status, c Command, d *draft) error {
	m, err := e.notes()
	if err != nil {
		return refuse(c, err.Error())
	}
	for _, i := range targets(s) {
		if s.Slot[i].Status == driver.DiskDisabledNew {
			d.erases = append(d.erases, fmt.Sprintf("Everything on %s, which goes into %s", s.Slot[i].MemberID, SlotName(i)))
		}
	}
	if len(d.erases) == 0 || len(rebuildable(s, m, targets(s))) > 0 {
		return refuse(c, "the new disk wasn't put in place the usual way. Run \"array rescan\", and then \"disk replace\"")
	}
	return nil
}

// fit chooses a partition for the new disk.
func fit(c *Candidate, own bool, need, limit uint64) (parttable.Layout, error) {
	if own && c.Current != nil && c.Current.KB() == need {
		l := *c.Current
		l.Kind = "" // it's right already
		return l, nil
	}
	var most uint64
	for _, l := range c.Layouts {
		if most = max(most, l.KB()); l.KB() >= need && (limit == 0 || l.KB() <= limit) {
			return l, nil
		}
	}
	if most < need {
		return parttable.Layout{}, fmt.Errorf("the new disk is too small: it has room for %d KB, and %d KB is needed", most, need)
	}
	return parttable.Layout{}, fmt.Errorf("the new disk is larger than the smallest parity disk, which has %d KB. Parity has to be at least as large as every other disk", limit)
}

func planReplace(e *Engine, v View, a Args) (*draft, error) {
	no := func(why ...string) (*draft, error) { return nil, refuse(CmdDiskReplace, why...) }
	slot, m, err := chosen(e, v, CmdDiskReplace, a)
	if err != nil {
		return nil, err
	}
	if a.Disk == "" {
		return no("say which disk to use, by its serial number")
	}
	c, err := e.host.Find(a.Disk)
	if err != nil {
		return nil, err
	}
	if len(c.Refuse) > 0 {
		return no(c.Refuse...)
	}
	s, name, old := v.Status, SlotName(slot), v.Status.Slot[slot]
	was := old.ID
	if was == "" {
		was = m.Was[slot]
	}
	var limit uint64 // the smallest parity disk
	for i, d := range s.Slot {
		if i != slot && d.ID != "" && c.Same(d.ID) {
			return no(fmt.Sprintf("that disk is already %s of this array", SlotName(i)))
		}
		if isParity(i) && d.SizeKB != 0 && !isParity(slot) && (limit == 0 || d.SizeKB < limit) {
			limit = d.SizeKB
		}
	}
	var more []string
	for _, r := range m.Rebuild.each() {
		if (r.Closed && r.Files == "") || s.Slot[r.Slot].ID != r.ID || r.Old == "" || r.Old == r.ID || !c.Same(r.Old) {
			continue
		}
		if r.Slot == slot {
			if !givenUp(a.Lose, slot) {
				return no(fmt.Sprintf("that is the old disk of %s, and the new one isn't certain to have all its files yet. The old one may be the only good copy. Use another disk. If you're sure that you don't need it any more, name %s as lost too", SlotName(slot), SlotName(slot)))
			}
			more = append(more, "The old disk of "+SlotName(slot)+" may be the only good copy of its files. It's given up now")
		} else {
			return no(fmt.Sprintf("that is the old disk of %s, and the files on the new one haven't been checked yet. It may still be needed", SlotName(r.Slot)))
		}
	}
	// Two failed disks at once, with two parity disks.
	for i, d := range s.Slot {
		switch {
		case i == slot || !gone(s, i):
		case m.Was[i] != "" && c.Same(m.Was[i]):
			return no(fmt.Sprintf("that is the old disk of %s, which hasn't been rebuilt yet. It may still be needed", SlotName(i)))
		case d.Status == driver.DiskDisabledNew:
			return no(SlotName(i) + " has a new disk that the array hasn't been started with. Start it first")
		case d.State&valid != 0:
			more = append(more, SlotName(i)+" is missing too. Starting the array gives it up, and then it has to be rebuilt as well, even if you connect it again")
		}
	}
	own := was != "" && c.Same(was)
	if own {
		c.ID = was // exactly as Unraid wrote it
		if fault(s, m, slot) == "" {
			return no("that disk is already " + name + ", and it's in order")
		}
		if old.State&(enabled|valid) == enabled|valid && old.MemberKB == 0 {
			return no(name + " is connected again and the array hasn't been started without it, so nothing has to be rebuilt. Run \"array rescan\"")
		}
	}
	changing := m.Recrypt != nil && m.Recrypt.Slot == slot
	if changing { // a header may be at the end, so of two layouts only the one that fits exactly will do
		limit = old.SizeKB
	}
	lay, err := fit(c, own, old.SizeKB, limit)
	if err != nil && changing {
		return no(m.Recrypt.String() + " hasn't ended. Until then, only a disk of exactly the same size can take its place")
	}
	if err != nil {
		return no(err.Error())
	}
	label := fmt.Sprintf("%s, serial number %s, %s", c.Model, c.Serial, gb(c.Bytes))
	if len(c.Holds) > 0 && !strings.EqualFold(strings.TrimSpace(a.Erase), c.Serial) {
		return no(fmt.Sprintf("the new disk isn't empty. It holds %s. If all of that may be erased, give its serial number (%s) to confirm", strings.Join(c.Holds, ", "), c.Serial))
	}

	holds := "It's empty now"
	if len(c.Holds) > 0 {
		holds = "It now holds " + strings.Join(c.Holds, ", ")
	}
	d := &draft{risks: append(e.advice(c), more...), erases: []string{fmt.Sprintf("Everything on the disk that goes into %s: %s. %s", name, label, holds)}}
	if isParity(slot) {
		d.risks = append(d.risks, name+" is worked out again from all the data disks. No files are on it")
	} else {
		d.risks = append(d.risks, fmt.Sprintf("What is rebuilt: everything on %s, from parity and the other disks", name))
	}
	switch {
	case own:
		d.risks = append(d.risks, "This is the same disk as before. Check its cables and power first, because a fault that comes back stops the rebuild")
	case was != "":
		d.risks = append(d.risks, fmt.Sprintf("The old disk (%s) isn't written to. Keep it as it is until the rebuild is done and the files have been checked: if something goes wrong, it may be the only copy", was))
	}
	if !isParity(slot) {
		why, err := e.stale()
		if err != nil {
			return nil, err
		}
		if why != "" {
			d.risks = append(d.risks, why)
		} else if s.SyncErrors > 0 {
			d.risks = append(d.risks, fmt.Sprintf("The last parity check or rebuild found %d errors. In those places the rebuilt disk may be wrong", s.SyncErrors))
		}
	}
	for _, r := range m.Rebuild.each() {
		if r.Slot == slot || r.Closed || r.Verdict != Good || s.Slot[r.Slot].ID != r.ID {
			continue
		}
		d.risks = append(d.risks, fmt.Sprintf("The files of %s haven't been checked yet after its rebuild. That is now skipped. Start the array and wait for it if this can wait", SlotName(r.Slot)))
	}
	for i, x := range s.Slot {
		if i != slot && x.NumErrors > 0 {
			d.risks = append(d.risks, fmt.Sprintf("%s had %d read or write errors lately. If it can't be read during the rebuild, the rebuild will be incomplete", SlotName(i), x.NumErrors))
		}
	}
	d.risks = append(d.risks, "If this array came from another system, don't start it with that system's old stick afterwards. Its copy of the disk layout will be wrong, and using it could damage data")

	first := step{text: fmt.Sprintf("Start the array once without %s, so that its slot counts as empty, and stop it", name), expect: Stopped}
	if !isParity(slot) {
		first.text = fmt.Sprintf("Start the array once without %s, check that its files can be read from parity, and stop it. Nothing is written to any disk", name)
	}
	first.do = func() error { return e.without(slot, c) }
	prep := fmt.Sprintf("Erase the disk %s and give it one partition for the array", c.Serial)
	if lay.Kind == "" {
		prep = fmt.Sprintf("Keep the partition on the disk %s, which has the right size", c.Serial)
	}
	var member Member
	d.steps = []step{first,
		{text: prep, expect: Stopped, do: func() (err error) {
			if own { // it can't be put back any more once it's erased
				if err := e.keep(func(m *memo) { m.Trial = nil }); err != nil {
					return untouched{err}
				}
			}
			if member, err = e.host.Prepare(c, lay); err == nil && member.SizeKB != lay.KB() {
				err = fmt.Errorf("%w: the new partition has %d KB, not %d", ErrUncertain, member.SizeKB, lay.KB())
			}
			return err
		}},
		{text: "Put it into the array as " + name, expect: Changed, do: func() error {
			s, err := e.place(slot, &member)
			if err != nil {
				return err
			}
			if x := s.Slot[slot]; s.State != driver.ReconDisk || x.Status != driver.DiskDisabledNew || !slices.Contains(targets(s), slot) {
				return fmt.Errorf("%w: it says %s, and %s for %s", ErrUncertain, s.State, x.Status, name)
			}
			return nil
		}},
		{text: "Start the array", do: func() error {
			if err := e.power(driver.ReconDisk); err != nil {
				return err
			}
			return e.with(func(s *driver.Status) error {
				if x := s.Slot[slot]; x.State != enabled|active || x.ID != member.ID || x.SizeKB != member.SizeKB {
					return fmt.Errorf("%w: it didn't accept the disk for %s", ErrUncertain, name)
				}
				return nil
			})
		}},
		{text: "Mount the disks", expect: Started, do: func() error {
			return e.mount(false)
		}},
	}
	all := append(slices.DeleteFunc(targets(s), func(i int) bool { return i == slot }), slot)
	slices.Sort(all)
	d.steps = append(d.steps, rebuilding(e, s, all, lay.KB(), d))
	return d, nil
}

// without starts and stops the array with one slot empty. The driver then forgets
// which disk was there, which it needs to accept the same one again. For a data
// disk this also shows that its files can be read without it. If not, everything
// is put back: no disk has been written to, so the earlier array file still holds.
func (e *Engine) without(slot int, c *Candidate) error {
	s, err := e.g.Status()
	if err != nil {
		return untouched{err}
	}
	file, err := e.g.File()
	if err != nil {
		return untouched{err}
	}
	if now, err := e.host.Find(c.Serial); err != nil {
		return untouched{err}
	} else if err := now.unchanged(c); err != nil {
		return untouched{err}
	}
	before := assigned(s)
	if err := e.keep(func(m *memo) { m.Trial = &Trial{slot, s.Slot[slot].ID, file} }); err != nil {
		return untouched{err}
	}
	e.trying = true
	defer func() { e.trying = false }()
	try := func() error {
		s, err := e.place(slot, nil)
		if err != nil {
			return err
		}
		if s.State != driver.DisableDisk && s.State != driver.Stopped {
			return fmt.Errorf("%w: it says %s", ErrUncertain, s.State)
		}
		if err := e.power(s.State); err != nil {
			return err
		}
		if err := e.mount(true); err != nil {
			return err
		}
		if !isParity(slot) {
			if err := e.with(func(s *driver.Status) error { return e.host.Peek(s, slot) }); err != nil {
				return fmt.Errorf("the files of %s can't be read from parity, and a rebuild would copy that fault exactly. Nothing was changed. Keep every disk as it is until the filesystem has been repaired: %w", SlotName(slot), err)
			}
		}
		return e.off()
	}
	if err = try(); err == nil {
		return nil
	}
	var bad []error
	if s, e2 := e.g.Status(); e2 != nil {
		bad = append(bad, e2)
	} else if s.State == driver.Started {
		bad = append(bad, e.off())
	}
	if errors.Join(bad...) == nil {
		bad = append(bad, e.host.Install(file), e.give(before), e.keep(func(m *memo) { m.Trial = nil }), e.save())
	}
	if e2 := errors.Join(bad...); e2 != nil {
		return fmt.Errorf("%w. The array couldn't be put back as it was: %w", err, e2)
	}
	return untouched{err}
}

// goBack ends a trial that was cut short: the disk that was left out is put back.
func (e *Engine) goBack() error {
	m, err := e.notes()
	if err != nil || m.Trial == nil {
		return err
	}
	s, err := e.g.Status()
	if err != nil {
		return err
	}
	if s.State == driver.Started { // only the daemon was restarted, and the trial still runs
		if err := e.off(); err != nil {
			return err
		}
	}
	if err := e.host.Install(m.Trial.File); err != nil {
		return err
	}
	if err := e.rescan(); err != nil {
		return err
	}
	return errors.Join(e.keep(func(m *memo) { m.Trial = nil }), e.save())
}

// off stops an array that runs without mounted disks.
func (e *Engine) off() error {
	if err := e.with(e.host.Unmount); err != nil {
		return err
	}
	if err := e.g.Stop(); err != nil {
		return err
	}
	return errors.Join(e.edit(func(b *book) { b.Started = false }), e.host.Lock())
}

// unchanged fails unless this is still the drive that was looked at earlier.
func (c *Candidate) unchanged(was *Candidate) error {
	if len(c.Refuse) > 0 {
		return errors.New(strings.Join(c.Refuse, "; "))
	}
	if c.Serial != was.Serial || c.Model != was.Model || c.Bytes != was.Bytes || !slices.Equal(c.Holds, was.Holds) {
		return errors.New("the new disk isn't as it was when the plan was made. Please ask for a new plan")
	}
	return nil
}
