package array

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"arrayinspect/internal/driver"
)

// Outcome says how a parity check ended, or why it hasn't.
type Outcome string

const (
	Ongoing   Outcome = ""
	Parked    Outcome = "parked"    // the array was stopped cleanly; the check can go on later
	Finished  Outcome = "finished"  // every block was compared
	Cancelled Outcome = "cancelled" // someone stopped it for good
	CutShort  Outcome = "cut short" // the power failed or the system crashed
	Broken    Outcome = "broken"    // a disk failed, or the driver gave up
)

// Who started or paused a check.
const (
	ByPerson   = "person"
	BySchedule = "schedule"
	ByPowerCut = "power cut" // the check after the array wasn't stopped cleanly
)

// Session is one stretch of a check.
type Session struct {
	Start  time.Time `json:"start"`
	End    time.Time `json:"end,omitzero"`
	FromKB uint64    `json:"from"`
	ToKB   uint64    `json:"to"`
}

// Check is one parity check, possibly spread over several sessions.
type Check struct {
	Began    time.Time `json:"began"`
	Ended    time.Time `json:"ended,omitzero"`
	By       string    `json:"by"`
	PausedBy string    `json:"pausedBy,omitempty"`
	Correct  bool      `json:"correct,omitempty"`
	Disks    string    `json:"disks"` // fingerprint of the disks and their slots
	SizeKB   uint64    `json:"size"`
	PosKB    uint64    `json:"pos"`
	Errors   int       `json:"errors"`
	Before   int       `json:"before,omitempty"` // errors in sessions the driver has forgotten
	Places   []uint64  `json:"places,omitempty"` // 512-byte sectors from the start of the data; the first 100 or so
	Sessions []Session `json:"sessions"`
	Outcome  Outcome   `json:"outcome,omitempty"`
	Advice   string    `json:"advice,omitempty"`
}

func (c *Check) open() bool { return c.Outcome == Ongoing || c.Outcome == Parked }

// book is what must be remembered across restarts.
type book struct {
	Started bool      `json:"started"`          // the array was started and not stopped cleanly since
	Unclean time.Time `json:"unclean,omitzero"` // when we noticed such a stop; a finished check clears it
	Checks  []Check   `json:"checks"`
	// Marks say what the disks looked like when the array was stopped; see marks.go.
	Marks  map[string]string `json:"marks,omitempty"`
	Marked time.Time         `json:"marked,omitzero"`
}

const keptChecks = 100

func (b *book) last() *Check {
	if len(b.Checks) == 0 {
		return nil
	}
	return &b.Checks[len(b.Checks)-1]
}

// current returns the check that is running or can continue, or nil.
func (b *book) current() *Check {
	if c := b.last(); c != nil && c.open() {
		return c
	}
	return nil
}

// layout identifies the disks and their places. Once it changes, what was
// compared earlier says nothing about the array any more.
func layout(s *driver.Status) string {
	h := sha256.New()
	for i, d := range s.Slot {
		fmt.Fprintf(h, "%d %d %d %q\n", i, d.State, d.SizeKB, d.ID)
	}
	return hex.EncodeToString(h.Sum(nil)[:12])
}

// edit changes the book and stores it. The caller holds the change lock.
func (e *Engine) edit(f func(b *book)) error {
	e.bookMu.Lock()
	defer e.bookMu.Unlock()
	if err := e.loadBook(); err != nil {
		return err
	}
	f(e.book)
	if n := len(e.book.Checks); n > keptChecks {
		e.book.Checks = slices.Clone(e.book.Checks[n-keptChecks:])
	}
	b, err := json.Marshal(e.book)
	if err != nil {
		return err
	}
	return e.host.SetBook(b)
}

func (e *Engine) loadBook() error {
	if e.book != nil {
		return nil
	}
	b, err := e.host.Book()
	if err != nil {
		return err
	}
	k := &book{}
	if b != nil {
		if err := json.Unmarshal(b, k); err != nil {
			// The history is nice to have. But not knowing whether the array was
			// stopped cleanly means assuming the worst.
			k = &book{Unclean: e.Now()}
		}
	}
	e.book = k
	return nil
}

// Checks returns the check history, oldest first, and when an unclean stop was
// noticed that no finished check has covered yet.
func (e *Engine) Checks() ([]Check, time.Time, error) {
	e.bookMu.Lock()
	defer e.bookMu.Unlock()
	if err := e.loadBook(); err != nil {
		return nil, time.Time{}, err
	}
	out := slices.Clone(e.book.Checks)
	for i := range out {
		out[i].Places, out[i].Sessions = slices.Clone(out[i].Places), slices.Clone(out[i].Sessions)
	}
	return out, e.book.Unclean, nil
}

func (e *Engine) current() (*Check, error) {
	cs, _, err := e.Checks()
	if err != nil || len(cs) == 0 || !cs[len(cs)-1].open() {
		return nil, err
	}
	return &cs[len(cs)-1], nil
}

// began is called when the daemon starts, with the driver's state. It notices
// when the array wasn't stopped cleanly. What a check compared before that can't
// be relied on, because writes may have reached some disks and not others.
func (e *Engine) began(s *driver.Status) error {
	return e.edit(func(b *book) {
		if s.State == driver.Started || !b.Started {
			return
		}
		b.Started, b.Unclean, b.Marks = false, e.Now(), nil
		if c := b.current(); c != nil {
			c.Outcome, c.Ended = CutShort, e.Now()
			c.Advice = "The server stopped without warning. The check has to start from the beginning."
		}
	})
}

func (c *Check) note(s *driver.Status, places []uint64) {
	c.PosKB, c.Errors = s.ResyncPosKB, c.Before+s.SyncErrors
	for _, p := range places {
		if !slices.Contains(c.Places, p) {
			c.Places = append(c.Places, p)
		}
	}
	if n := len(c.Sessions); n > 0 {
		c.Sessions[n-1].ToKB = c.PosKB
	}
}

func (c *Check) rest(now time.Time) {
	if n := len(c.Sessions); n > 0 && c.Sessions[n-1].End.IsZero() {
		c.Sessions[n-1].End = now
	}
}

// observe brings the history up to date with the driver. The caller holds the
// change lock, so nothing is being started or stopped meanwhile.
func (e *Engine) observe(s *driver.Status) error {
	if s.State != driver.Started {
		return nil
	}
	c, err := e.current()
	if err != nil {
		return err
	}
	busy := s.Syncing() || s.Paused()
	checking := busy && work(s) == "parity check"
	switch {
	case c == nil && !checking, c != nil && c.Outcome == Parked && !checking:
		return nil
	case (c == nil || c.Outcome == Parked) && s.Paused():
		// Nobody paused a check. A rebuild or clearing was cut short by a write
		// error, and the driver kept its position. Going on from there would check
		// only part of the array.
		return e.g.Halt(false)
	case c == nil || c.Outcome == Parked:
		// The daemon was stopped just after starting this check.
		return e.edit(func(b *book) {
			if p := b.current(); p != nil {
				p.Outcome, p.Ended = Cancelled, e.Now()
			}
			b.Checks = append(b.Checks, Check{Began: time.Unix(s.SyncStart, 0), By: ByPerson, Correct: s.Correcting, Disks: layout(s),
				SizeKB: s.ResyncSizeKB, Sessions: []Session{{Start: time.Unix(s.SyncStart, 0)}}})
		})
	case s.Syncing(): // progress isn't worth a write to the stick
		e.bookMu.Lock()
		e.book.current().note(s, nil)
		e.bookMu.Unlock()
		return nil
	case s.Paused():
		return nil
	}
	places := e.host.ErrorPlaces()
	return e.edit(func(b *book) {
		c := b.current()
		pos := c.PosKB // the driver has forgotten how far it got
		c.note(s, places)
		c.PosKB = pos
		c.Sessions[len(c.Sessions)-1].ToKB = pos
		c.rest(e.Now())
		c.Ended = e.Now()
		if s.SyncExit != 0 {
			c.Outcome = Broken
			c.Advice = "The driver stopped the check before the end. Look at the state of the disks first."
			return
		}
		c.Outcome, c.PosKB = Finished, c.SizeKB
		c.Sessions[len(c.Sessions)-1].ToKB = c.SizeKB
		c.Advice = advice(b, c, s)
		b.Unclean = time.Time{}
	})
}

// advice says what a finished check means.
func advice(b *book, c *Check, s *driver.Status) string {
	var before *Check
	for i := len(b.Checks) - 2; i >= 0 && before == nil; i-- {
		if x := &b.Checks[i]; x.Outcome == Finished && x.Disks == c.Disks {
			before = x
		}
	}
	lost := !b.Unclean.IsZero()
	switch {
	case c.Errors == 0:
		return "Everything matches."
	case c.Correct && lost:
		return "Parity was corrected. Differences are normal after the server stopped without warning."
	case c.Correct:
		return "Parity was corrected. Run another check without correcting: it should find nothing."
	case s.Disabled > 1:
		return "Two disks are out of use, and the driver can report false errors then. Repeat the check."
	case lost:
		return "Differences are normal after the server stopped without warning. Run a check that corrects parity."
	case before == nil || before.Correct || before.Errors == 0:
		return "The cause isn't known. Run the check again without correcting, to see whether the same places differ."
	case before.Errors == c.Errors && slices.Equal(before.Places, c.Places):
		return "The same places differ as last time. If the disks are healthy, run a check that corrects parity."
	}
	return "Other places differ than last time. That points to memory, a cable or a controller. Test those first, and don't correct parity yet."
}

// places finds the blocks that the last session in the kernel's messages named.
func places(messages []string) (out []uint64) {
	for _, m := range messages {
		_, m, ok := strings.Cut(m, "nmd: recovery thread: ")
		if !ok {
			continue
		}
		m, _, _ = strings.Cut(m, "\n")
		if strings.HasSuffix(m, " ...") {
			out = nil // a session begins
		} else if _, at, ok := strings.Cut(m, ", sector="); ok {
			if n, err := strconv.ParseUint(at, 10, 64); err == nil {
				out = append(out, n)
			}
		}
	}
	return out
}

// ---- commands

func planCheck(e *Engine, v View, a Args) (*draft, error) {
	if work(v.Status) != "parity check" {
		return nil, refuse(CmdCheck, "the array needs a "+work(v.Status)+" first")
	}
	if v.Status.ResyncSizeKB == 0 {
		return nil, refuse(CmdCheck, "there is nothing to check")
	}
	old, err := e.current()
	if err != nil {
		return nil, err
	}
	d := &draft{estimate: estimate(v.Status.ResyncSizeKB), steps: []step{{text: "Compare every disk with parity, and change nothing"}}}
	if old != nil {
		d.risks = append(d.risks, fmt.Sprintf("The earlier check, stopped at %d%%, is given up. Use \"parity resume\" to continue it instead", percent(old)))
	}
	if !hasParity(v.Status) {
		d.risks = append(d.risks, "There is no parity to compare with, so this only tests that the disks can be read")
	}
	if a.Correct {
		if v.Status.Invalid > 0 && parityLeft(v.Status) == 0 {
			return nil, refuse(CmdCheck, "parity can't be corrected while it stands in for a missing disk")
		}
		d.steps[0].text = "Compare every disk with parity, and correct parity where it differs"
		d.risks = append(d.risks, "If a data disk returns wrong data, correcting makes parity match that. Check without correcting first if you don't know why there are errors")
	}
	d.steps[0].do = func() error {
		if err := e.g.Check(a.Correct); err != nil {
			return err
		}
		return e.edit(func(b *book) {
			if c := b.current(); c != nil {
				c.Outcome, c.Ended = Cancelled, e.Now()
			}
			b.Checks = append(b.Checks, Check{Began: e.Now(), By: by(a), Correct: a.Correct, Disks: layout(v.Status),
				SizeKB: v.Status.ResyncSizeKB, Sessions: []Session{{Start: e.Now()}}})
		})
	}
	return d, nil
}

func by(a Args) string {
	if a.By == "" {
		return ByPerson
	}
	return a.By
}

func percent(c *Check) int {
	if c.SizeKB == 0 {
		return 0
	}
	return int(c.PosKB * 100 / c.SizeKB)
}

func hasParity(s *driver.Status) bool {
	return s.Slot[driver.SlotP].State&enabled != 0 || s.Slot[driver.SlotQ].State&enabled != 0
}

func planPause(e *Engine, v View, a Args) (*draft, error) {
	if v.Status.ResyncPosKB == 0 {
		return nil, refuse(CmdPause, "it has only just begun, and pausing now would cancel it. Try again in a moment")
	}
	d := &draft{steps: []step{{text: "Pause the " + work(v.Status), do: func() error {
		if err := e.g.Halt(true); err != nil {
			return err
		}
		return e.with(func(s *driver.Status) error { return e.rested(s, by(a), Ongoing) })
	}, expect: Paused}}}
	if work(v.Status) != "parity check" {
		d.risks = []string{"Stopping or restarting the server while it's paused means starting from the beginning"}
	}
	return d, nil
}

// rested notes that the current check has stopped partway.
func (e *Engine) rested(s *driver.Status, who string, o Outcome) error {
	if work(s) != "parity check" {
		return nil
	}
	places := e.host.ErrorPlaces()
	return e.edit(func(b *book) {
		if c := b.current(); c != nil {
			c.note(s, places)
			c.rest(e.Now())
			c.PausedBy, c.Outcome = who, o
			if o == Parked { // the driver forgets its count when the array stops
				c.Before = c.Errors
			}
		}
	})
}

func planResume(e *Engine, v View, a Args) (*draft, error) {
	if v.State == Paused {
		if c, err := e.current(); err != nil {
			return nil, err
		} else if work(v.Status) == "parity check" && (c == nil || c.Outcome != Ongoing) {
			return nil, refuse(CmdResume, "no parity check was paused. Something else was cut short")
		}
		left := v.Status.ResyncSizeKB - min(v.Status.ResyncSizeKB, v.Status.ResyncPosKB)
		return &draft{estimate: estimate(left), steps: []step{{text: "Continue the " + work(v.Status), do: func() error {
			if err := e.g.Resume(); err != nil {
				return err
			}
			if work(v.Status) != "parity check" {
				return nil
			}
			return e.edit(func(b *book) { b.goOn(e.Now()) })
		}}}}, nil
	}
	c, err := e.current()
	if err != nil {
		return nil, err
	}
	if c == nil || c.Outcome != Parked {
		return nil, refuse(CmdResume, "no check was stopped partway")
	}
	if c.Disks != layout(v.Status) || c.SizeKB != v.Status.ResyncSizeKB || work(v.Status) != "parity check" {
		return nil, refuse(CmdResume, "the disks have changed since that check began. Start it from the beginning")
	}
	return &draft{estimate: estimate(c.SizeKB - c.PosKB), steps: []step{{
		text: fmt.Sprintf("Continue the parity check of %s at %d%%", c.Began.Format("2 January 2006"), percent(c)),
		do: func() error {
			if err := e.g.CheckFrom(c.Correct, c.PosKB); err != nil {
				return err
			}
			return e.edit(func(b *book) { b.goOn(e.Now()) })
		}}}}, nil
}

func (b *book) goOn(now time.Time) {
	if c := b.current(); c != nil {
		c.Outcome, c.PausedBy = Ongoing, ""
		c.Sessions = append(c.Sessions, Session{Start: now, FromKB: c.PosKB, ToKB: c.PosKB})
	}
}

func planCancel(e *Engine, v View, _ Args) (*draft, error) {
	give := func() error {
		return e.edit(func(b *book) {
			if c := b.current(); c != nil {
				c.rest(e.Now())
				c.Outcome, c.Ended = Cancelled, e.Now()
			}
		})
	}
	if v.State == Started || v.State == Maintenance {
		c, err := e.current()
		if err != nil {
			return nil, err
		}
		if c == nil || c.Outcome != Parked {
			return nil, refuse(CmdCancel, "no check is running or waiting to continue")
		}
		return &draft{steps: []step{{text: fmt.Sprintf("Give up the parity check that stopped at %d%%", percent(c)), do: give}}}, nil
	}
	expect := Started
	if e.host.Maintenance() {
		expect = Maintenance
	}
	d := &draft{steps: []step{{text: "Cancel the " + work(v.Status), do: func() error {
		// Once it's cancelled, the driver no longer says how far it got.
		if err := e.with(func(s *driver.Status) error { return e.rested(s, "", Ongoing) }); err != nil {
			return untouched{err}
		}
		if err := e.g.Halt(false); err != nil {
			return err
		}
		if work(v.Status) != "parity check" {
			return nil
		}
		return give()
	}, expect: expect}}}
	if work(v.Status) != "parity check" {
		d.risks = append(d.risks, "The "+work(v.Status)+" has to start from the beginning later. Until then the array is less protected")
	}
	return d, nil
}

// park stops a running or paused check just before the array stops, and keeps
// its place. Anything else the driver is doing has to start again later.
func (e *Engine) park() error {
	s, err := e.g.Status()
	if err != nil {
		return err
	}
	if work(s) != "parity check" || !s.Syncing() && !s.Paused() {
		return e.observe(s)
	}
	if s.Syncing() {
		if err := e.observe(s); err != nil { // keeps the position, in case the pause finds nothing to pause
			return err
		}
		if err := e.g.Halt(true); err != nil && !errors.As(err, &untouched{}) {
			return err
		}
		if s, err = e.g.Status(); err != nil {
			return err
		}
	}
	if !s.Paused() && s.SyncExit == 0 { // it ended just then
		return e.observe(s)
	}
	if !s.Paused() { // it had only just begun
		return e.edit(func(b *book) {
			if c := b.current(); c != nil {
				c.rest(e.Now())
				c.Outcome = Parked
			}
		})
	}
	return e.rested(s, e.pausedBy(), Parked)
}

// pausedBy keeps a person's own pause apart from one that only the stop caused.
func (e *Engine) pausedBy() string {
	if c, err := e.current(); err == nil && c != nil {
		return c.PausedBy
	}
	return ""
}

// ---- schedule

// Schedule says when parity checks run by themselves.
type Schedule struct {
	Every   string       `json:"every"` // "off", "week", "month", "quarter" or "year"
	Weekday time.Weekday `json:"weekday,omitempty"`
	Day     int          `json:"day,omitempty"`   // 1 to 31; in shorter months, the last day
	Month   time.Month   `json:"month,omitempty"` // for "year"; for "quarter", the first month
	// The check runs from From to To, in minutes after midnight, and goes on the
	// next night if it isn't finished. If they're equal, it runs until it's done.
	From    int  `json:"from"`
	To      int  `json:"to"`
	Correct bool `json:"correct,omitempty"`
}

func (s Schedule) Valid() error {
	switch s.Every {
	case "off":
		return nil
	case "week":
		if s.Weekday < time.Sunday || s.Weekday > time.Saturday {
			return errors.New("the weekday isn't valid")
		}
	case "year", "quarter":
		if s.Month < 1 || s.Month > 12 {
			return errors.New("the month isn't valid")
		}
		fallthrough
	case "month":
		if s.Day < 1 || s.Day > 31 {
			return errors.New("the day must be 1 to 31")
		}
	default:
		return fmt.Errorf("%q isn't a kind of schedule", s.Every)
	}
	if s.From < 0 || s.From >= 24*60 || s.To < 0 || s.To >= 24*60 {
		return errors.New("the times must be within one day")
	}
	return nil
}

// on reports whether a check should begin on this date.
func (s Schedule) on(y int, m time.Month, d int) bool {
	if s.Every == "week" {
		return time.Date(y, m, d, 12, 0, 0, 0, time.UTC).Weekday() == s.Weekday
	}
	last := time.Date(y, m+1, 0, 12, 0, 0, 0, time.UTC).Day()
	if d != min(s.Day, last) {
		return false
	}
	switch s.Every {
	case "month":
		return true
	case "quarter":
		return (int(m)-int(s.Month)+12)%3 == 0
	case "year":
		return m == s.Month
	}
	return false
}

// Latest returns the most recent time a check should have begun.
func (s Schedule) Latest(now time.Time) (time.Time, bool) {
	if s.Every == "off" || s.Valid() != nil {
		return time.Time{}, false
	}
	for i := 0; i < 367; i++ {
		y, m, d := time.Date(now.Year(), now.Month(), now.Day()-i, 12, 0, 0, 0, now.Location()).Date()
		if at := time.Date(y, m, d, 0, s.From, 0, 0, now.Location()); s.on(y, m, d) && !at.After(now) {
			return at, true
		}
	}
	return time.Time{}, false
}

// Next returns when the next check should begin.
func (s Schedule) Next(now time.Time) (time.Time, bool) {
	if s.Every == "off" || s.Valid() != nil {
		return time.Time{}, false
	}
	for i := 0; i < 368; i++ {
		y, m, d := time.Date(now.Year(), now.Month(), now.Day()+i, 12, 0, 0, 0, now.Location()).Date()
		if at := time.Date(y, m, d, 0, s.From, 0, 0, now.Location()); s.on(y, m, d) && at.After(now) {
			return at, true
		}
	}
	return time.Time{}, false
}

// inWindow reports whether checks may run at this time of day.
func (s Schedule) inWindow(now time.Time) bool {
	t := now.Hour()*60 + now.Minute()
	switch {
	case s.From == s.To:
		return true
	case s.From < s.To:
		return t >= s.From && t < s.To
	}
	return t >= s.From || t < s.To
}

// next decides what the schedule wants now, or returns "". The reason a person
// gave by pausing or cancelling a check is respected until the next date.
func (s Schedule) next(now time.Time, st State, c *Check, last, unclean time.Time, healthy bool) (Command, Args) {
	if !healthy || (st != Started && st != Maintenance && st != Working && st != Paused) {
		return "", Args{}
	}
	due, ok := s.Latest(now)
	fresh := ok && due.After(last) // no check has begun since the last date
	in := s.Every != "off" && s.inWindow(now)
	if c != nil {
		switch {
		case st == Working:
			if c.By == BySchedule && s.Every != "off" && !in {
				return CmdPause, Args{By: BySchedule}
			}
		case c.PausedBy == ByPerson:
			if fresh && in {
				return CmdResume, Args{By: BySchedule}
			}
		case c.By != BySchedule || in:
			return CmdResume, Args{By: BySchedule}
		}
		return "", Args{}
	}
	if st != Started && st != Maintenance {
		return "", Args{}
	}
	if !unclean.IsZero() && !last.After(unclean) {
		return CmdCheck, Args{By: ByPowerCut} // never correcting: that's for a person to decide
	}
	if fresh && in {
		return CmdCheck, Args{By: BySchedule, Correct: s.Correct}
	}
	return "", Args{}
}

// giveUp ends a check that can't go on, because the array has been started with other
// disks since. Otherwise it would stand in the way of every later one.
func (e *Engine) giveUp(v View) error {
	c, err := e.current()
	if err != nil || c == nil || c.Outcome != Parked || (v.State != Started && v.State != Maintenance) || c.Disks == layout(v.Status) {
		return err
	}
	return e.edit(func(b *book) {
		if c := b.current(); c != nil {
			c.Outcome, c.Ended = Broken, e.Now().UTC()
			c.Advice = "The disks of the array changed before this check was finished, so it can't go on. A new one starts from the beginning."
		}
	})
}

// Tick keeps the history up to date and does what the schedule asks for. The
// daemon calls it every few seconds. It returns what it did, if anything.
func (e *Engine) Tick(s Schedule) (Command, error) {
	if !e.change.TryLock() {
		return "", nil
	}
	e.mu.Lock()
	e.expire()
	e.mu.Unlock()
	var err error
	if v := e.View(); v.Status != nil && v.State != Unknown {
		err = errors.Join(e.observe(v.Status), e.judge(), e.welcome(), e.watch())
		err = errors.Join(err, e.giveUp(v))
		e.regain()
		err = errors.Join(err, e.saveChanges(v.Status))
		if e.adrift.Load() == nil {
			if err == nil {
				err = e.endSwap()
			}
			e.goOnRemoving()
			e.goOnSwapping()
			err = errors.Join(err, e.goOnRecrypting(v.Status))
		}
	}
	e.change.Unlock()
	if err != nil {
		return "", err
	}
	later := e.followUp() // it may have to wait, which mustn't hold up the rest
	v := e.View()
	if v.Status == nil || v.Busy {
		return "", later
	}
	m, err := e.notes()
	if err != nil {
		return "", err
	}
	inOrder := healthy(v.Status) && hasParity(v.Status) && len(others(v.Status, m, -1)) == 0 && m.Hold == nil && len(m.Old) == 0
	cs, unclean, err := e.Checks()
	if err != nil {
		return "", err
	}
	var c *Check
	var last time.Time
	if n := len(cs); n > 0 {
		last = cs[n-1].Began
		if cs[n-1].open() {
			c = &cs[n-1]
		}
	}
	cmd, args := s.next(e.Now(), v.State, c, last, unclean, inOrder)
	if cmd == "" || cmd != CmdPause && e.adrift.Load() != nil {
		return "", later
	}
	p, err := e.Plan(cmd, args)
	if err == nil {
		err = e.Confirm(p.Token)
	}
	var no *Refused
	if errors.As(err, &no) && cmd == CmdPause {
		return "", nil // it has only just begun; the next tick will do it
	}
	if err != nil {
		return "", fmt.Errorf("the scheduled %s failed: %w", cmd, err)
	}
	return cmd, later
}

// healthy reports whether every disk of the array works and is up to date. After
// a disk failure, nothing starts by itself until a person has decided what to do.
func healthy(s *driver.Status) bool {
	for _, d := range s.Slot {
		if d.State&active != 0 && d.SizeKB != 0 && d.State != valid|enabled|active {
			return false
		}
	}
	return s.New == 0 && work(s) == "parity check"
}
