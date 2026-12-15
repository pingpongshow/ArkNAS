package array

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"arrayinspect/internal/driver"
	"arrayinspect/internal/superblock"
)

// More than one failed disk. The driver doesn't help here: once parity can't cover
// another failure it doesn't take a failing disk out of use any more. It only counts
// the error, loses the write, and in the end calls the rebuild a success. So the
// daemon watches the counters and stops all writing itself.

// FailureHost is the rest of the computer, as far as failures need it.
type FailureHost interface {
	// ReadOnly makes every mounted disk read-only, and every disk that is mounted
	// later. It fails if something can still write. With false, disks are mounted
	// normally again from now on.
	ReadOnly(s *driver.Status, on bool) error
	Sample(Member) error                                                  // reads places all over a disk
	Examine(s *driver.Status, slot int, pulse func() error) (Exam, error) // see CheckFiles
	Replay(s *driver.Status, slot int) error                              // mounts a disk once, so that its journal is applied
	Repair(s *driver.Status, slot int, fs string, discard bool) error
	Messages() []string           // the kernel's
	Preserve(report []byte) error // keeps a report across a restart
}

// Hold means that nothing may be written to the array, because more disks failed
// than parity covers. It lasts across restarts, until a person ends it.
type Hold struct {
	Kind    string    `json:"kind"`
	Since   time.Time `json:"since"`
	Failing []int     `json:"failing"` // disks that had errors
	Lost    []int     `json:"lost"`    // disks whose contents had to come from parity
	Why     string    `json:"why"`
	Open    string    `json:"open,omitempty"` // what could still write, or other trouble while stopping it
}

const (
	SecondDuringRebuild = "rebuild" // with one parity disk, another disk failed before the rebuild was done
	BeyondParity        = "beyond"  // more failures than parity covers
	TwoCovered          = "two"     // two disks are out, and two parity disks still cover both
)

// Returned is a disk that was put back although the array had been used without it.
type Returned struct {
	ID string    `json:"id"`
	At time.Time `json:"at"`
	// Without are the disks that were given up then. Everything on them has come
	// from parity since, and parity doesn't match the returned disk everywhere.
	Without []int `json:"without,omitempty"`
}

// gone reports whether a slot's contents have to come from parity.
func gone(s *driver.Status, i int) bool {
	d := s.Slot[i]
	return d.State&active != 0 && d.SizeKB != 0 && (d.State&(valid|enabled) != valid|enabled || d.MemberKB == 0)
}

// spare is how many more disks may fail, with these slots lost as well. An empty
// parity slot counts as a failure, as it does for the driver.
func spare(s *driver.Status, slots ...int) int {
	n := 2
	for i, d := range s.Slot {
		if gone(s, i) || slices.Contains(slots, i) || isParity(i) && d.SizeKB == 0 {
			n--
		}
	}
	return n
}

// uncovered lists what keeps a slot from being rebuilt: like others, but a second
// failed disk is all right if two parity disks cover both.
func uncovered(s *driver.Status, m memo, slot int) (bad []string) {
	for i := range s.Slot {
		if f := fault(s, m, i); f != "" && i != slot && (spare(s, slot) < 0 || !gone(s, i)) {
			bad = append(bad, SlotName(i)+" "+f)
		}
	}
	return bad
}

func names(slots []int) string {
	var n []string
	for _, i := range slots {
		n = append(n, SlotName(i))
	}
	if k := len(n); k > 1 {
		return strings.Join(n[:k-1], ", ") + " and " + n[k-1]
	}
	return strings.Join(n, "")
}

// mount mounts the disks of an array that was just started, read-only if nothing may
// be written. From here on the driver's error counters start again.
func (e *Engine) mount(maintenance bool) error {
	e.seen = nil
	m, err := e.notes()
	if err != nil {
		return err
	}
	return e.with(func(s *driver.Status) error {
		if err := e.host.ReadOnly(s, m.Hold != nil); err != nil {
			return err
		}
		back, err := e.mend(s)
		if err != nil {
			return err
		}
		if err := e.host.Mount(s, maintenance); err != nil {
			return err
		}
		if back >= 0 && !maintenance {
			e.host.Widen(s, back) // it's only a little smaller otherwise
		}
		if err != nil || m.Removing == nil || s.Slot[m.Removing.Slot].ID != m.Removing.ID {
			return err
		}
		return e.host.Release(s, m.Removing.Slot) // it may still look as if it had files
	})
}

// held refuses everything that writes while nothing may be written.
func (e *Engine) held(c Command, s *driver.Status) error {
	m, err := e.notes()
	if err != nil {
		return refuse(c, err.Error())
	}
	if len(m.Old) > 0 && len(outdated(s, m)) > 0 && (c == CmdDiskAdd || c == CmdParitySwap) {
		return refuse(c, "a disk that had been taken out was put back, and parity doesn't match it everywhere yet")
	}
	if m.Hold == nil {
		return nil
	}
	switch c {
	case CmdStatus, CmdSwitchBack, CmdSettle, CmdRescan, CmdStart, CmdStartMaintenance, CmdStop, CmdPause, CmdCancel,
		CmdDiskRestore, CmdDiskCheck, CmdDiskTest, CmdDiskTestStop, CmdAllowWrites,
		CmdUnlock, CmdLock, CmdDiskClearStop, CmdDiskRemoveStop, CmdParitySwapStop:
		return nil
	}
	return refuse(c, "nothing may be written to the array now. "+m.Hold.Why+" Once the cause has been found, \"array allow-writes\" ends this")
}

// watch notices when disks fail that parity doesn't cover, and then stops all
// writing. The daemon's clock calls it. e.change must be held.
func (e *Engine) watch() error {
	s, err := e.g.Status()
	if err != nil {
		return err
	}
	before := e.seen
	e.seen = s
	if s.State != driver.Started {
		e.seen = nil
		return nil
	}
	m, err := e.notes()
	if err != nil {
		return err
	}
	if m.Hold != nil {
		return e.enforce(s)
	}
	if err := e.caughtUp(s, m); err != nil {
		return err
	}
	if h := verdict(before, s, m); h != nil {
		h.Since = e.Now().UTC()
		return e.hold(s, h)
	}
	return nil
}

// verdict decides whether writing has to stop. before is the status at the last look,
// or nil if the daemon was restarted.
func verdict(before, s *driver.Status, m memo) *Hold {
	r := m.Rebuild
	running := r != nil && r.Verdict == Running && (s.Syncing() || s.Paused())
	// One that has ended badly since the last look, and that the driver calls a success.
	ended := r != nil && !r.Held && slices.ContainsFunc(r.each(), func(r *Rebuild) bool {
		return r.Verdict == Doubtful && s.Slot[r.Slot].ID == r.ID && s.Slot[r.Slot].State&valid != 0
	})
	h := &Hold{Kind: BeyondParity}
	parity := 0
	for i, d := range s.Slot {
		if isParity(i) && d.SizeKB != 0 {
			parity++
		}
		rebuilt := ended && slices.ContainsFunc(r.each(), func(r *Rebuild) bool { return r.Slot == i })
		if gone(s, i) || rebuilt {
			h.Lost = append(h.Lost, i)
			continue
		}
		if d.State&active == 0 || d.SizeKB == 0 {
			continue
		}
		from := uint64(0)
		if running || ended {
			from = r.Others[i]
		}
		if before != nil && !ended {
			from = before.Slot[i].NumErrors
		}
		if d.NumErrors > from {
			h.Failing = append(h.Failing, i)
		}
	}
	missing := (running || ended) && s.SyncErrors > 0
	if !missing && (len(h.Failing) == 0 || ended || spare(s) > 0) {
		return nil
	}
	begun := slices.ContainsFunc(r.each(), func(r *Rebuild) bool { // also one that a restart cut short
		return r.Verdict != Good && slices.Contains(h.Lost, r.Slot) && s.Slot[r.Slot].ID == r.ID
	})
	if parity == 1 && begun {
		h.Kind = SecondDuringRebuild
	}
	what := "A disk couldn't be read or written"
	if len(h.Failing) > 0 {
		what = fmt.Sprintf("Reading or writing failed on %s", names(h.Failing))
	}
	switch {
	case len(h.Lost) == 0:
		h.Why = what + ", and the array has no parity to stand in for it."
	case begun:
		h.Why = fmt.Sprintf("%s before the rebuild of %s was done.", what, names(h.Lost))
		if missing {
			h.Why += fmt.Sprintf(" %d blocks couldn't be worked out.", s.SyncErrors)
		}
	default:
		h.Why = fmt.Sprintf("%s while the contents of %s had to come from parity.", what, names(h.Lost))
	}
	return h
}

// cmdHold is in the journal only. Nobody can ask for it.
const cmdHold Command = "array hold"

// hold stops all writing. It's noted first, so that after a power cut at any moment
// the array comes back read-only. Trouble on the way doesn't end it: the next look
// tries again.
func (e *Engine) hold(s *driver.Status, h *Hold) error {
	var trouble []string
	steps := []step{
		{text: "Note that nothing may be written to the array any more", do: func() error {
			return e.keep(func(m *memo) {
				m.Hold = h
				if m.Rebuild != nil {
					m.Rebuild.Held = true
				}
			})
		}},
		{text: "Stop the " + work(s), do: func() error {
			now, err := e.g.Status()
			if err != nil {
				return err
			}
			if work(now) == "parity check" {
				err = e.park()
			} else if now.Syncing() || now.Paused() {
				err = e.g.Halt(false)
			}
			if err != nil && !errors.As(err, &untouched{}) {
				return err
			}
			return e.judge()
		}},
		{text: "Make every disk read-only", do: func() error { return e.with(e.enforce) }},
		{text: "Keep the array file and a report", do: func() error {
			f, err := e.g.File()
			if err == nil && f != nil {
				err = e.host.Keep(f)
			}
			var d []byte
			if err == nil {
				d, err = e.Diagnostics()
			}
			if err == nil {
				err = e.host.Preserve(d)
			}
			if err != nil {
				trouble = append(trouble, "The report couldn't be kept: "+err.Error())
			}
			return nil
		}},
	}
	if !s.Syncing() && !s.Paused() {
		steps = slices.Delete(steps, 1, 2)
	}
	e.mu.Lock()
	cut := e.j.Unfinished() != nil || e.j.broken != nil
	e.mu.Unlock()
	var err error
	if cut { // an earlier change wasn't looked into, but this can't wait for that
		for _, x := range steps {
			err = errors.Join(err, x.do())
		}
	} else {
		err = e.run(&pending{basis: fingerprint(s), Plan: Plan{Command: cmdHold}, draft: draft{steps: steps}})
		if err != nil { // even if nothing can be stored, writing has to end now
			for _, x := range steps {
				if e := x.do(); e != nil && !strings.Contains(err.Error(), e.Error()) {
					err = errors.Join(err, e)
				}
			}
		}
	}
	if len(trouble) > 0 {
		err = errors.Join(err, errors.New(strings.Join(trouble, "; ")))
	}
	return err
}

// enforce makes sure that nothing can write while nothing may be written. A program
// that was writing may make that impossible at first.
func (e *Engine) enforce(s *driver.Status) error {
	m, err := e.notes()
	if err != nil || m.Hold == nil || s.State != driver.Started {
		return err
	}
	open := ""
	if err := e.host.ReadOnly(s, true); err != nil {
		open = shorten(err.Error())
	}
	if open == m.Hold.Open {
		return nil
	}
	return e.keep(func(m *memo) { m.Hold.Open = open })
}

// ---- what to do

// Option is one way on.
type Option struct {
	Command Command // "" if it isn't a command
	Args    Args
	Text    string
	Best    bool
}

// Recovery explains a failure of several disks.
type Recovery struct {
	Kind       string
	Text       string
	Safe       []int // data disks whose files are complete, whatever happens to the others
	FromParity []int // data disks whose files can only be read as far as parity allows
	Doubtful   []int // data disks that had errors
	Options    []Option
}

// former is the disk that was in a slot before the one that is, or was, being
// rebuilt. It's "" if nobody knows, or if the rebuild wrote over that very disk.
func former(s *driver.Status, m memo, slot int) string {
	old := m.Was[slot]
	for _, r := range m.Rebuild.each() {
		if r.Slot == slot && r.Old != "" && (r.Verdict != Good || s.Slot[slot].ID == r.ID) {
			old = r.Old
			if r.ID == r.Old {
				return ""
			}
		}
	}
	d := s.Slot[slot]
	if old == d.ID && d.State&enabled != 0 { // it's the one that is there now
		return ""
	}
	return old
}

func (e *Engine) recovery(v View) *Recovery {
	s := v.Status
	if s == nil {
		return nil
	}
	m, err := e.notes()
	if err != nil {
		return nil
	}
	var lost []int
	for i := range s.Slot {
		if gone(s, i) {
			lost = append(lost, i)
		}
	}
	r := &Recovery{}
	failing := []int{}
	switch {
	case m.Hold != nil:
		r.Kind, failing = m.Hold.Kind, m.Hold.Failing
		for _, i := range m.Hold.Lost { // also one the driver takes for rebuilt
			if !slices.Contains(lost, i) && fault(s, m, i) != "" {
				lost = append(lost, i)
			}
		}
	case len(lost) > 0 && spare(s) < 0:
		r.Kind = BeyondParity
	case len(lost) > 1:
		r.Kind = TwoCovered
	default:
		return nil
	}
	for i, d := range s.Slot {
		_, old := m.Old[i]
		switch {
		case isParity(i) || d.State&active == 0 || d.SizeKB == 0:
		case slices.Contains(lost, i):
			r.FromParity = append(r.FromParity, i)
		case slices.Contains(failing, i):
			r.Doubtful = append(r.Doubtful, i)
		case old && len(outdated(s, m)) > 0:
		default:
			r.Safe = append(r.Safe, i)
		}
	}
	if r.Kind == TwoCovered {
		e.both(s, m, r, lost)
		return r
	}
	var t []string
	if h := m.Hold; h != nil {
		t = append(t, h.Why, "Nothing is written to the array any more, and no rebuild is started.")
		if h.Open != "" {
			t = append(t, "But that isn't complete yet: "+h.Open+".")
		}
	} else {
		t = append(t, fmt.Sprintf("The contents of %s would have to come from parity, and there isn't enough of it.", names(lost)))
	}
	if len(r.Safe) > 0 {
		t = append(t, fmt.Sprintf("The files on %s are safe: they are complete on their own disks.", names(r.Safe)))
	}
	if len(r.Doubtful) > 0 {
		t = append(t, fmt.Sprintf("The files on %s can be read except where the disk itself fails.", names(r.Doubtful)))
	}
	if len(r.FromParity) > 0 {
		t = append(t, fmt.Sprintf("The files on %s can be read only where all the other disks can be read.", names(r.FromParity)))
	}
	t = append(t, "Keep every disk that was ever in the array, and don't format anything.")
	r.Text = strings.Join(t, " ")

	cables := Option{Command: CmdAllowWrites, Best: true, Text: "First look for a simple cause. Cables, power and controllers fail more often than two disks at once. " +
		"Stop the array, switch the server off, and check or change the cables" + of(failing) + ". Then start the server again. "}
	if m.Hold != nil {
		cables.Text += "If every disk can be read, \"array allow-writes\" ends the read-only state, and the rebuild can begin again"
	} else {
		cables.Command = CmdRescan
		cables.Text += "If every disk is found, the array can be started as before"
	}
	r.Options = []Option{cables}
	for _, i := range lost {
		if id := former(s, m, i); id != "" {
			r.Options = append(r.Options, Option{Command: CmdDiskRestore, Args: Args{Slot: SlotName(i), Disk: id},
				Text: fmt.Sprintf("If that doesn't help, try the original disk of %s (%s). It may still be readable, but what was written since it was taken out is missing on it", SlotName(i), id)})
		}
	}
	r.Options = append(r.Options, Option{Text: "Copy what matters most to another place, beginning with the disks that had errors. Reading changes nothing"},
		Option{Text: "Save the diagnostics before you ask someone for help"})
	return r
}

func of(slots []int) string {
	if len(slots) == 0 {
		return ""
	}
	return " of " + names(slots)
}

func about(d time.Duration) string {
	if d < time.Minute {
		return "less than a minute"
	}
	return fmt.Sprintf("about %d h %d min", int(d.Hours()), int(d.Minutes())%60)
}

// nearly is how far a rebuild must be, in percent, to finish it before replacing a
// second disk. Finishing has the array without reserve only for the time that is
// left, and one new disk is enough for now. Doing both at once saves one complete
// pass over every disk.
const nearly = 50

// both advises about two failed disks that two parity disks cover.
func (e *Engine) both(s *driver.Status, m memo, r *Recovery, lost []int) {
	r.Text = fmt.Sprintf("%s are out of use, and two parity disks cover both. All files can be used, but the next disk that fails loses data.", names(lost))
	if len(r.Safe) > 0 {
		r.Text += fmt.Sprintf(" The files on %s don't depend on that.", names(r.Safe))
	}
	waiting := targets(s)
	var rest []int
	for _, i := range lost {
		if !slices.Contains(waiting, i) {
			rest = append(rest, i)
		}
	}
	if len(rest) == 0 { // both are being rebuilt, or can be
		if !s.Syncing() && !s.Paused() {
			r.Options = []Option{{Command: CmdDiskRebuild, Best: true, Text: "Rebuild both disks together"}}
		}
		return
	}
	if len(waiting) == 1 && work(s) == "rebuild" && (s.Syncing() || s.Paused()) && s.ResyncSizeKB > 0 {
		done := int(s.ResyncPosKB * 100 / s.ResyncSizeKB)
		left, full := estimate(s.ResyncSizeKB-min(s.ResyncSizeKB, s.ResyncPosKB)), estimate(s.ResyncSizeKB)
		finish := Option{Text: fmt.Sprintf("Let the rebuild of %s finish (%d%% is done, %s to go), then stop the array and replace %s. "+
			"After that the array can survive one more failure while %s is rebuilt, and you need only one new disk at a time",
			names(waiting), done, about(left), names(rest), names(rest))}
		together := Option{Command: CmdStop, Text: fmt.Sprintf("Stop the array now, replace %s, and rebuild both disks together. "+
			"That reads every disk once (%s) instead of one and a bit times, but the array has no reserve until the end, and you need the new disk now", names(rest), about(full))}
		if done >= nearly {
			finish.Best = true
			finish.Text += ". Recommended, because the rebuild is more than half done"
			r.Options = []Option{finish, together}
		} else {
			together.Best = true
			together.Text += ". Recommended, because the rebuild is less than half done"
			r.Options = []Option{together, finish}
		}
		return
	}
	for n, i := range rest {
		o := Option{Command: CmdDiskReplace, Args: Args{Slot: SlotName(i)}, Best: n == 0, Text: fmt.Sprintf("Replace %s.", SlotName(i))}
		if len(rest) > 1 {
			o.Text += " It's rebuilt at once. If you have two new disks, stop the array soon after that, replace the other one as well, and both are rebuilt together"
		} else if len(waiting) > 0 {
			o.Text += fmt.Sprintf(" %s is then rebuilt at the same time", names(waiting))
		}
		r.Options = append(r.Options, o)
	}
}

// ---- ending it

func planAllowWrites(e *Engine, v View, _ Args) (*draft, error) {
	m, err := e.notes()
	if err != nil {
		return nil, refuse(CmdAllowWrites, err.Error())
	}
	if m.Hold == nil {
		return nil, refuse(CmdAllowWrites, "writing isn't stopped")
	}
	d := &draft{risks: []string{"Why writing was stopped: " + m.Hold.Why + " If the cause is still there, files will be lost. Continue only if you found it, for example a loose cable"}}
	for _, f := range outdated(v.Status, m) {
		d.risks = append(d.risks, f.Text)
		d.risks = append(d.risks, "Once something has been written, this can't be taken back")
	}
	for _, r := range m.Rebuild.each() {
		if s := v.Status.Slot[r.Slot]; r.Verdict == Doubtful && s.ID == r.ID && s.State&valid != 0 {
			d.risks = append(d.risks, fmt.Sprintf("The rebuild of %s was incomplete. Run \"disk replace\" for it before you start the array, not afterwards", SlotName(r.Slot)))
		}
	}
	if len(targets(v.Status)) > 0 {
		d.risks = append(d.risks, fmt.Sprintf("The next start begins the rebuild of %s again", names(targets(v.Status))))
	}
	d.steps = []step{{text: "Read places all over every disk. Only if that works, allow writing again", do: func() error {
		s, err := e.g.Status()
		if err != nil {
			return untouched{err}
		}
		for i, x := range assigned(s) {
			if err := e.host.Sample(x); err != nil {
				return untouched{fmt.Errorf("%s still can't be read, so writing stays stopped: %w", SlotName(i), err)}
			}
		}
		return e.keep(func(m *memo) { m.Hold = nil })
	}}}
	return d, nil
}

// ---- the original disk

// outdated lists the disks that were put back and whose neighbours don't match yet.
func outdated(s *driver.Status, m memo) (out []Fault) {
	for _, i := range slices.Sorted(maps.Keys(m.Old)) {
		d, o := s.Slot[i], m.Old[i]
		if d.ID != o.ID || d.State&valid == 0 {
			continue
		}
		f := Fault{Slot: i, ID: d.ID, Text: fmt.Sprintf("%s (%s) was put back on %s and is out of date. ", SlotName(i), d.ID, o.At.Format("2 January 2006"))}
		if isParity(i) {
			f.Text += "It doesn't match what was written to the other disks after it was taken out"
		} else {
			f.Text += "What was written to it after it was taken out is missing"
		}
		f.Text += ", and anything worked out from parity can be wrong in the same places. "
		if len(o.Without) > 0 {
			f.Text += fmt.Sprintf("That includes everything on %s, where files can be wrong without any error message. ", names(o.Without))
		}
		f.Text += "Check your files. When every disk is in order again, a parity check that corrects parity ends this"
		out = append(out, f)
	}
	return out
}

// caughtUp forgets about returned disks once a complete check made or found every
// disk and parity in agreement.
func (e *Engine) caughtUp(s *driver.Status, m memo) error {
	if len(m.Old) == 0 || s.Syncing() || s.Paused() {
		return nil
	}
	cs, _, err := e.Checks()
	if err != nil || len(cs) == 0 {
		return err
	}
	c := cs[len(cs)-1]
	if c.Outcome != Finished || !c.Correct && c.Errors > 0 || c.Disks != layout(s) || !healthy(s) {
		return nil
	}
	return e.keep(func(m *memo) {
		maps.DeleteFunc(m.Old, func(_ int, o Returned) bool { return c.Began.After(o.At) })
	})
}

// planRestore puts the original disk back into a slot whose contents can't be worked
// out any more, because another disk failed. The driver can't do that: it wants to
// rebuild every disk it once gave up on. So the array file is changed to say that the
// disk was never gone. That isn't true, and the daemon remembers it.
func planRestore(e *Engine, v View, a Args) (*draft, error) {
	no := func(why ...string) (*draft, error) { return nil, refuse(CmdDiskRestore, why...) }
	slot, err := ParseSlot(a.Slot)
	if err != nil {
		return no(err.Error())
	}
	m, err := e.notes()
	if err != nil {
		return no(err.Error())
	}
	s, name := v.Status, SlotName(slot)
	d := s.Slot[slot]
	if d.State&active == 0 || d.SizeKB == 0 {
		return no(name + " isn't in use")
	}
	if m.Hold == nil && s.State != driver.TooManyMissing {
		return no("this is only for when parity can't work out the contents of a disk any more. Use \"disk replace\", which loses nothing")
	}
	if !gone(s, slot) && fault(s, m, slot) == "" {
		return no(name + " is in order")
	}
	if d.State&(valid|enabled) == valid|enabled && d.MemberKB == 0 {
		return no(name + " still belongs to the array. Connect it and run \"array rescan\"")
	}
	old := former(s, m, slot)
	if old == "" {
		return no("the original disk of " + name + " isn't known, or the rebuild wrote over it")
	}
	if a.Disk == "" {
		return no("say which disk to put back, by its serial number. The original was " + old)
	}
	c, err := e.host.Find(a.Disk)
	if err != nil {
		return nil, err
	}
	if !c.Same(old) {
		return no(fmt.Sprintf("that isn't the original disk of %s, which was %s", name, old))
	}
	if len(c.Refuse) > 0 {
		return no(c.Refuse...)
	}
	if c.Current == nil {
		return no("the disk doesn't have the single partition that it had in the array")
	}
	back := &restore{slot: slot, id: old, kb: c.Current.KB(), disk: c}
	lost, kept := 0, []int{}
	for i, x := range s.Slot {
		switch {
		case i == slot:
		case isParity(i) && x.SizeKB == 0, gone(s, i):
			lost++
			if x.State&valid != 0 {
				back.without = append(back.without, i)
			}
		case x.State&active != 0 && x.SizeKB != 0:
			if x.MemberID != x.ID || x.MemberKB != x.SizeKB {
				return no(SlotName(i) + " isn't the disk that belongs there")
			}
			if m.Hold != nil && slices.Contains(m.Hold.Failing, i) {
				if e.host.Sample(assigned(s)[i]) != nil {
					lost++
					back.without = append(back.without, i)
					continue
				}
				kept = append(kept, i)
			}
		}
	}
	if lost > 2 {
		return no(fmt.Sprintf("even with that disk there would be too many failures: %s can't be read", names(back.without)))
	}
	n := &draft{erases: []string{fmt.Sprintf("What was written to %s after %s was taken out. Parity can no longer supply that completely", name, old)}}
	if isParity(slot) {
		n.erases = []string{fmt.Sprintf("Nothing is erased. But %s doesn't know what was written to the array after it was taken out", old)}
	}
	if d.MemberKB != 0 && d.MemberID != old {
		n.risks = append(n.risks, fmt.Sprintf("The new disk (%s) leaves the array. Nothing on it is changed, so keep it: what was rebuilt so far is on it", d.MemberID))
	}
	n.risks = append(n.risks, fmt.Sprintf("%s is out of date. If the array was used without it, then in the places that were written since, parity doesn't match it", old))
	if len(back.without) > 0 {
		n.risks = append(n.risks, fmt.Sprintf("%s can't be read and is given up. Its contents will come from parity, and they are wrong in those same places. Files there can be wrong without any error message, and its filesystem may need a repair", names(back.without)))
	}
	if len(kept) > 0 {
		n.risks = append(n.risks, fmt.Sprintf("%s had errors but can be read now, so it stays in the array. If it can't be read later, its contents come from parity and can be wrong in those places", names(kept)))
	}
	n.risks = append(n.risks, "The array can only be read afterwards, and is shown as out of date. Check your files and copy what matters before you allow writing again")
	n.steps = []step{
		{text: fmt.Sprintf("Put %s back as %s, start the array without mounting it, check that its files can be read, and stop it. Nothing is written to any disk", old, name), expect: Stopped,
			do: func() error { return e.putBack(back) }},
		{text: "Start the array", do: func() error { return e.power(driver.Stopped) }},
		{text: "Mount the disks so that they can only be read", expect: Started, do: func() error { return e.mount(false) }},
	}
	return n, nil
}

type restore struct {
	slot    int
	id      string
	kb      uint64
	disk    *Candidate
	without []int // disks that are given up, because they can't be read
}

// putBack changes the array file and shows that the array works with it. If not,
// everything is as it was, because no disk has been written to.
func (e *Engine) putBack(r *restore) error {
	s, err := e.g.Status()
	if err != nil {
		return untouched{err}
	}
	file, err := e.g.File()
	if err != nil {
		return untouched{err}
	}
	if now, err := e.host.Find(r.disk.Serial); err != nil {
		return untouched{err}
	} else if err := now.unchanged(r.disk); err != nil {
		return untouched{err}
	}
	sb, err := superblock.Parse(file)
	if err != nil {
		return untouched{err}
	}
	x := &sb.Disks[r.slot]
	x.State, x.SizeKB, x.ID = valid|enabled|active, r.kb, r.id
	was, err := e.notes()
	if err != nil {
		return untouched{err}
	}
	// Noted before anything else, so that the array is never taken for a good one.
	if err := e.keep(func(m *memo) {
		if m.Hold == nil {
			m.Hold = &Hold{Kind: BeyondParity, Since: e.Now().UTC(), Failing: r.without, Lost: []int{r.slot},
				Why: fmt.Sprintf("The contents of %s couldn't be worked out from parity.", SlotName(r.slot))}
		}
		if m.Old == nil {
			m.Old = map[int]Returned{}
		}
		m.Old[r.slot] = Returned{r.id, e.Now().UTC(), r.without}
	}); err != nil {
		return untouched{err}
	}
	before := assigned(s)
	try := func() error {
		if err := e.host.Install(sb.Encode()); err != nil {
			return err
		}
		m, err := e.host.Members()
		if err != nil {
			return err
		}
		for _, i := range r.without {
			delete(m, i)
		}
		if m[r.slot].ID != r.id || m[r.slot].SizeKB != r.kb {
			return fmt.Errorf("%w: %s isn't recognised as %s", ErrUncertain, r.id, SlotName(r.slot))
		}
		if err := e.host.Sample(m[r.slot]); err != nil {
			return fmt.Errorf("the original disk can't be read: %w", err)
		}
		if err := e.give(m); err != nil {
			return err
		}
		s, err := e.g.Status()
		if err != nil {
			return err
		}
		if s.State != driver.Stopped && s.State != driver.DisableDisk {
			return fmt.Errorf("%w: it says %s", ErrUncertain, s.State)
		}
		for i, d := range s.Slot {
			if d.State&valid != 0 && d.MemberKB == 0 && !slices.Contains(r.without, i) {
				return fmt.Errorf("%w: %s is missing", ErrUncertain, SlotName(i))
			}
		}
		if err := e.power(s.State); err != nil {
			return err
		}
		if err := e.mount(true); err != nil {
			return err
		}
		if !isParity(r.slot) {
			if err := e.with(func(s *driver.Status) error { return e.host.Peek(s, r.slot) }); err != nil {
				return fmt.Errorf("the files on the original disk can't be read: %w", err)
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
		bad = append(bad, e.host.Install(file), e.give(before), e.keep(func(m *memo) { m.Hold, m.Old = was.Hold, was.Old }))
	}
	if e2 := errors.Join(bad...); e2 != nil {
		return fmt.Errorf("%w. The array couldn't be put back as it was: %w", err, e2)
	}
	return untouched{fmt.Errorf("%w. Everything is as it was", err)}
}
