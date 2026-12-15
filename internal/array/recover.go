package array

import (
	"fmt"
	"slices"
	"time"

	"arrayinspect/internal/driver"
)

// passing are commands that only change what the array is doing right now. If one is
// cut short, nothing about the disks is in doubt, so nobody has to look into it.
var passing = []Command{CmdStart, CmdStartMaintenance, CmdStop, CmdRescan, CmdCheck, CmdPause, CmdResume, CmdCancel, CmdUnlock, CmdLock, CmdDiskCheck}

// stickless are the commands that are safe while the boot stick can't be written. They
// make the array quieter. After a power cut, the older settings on the stick are
// still right about every disk.
var stickless = []Command{CmdStatus, CmdSwitchBack, CmdSettle, CmdStop, CmdPause, CmdCancel, CmdUnlock, CmdLock, CmdDiskCheck, CmdDiskClearStop, CmdDiskRemoveStop, CmdDiskTest, CmdDiskTestStop}

// Recover goes on after the daemon or the whole computer stopped in the middle of
// something. Boot must have run. restarted says that the computer was started anew.
// With autostart the array starts if every disk is in order. A change that may have
// left something half done isn't touched: the array waits for a person. It returns
// what people should know, or "".
func (e *Engine) Recover(restarted, autostart bool) (string, error) {
	news, cut, err := e.close(restarted)
	if err != nil {
		return news, err
	}
	v := e.View()
	if v.State == Unsettled {
		return e.Finding() + " Nothing starts by itself until someone has looked into it with \"array settle\".", nil
	}
	if v.Err != nil {
		return news, v.Err
	}
	// Only the daemon was restarted, perhaps between starting the array and mounting
	// the disks, or between unmounting and stopping.
	if v.Status.State == driver.Started && cut != "" {
		if !e.take("") {
			return news, ErrBusy
		}
		err := e.mount(cut == CmdStartMaintenance || e.host.Maintenance())
		e.change.Unlock()
		return news, err
	}
	if !restarted || !autostart || v.Status.State == driver.Started || v.State == Empty {
		return news, nil
	}
	if v.State != Stopped { // a disk is missing or different
		return join(news, "The array wasn't started, because "+because[v.State]+"."), nil
	}
	p, err := e.Plan(CmdStart, Args{By: "startup"})
	if err == nil && (len(p.Erases) > 0 || len(p.Risks) > 0) {
		return join(news, "The array wasn't started by itself, because someone has to decide about this first: "+join(append(p.Erases, p.Risks...)...)), nil
	}
	if err == nil {
		err = e.Confirm(p.Token)
	}
	if err != nil {
		return news, fmt.Errorf("the array couldn't be started: %w", err)
	}
	return news, nil
}

// close ends the journal's record of a change that was cut short, if that is safe.
func (e *Engine) close(restarted bool) (news string, c Command, err error) {
	if !e.take("") {
		return "", "", ErrBusy
	}
	defer e.change.Unlock()
	e.mu.Lock()
	recs := e.j.Unfinished()
	e.mu.Unlock()
	if recs == nil {
		return "", "", nil
	}
	first, last := recs[0], recs[len(recs)-1]
	if first.Kind != Begin {
		return "", "", nil
	}
	harmless := slices.Contains(passing, first.Command) && (restarted || last.Kind != Stuck)
	if !harmless && last.Kind != Begin { // with only a beginning, no step was started
		return "", "", nil
	}
	news = e.Finding()
	if _, err := e.note(Record{Op: first.Op, Kind: Settled, Text: shorten("by itself: " + news)}); err != nil {
		return "", "", err
	}
	return news, first.Command, nil
}

func join(s ...string) (out string) {
	for _, x := range s {
		if x != "" && out != "" {
			out += " "
		}
		out += x
	}
	return out
}

// ---- when the boot stick can't be written

// Adrift describes that the boot stick can't be written.
type Adrift struct {
	Since time.Time
	Why   string
}

func (a *Adrift) String() string {
	return "The boot stick can't be written, so the settings are only in memory (" + a.Why + "). The array goes on working. Don't restart the server before its settings have been saved elsewhere. " +
		"Until the stick works again or is replaced, only stopping and pausing is possible"
}

// save stores the settings on the stick. While that isn't possible, they stay in
// memory, and the few commands that are still allowed go on without it.
func (e *Engine) save() error {
	if e.adrift.Load() != nil {
		return nil
	}
	err := e.host.Save()
	if err != nil {
		e.lose(err)
		if e.calm.Load() {
			return nil
		}
	}
	return err
}

func (e *Engine) lose(err error) {
	e.adrift.CompareAndSwap(nil, &Adrift{Since: e.Now().UTC(), Why: err.Error()})
}

// permit refuses what would need the stick.
func (e *Engine) permit(c Command, s State) error {
	if err := Permit(c, s); err != nil {
		return err
	}
	if a := e.adrift.Load(); a != nil && !slices.Contains(stickless, c) {
		return refuse(c, "the boot stick can't be written. If the power failed now, the server would come back with settings that no longer fit the disks")
	}
	return nil
}

// regain tries the stick again. e.change must be held.
func (e *Engine) regain() {
	if e.adrift.Load() == nil || e.host.Save() != nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.j.broken != nil {
		d := e.j.d
		if e.Reopen != nil {
			var err error
			if d, err = e.Reopen(); err != nil {
				return
			}
		}
		if e.j.Move(d) != nil {
			return
		}
	}
	e.adrift.Store(nil)
}

// saveChanges stores the driver's array file soon after the driver changed it by
// itself. Otherwise a disk that failed just before a power cut would count as good
// afterwards, although its contents are old. e.change must be held.
func (e *Engine) saveChanges(s *driver.Status) error {
	now := fingerprint(s)
	if e.saved == now {
		return nil
	}
	if err := e.save(); err != nil {
		return err
	}
	e.saved = now
	return nil
}

// Move goes on with the same records at another place.
func (j *Journal) Move(d Device) error {
	was := j.d
	j.d = d
	for _, r := range j.recs {
		b, err := encode(r)
		for c := 0; c < 2 && err == nil; c++ {
			err = j.put(c, r.Seq, b)
		}
		if err != nil {
			j.d = was
			return err
		}
	}
	j.broken = nil
	return nil
}
