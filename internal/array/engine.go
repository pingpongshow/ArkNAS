package array

import (
	"cmp"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"arrayinspect/internal/driver"
	"arrayinspect/internal/health"
)

// PlanLife is how long a plan may wait for confirmation.
const PlanLife = 10 * time.Minute

// Args are a command's choices.
type Args struct {
	Correct bool     `json:"correct,omitempty"` // a parity check may rewrite parity
	By      string   `json:"by,omitempty"`      // "" for a person, or what asked for it
	From    string   `json:"from,omitempty"`    // a copy of the Unraid stick's config folder
	Slot    string   `json:"slot,omitempty"`    // such as "disk 1" or "parity 2"
	Disk    string   `json:"disk,omitempty"`    // the new disk's serial number
	FS      string   `json:"fs,omitempty"`      // the filesystem for a new disk
	Erase   string   `json:"erase,omitempty"`   // the same serial number again, if what is on the disk may be lost
	Places  []Place  `json:"places,omitempty"`  // a whole new layout
	Lose    []string `json:"lose,omitempty"`    // slots whose files may be lost with it
	Trust   bool     `json:"trust,omitempty"`   // parity is right already
	Key     Secret   `json:"-"`                 // never written anywhere
	NewKey  Secret   `json:"-"`
	Test    string   `json:"test,omitempty"`    // "short" or "extended"
	Discard bool     `json:"discard,omitempty"` // a repair may throw away a filesystem's journal
}

// Plan is what a person sees before confirming.
type Plan struct {
	Token   string
	Command Command
	Args    Args
	Steps   []string
	Erases  []string // what will be lost
	Risks   []string
	// Estimate is a rough duration, or zero if it takes only moments.
	Estimate time.Duration
	Expires  time.Time
}

// step is one action. Do must check its own result; Expect is checked as well.
type step struct {
	text   string
	do     func() error
	expect State // "" if the step doesn't change the state
}

type draft struct {
	steps         []step
	erases, risks []string
	estimate      time.Duration
}

type pending struct {
	Plan
	draft
	state State
	basis string
	gist  string // see Engine.gist
	stale bool   // something was changed since
}

// Host is the rest of the computer, as far as the array needs it. It gets the
// driver's status from here and never reads it, because that is safe only
// through the guard.
type Host interface {
	Members() (map[int]Member, error)               // the array's disks that are connected now
	Maintenance() bool                              // started without mounting the disks
	Mount(s *driver.Status, maintenance bool) error // after the array starts
	Unmount(*driver.Status) error                   // before it stops; fails if something is in use
	Keep(arrayFile []byte) error                    // stores a copy of the array file before a change
	Install(arrayFile []byte) error                 // replaces the array file; nil removes it
	Save() error                                    // makes sure the array file would survive a power cut
	Unlock(devices []string) error                  // lets the driver write to the array's disks, and nobody else
	Lock() error                                    // makes them read-only again
	Inspect(dir string) (*Offer, error)
	Book() ([]byte, error) // what SetBook stored, or nil
	SetBook([]byte) error
	// Marks say what the start of each data disk looks like, as far as it can be read.
	Marks(*driver.Status) map[int]string
	ErrorPlaces() []uint64 // sectors the last session of a check complained about
	Disks(*driver.Status) []DiskInfo
	DiskHost
	AddHost
	FailureHost
	LayoutHost
	CryptHost
	RecryptHost
	HealthHost
}

// Offer is an Unraid array that could be imported.
type Offer struct {
	File     []byte
	Problems []string // any of these rules the import out
	Warnings []string
	Disks    int
}

// DiskInfo is what people see of a data disk while the array is started.
type DiskInfo struct {
	Slot   int
	Where  string // folder it's mounted at, or ""
	FS     string
	Detail string  // why it isn't mounted
	Vault  bool    // encrypted
	Kind   Ailment // why, as far as that is known without a check
	// Emulated means that the disk is out of use and its contents come from parity.
	Emulated bool
}

// Engine carries out changes.
type Engine struct {
	room *int  // how many blocks the driver was told to keep in memory; nil if it has to be told
	fast *bool // how the driver was told to write; nil if it has to be told
	g    *Guard
	j    *Journal
	host Host
	Now  func() time.Time
	// Patience is how long a request waits for the daemon's regular work.
	Patience time.Duration
	command  Command     // that is being carried out
	calm     atomic.Bool // and it may go on without the boot stick

	change sync.Mutex // held while a change runs: only one at a time
	mu     sync.Mutex // guards the rest
	busy   bool
	plans  map[string]*pending

	bookMu sync.Mutex
	book   *book // nil until it's read
	memo   *memo
	jobs   sync.WaitGroup         // disks being cleared, emptied or copied
	active map[string]bool        // which of those run; see background
	spawn  func(func())           // starts them; tests run them at once
	quiet  atomic.Bool            // work on the array's own disks has to wait
	adrift atomic.Pointer[Adrift] // the stick can't be written
	saved  string                 // the array's fingerprint when its file was last stored
	trying bool                   // a disk is left out of the array for a moment; see Trial. Guarded by change
	// Learn is called with a new key before any disk gets it. It may be nil.
	Learn func(Secret) error
	// More adds what other parts of the daemon do with drives, and their alerts. It may be nil.
	More func(*health.Use)
	// Reopen finds the journal's place again after the stick failed. If it's nil, the same place is tried.
	Reopen func() (Device, error)
	seen   *driver.Status // at the last look for failures; see watch

	recrypting atomic.Pointer[Recrypt] // with its progress
	retried    time.Time               // when that was begun again after an error. Guarded by change

	missed   string // the drives that were connected when one was missing; see waits
	missedAt time.Time
	looking  atomic.Pointer[Command] // what is checking a filesystem, which may take hours
	yield    atomic.Bool             // and it should make way for something else
	leaving  atomic.Bool             // the daemon is ending
	filesAt  map[int]time.Time       // when checking a rebuilt disk's files failed, by slot
}

// NewEngine starts with the journal of the previous run.
func NewEngine(g *Guard, j *Journal, h Host) *Engine {
	return &Engine{spawn: func(f func()) { go f() }, g: g, j: j, host: h, Now: time.Now, Patience: 20 * time.Second, plans: map[string]*pending{}}
}

// View is the array at one moment. Reading it is always allowed.
type View struct {
	State  State
	Busy   bool // a change is being carried out right now
	Status *driver.Status
	Err    error // why the state is unknown
	// Faults lists every disk that isn't in order, and what that means.
	Faults   []Fault
	Rebuild  *Rebuild  // the latest one, if any
	Adding   *Adding   // the latest new disk, if any
	Wipes    []Wipe    // disks outside the array that are or were cleared
	Removing *Removing // the disk that is being emptied, if any
	Swap     *Swap     // the parity disk that is being copied, if any
	Recrypt  *Recrypt  // the disk whose encryption is being added or taken away, if any
	Adrift   *Adrift   // the boot stick can't be written
	// Recovery says what to do when more than one disk has failed, or is nil.
	Recovery *Recovery
	// Laid says that a new layout waits to be started, which is all that starting does while
	// there is no array.
	Laid bool
}

func (e *Engine) View() View {
	e.mu.Lock()
	v := View{Busy: e.busy}
	cut := e.j.Unfinished() != nil
	e.mu.Unlock()
	v.Status, v.Err = e.g.Status()
	switch {
	case v.Err != nil:
		v.State = Unknown
	case cut && !v.Busy:
		v.State = Unsettled
	default:
		v.State = Classify(v.Status, e.host.Maintenance())
	}
	v.Faults, v.Rebuild = e.faults(v.Status)
	v.Faults = append(v.Faults, e.news(v.Status)...)
	v.Faults = append(v.Faults, e.layoutNews(v.Status)...)
	v.Faults = append(v.Faults, e.sealed(v.Status)...)
	if m, err := e.notes(); err == nil {
		v.Adding, v.Removing, v.Swap = m.Adding, m.Removing, m.Swap
		if v.Recrypt = m.Recrypt; v.Recrypt != nil {
			if r := e.recrypting.Load(); r != nil && r.Began.Equal(v.Recrypt.Began) {
				v.Recrypt = r
			}
		}
		for _, id := range slices.Sorted(maps.Keys(m.Wipes)) {
			v.Wipes = append(v.Wipes, *m.Wipes[id])
		}
	}
	v.Adrift = e.adrift.Load()
	v.Recovery = e.recovery(v)
	if v.State == Empty {
		p, err := e.awaiting()
		v.Laid = err == nil && p != nil
	}
	return v
}

// Disks lists the array's data disks and where they are mounted.
func (e *Engine) Disks() ([]DiskInfo, error) {
	s, err := e.g.Status()
	if err != nil {
		return nil, err
	}
	return e.explained(s, e.host.Disks(s)), nil
}

// with passes the driver's status to a step that needs it.
func (e *Engine) with(f func(*driver.Status) error) error {
	s, err := e.g.Status()
	if err != nil {
		return err
	}
	return f(s)
}

// take gets the right to change something. The daemon's own regular look after the
// array holds it for moments, and so does making a plan, so it waits for those. If a
// change is being carried out, it gives up sooner: most take only moments, such as when
// the schedule has just begun a check.
func (e *Engine) take(c Command) bool {
	began := time.Now()
	e.ask(c)
	for !e.change.TryLock() {
		e.mu.Lock()
		busy := e.busy
		e.mu.Unlock()
		if e.looking.Load() != nil && e.yield.Load() { // it ends in a moment
			busy = false
		}
		if t := time.Since(began); t >= e.Patience || busy && t > 3*time.Second {
			return false
		}
		time.Sleep(10 * time.Millisecond)
	}
	return true
}

// Boot prepares the driver when the daemon starts. It gives the driver the disks
// that are connected, which changes nothing on them, and leaves the array stopped.
// If the daemon was only restarted and the array is running, it keeps running.
func (e *Engine) Boot() error {
	if !e.take("") {
		return ErrBusy
	}
	defer e.change.Unlock()
	s, err := e.g.Status()
	if err != nil { // not loaded yet
		if err := e.g.load(); err != nil {
			return err
		}
		if s, err = e.g.Status(); err != nil {
			return err
		}
	}
	if err := e.began(s); err != nil {
		return err
	}
	if err := e.settleLayout(); err != nil {
		return err
	}
	e.judge() // before the driver forgets what it wrote
	e.welcome()
	e.goOnWiping()
	if s.State == driver.Started {
		return errors.Join(e.host.Unlock(given(s)), e.enforce(s)) // take hold of the disks again
	}
	if err := e.rescan(); err != nil {
		return err
	}
	return e.goOnSwapping()
}

// give hands the driver exactly these disks.
func (e *Engine) give(m map[int]Member) error {
	var parts []string
	for _, x := range m {
		parts = append(parts, x.Device)
	}
	// The driver insists on opening the disks for writing, although it writes
	// nothing until the array starts. They're locked again straight afterwards.
	err := e.host.Unlock(parts)
	if err == nil {
		err = e.g.Assign(m)
	}
	return errors.Join(err, e.host.Lock())
}

// given lists the devices the driver has.
func given(s *driver.Status) (parts []string) {
	for _, d := range s.Slot {
		if d.MemberKB != 0 {
			parts = append(parts, d.MemberName)
		}
	}
	return parts
}

// fingerprint covers everything that would make an earlier plan wrong. It leaves
// out counters and progress, which change all the time.
func fingerprint(s *driver.Status) string {
	h := sha256.New()
	fmt.Fprintln(h, s.Super, s.State, s.Events, s.Width, s.Action, s.Syncing(), s.Paused())
	for _, d := range s.Slot {
		fmt.Fprintf(h, "%d %d %q %q %q %q %d %d\n", d.State, d.SizeKB, d.ID, d.Status, d.MemberName, d.MemberID, d.MemberKB, d.MemberOffset)
	}
	return hex.EncodeToString(h.Sum(nil)[:12])
}

var (
	ErrBusy    = errors.New("another change is running")
	ErrToken   = errors.New("this plan isn't known. It may have been used already")
	ErrExpired = errors.New("this plan is too old. Please ask for a new one")
	ErrMoved   = errors.New("the array has changed since this plan was made. Please ask for a new one")
	// ErrNotBuilt marks commands that later phase 2 tasks will add.
	ErrNotBuilt = errors.New("this command isn't built yet")
	ErrReading  = errors.New("this command only reads, so it needs no plan")
)

// Plan checks a command and says what it would do. Nothing is changed.
func (e *Engine) Plan(c Command, a Args) (*Plan, error) {
	if !e.take(c) {
		return nil, ErrBusy
	}
	defer e.change.Unlock()
	// Its own copies, because they are wiped when the plan is of no use any more.
	a.Key, a.NewKey = slices.Clone(a.Key), slices.Clone(a.NewKey)
	v := e.View()
	if err := e.permit(c, v.State); err != nil {
		return nil, err
	}
	if c == CmdStatus {
		return nil, ErrReading
	}
	if v.Status != nil && !v.Status.Syncing() && !v.Status.Paused() {
		e.observe(v.Status) // a check may have ended just now
	}
	e.judge()
	e.welcome()
	if err := e.settleLayout(); err != nil {
		return nil, err
	}
	if err := e.swapped(c); err != nil {
		return nil, err
	}
	if err := e.doubt(c, a, v.Status); err != nil {
		return nil, err
	}
	build := builders[c]
	if build == nil {
		return nil, fmt.Errorf("%q: %w", string(c), ErrNotBuilt)
	}
	d, err := build(e, v, a)
	if err != nil {
		return nil, err
	}
	if len(d.steps) == 0 || len(d.steps) > maxSteps {
		return nil, fmt.Errorf("%q has %d steps", string(c), len(d.steps))
	}
	var t [16]byte
	if _, err := rand.Read(t[:]); err != nil {
		return nil, err
	}
	p := &pending{draft: *d, state: v.State, basis: fingerprint(v.Status), gist: e.gist(), Plan: Plan{Token: hex.EncodeToString(t[:]), Command: c, Args: a,
		Erases: d.erases, Risks: d.risks, Estimate: d.estimate, Expires: e.Now().Add(PlanLife)}}
	for _, s := range d.steps {
		p.Steps = append(p.Steps, s.text)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.expire()
	e.plans[p.Token] = p
	out := p.Plan
	return &out, nil
}

// expire forgets old plans, and any keys in them. e.mu must be held.
func (e *Engine) expire() {
	for k, p := range e.plans {
		if e.Now().After(p.Expires) {
			p.Args.Key.Wipe()
			p.Args.NewKey.Wipe()
			delete(e.plans, k)
		}
	}
}

// Planned says which command a token stands for, if it can still be confirmed.
func (e *Engine) Planned(token string) (Command, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	switch p := e.plans[token]; {
	case p == nil:
		return "", ErrToken
	case e.Now().After(p.Expires):
		return "", ErrExpired
	case p.stale:
		return "", ErrMoved
	default:
		return p.Command, nil
	}
}

// Confirm carries out a plan. A token works once.
func (e *Engine) Confirm(token string) error {
	c, _ := e.Planned(token)
	if !e.take(c) {
		return ErrBusy
	}
	defer e.change.Unlock()
	e.mu.Lock()
	p := e.plans[token]
	delete(e.plans, token)
	e.mu.Unlock()
	if p == nil {
		return ErrToken
	}
	if e.Now().After(p.Expires) {
		return ErrExpired
	}
	v := e.View()
	if p.stale || v.State != p.state || v.Status == nil || fingerprint(v.Status) != p.basis || e.gist() != p.gist {
		return ErrMoved
	}
	if err := e.permit(p.Command, v.State); err != nil {
		return err
	}
	// Writing may have been stopped since the plan was made.
	if err := e.held(p.Command, v.Status); err != nil {
		return err
	}
	if p.Command == CmdSettle { // not a change of its own: it closes the earlier one
		e.outdate()
		for _, s := range p.steps {
			if err := s.do(); err != nil {
				return err
			}
		}
		return nil
	}
	e.judge()
	e.welcome()
	if err := e.backup(v.Status); err != nil {
		return err
	}
	return e.run(p)
}

// backup keeps what is needed to understand or undo a change.
func (e *Engine) backup(s *driver.Status) error {
	if err := e.noteDisks(s); err != nil {
		return err
	}
	if f, err := e.g.File(); err != nil {
		return fmt.Errorf("the array file can't be read: %w", err)
	} else if f != nil {
		if err := e.host.Keep(f); err != nil {
			return fmt.Errorf("the array file can't be backed up: %w", err)
		}
	}
	return nil
}

func (e *Engine) note(r Record) (Record, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	r.Time = e.Now()
	out, err := e.j.Add(r)
	if err != nil && e.j.broken == nil {
		return out, err // the record itself is at fault, not the stick
	}
	if err != nil {
		e.lose(err)
		if c := cmp.Or(r.Command, e.command); slices.Contains(stickless, c) || r.Kind == Settled {
			return e.j.Add(r) // in memory only, from now on
		}
	}
	return out, err
}

// outdate ends every plan that was made before a change. The driver's status alone
// doesn't show every change: a new layout, for example, is only in the notes.
func (e *Engine) outdate() {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, p := range e.plans {
		p.stale = true
		p.Args.Key.Wipe()
		p.Args.NewKey.Wipe()
	}
}

// gist covers what the notes say about the layout and the work on disks, without
// progress. Jobs change it while no command is running.
func (e *Engine) gist() string {
	m, err := e.notes()
	if err != nil {
		return "unknown"
	}
	h := sha256.New()
	p := func(x ...any) { fmt.Fprintf(h, "%q\n", fmt.Sprintln(x...)) }
	if n := m.New; n != nil {
		p("new", n.Made, n.Trust, len(n.Slots))
	}
	if o := m.Earlier; o != nil {
		p("earlier", o.Made, o.Written)
	}
	if a := m.Adding; a != nil {
		p("adding", a.Slot, a.ID, a.Closed)
	}
	if r := m.Removing; r != nil {
		p("removing", r.Slot, r.ID, r.Done)
	}
	if w := m.Swap; w != nil {
		p("swap", w.Slot, w.Parity, w.NewID, w.Done)
	}
	if r := m.Recrypt; r != nil {
		p("recrypt", r.Slot, r.What, r.Stage)
	}
	for _, r := range m.Rebuild.each() {
		p("rebuild", r.Slot, r.ID, r.Old, r.Verdict, r.Closed)
	}
	p(m.Hold != nil, m.Fresh)
	return hex.EncodeToString(h.Sum(nil)[:12])
}

func (e *Engine) run(p *pending) error {
	e.outdate()
	e.setBusy(p.Command)
	defer e.setBusy("")
	args := p.Args
	args.Places = nil // too long for a record, and it's in the notes
	first, err := e.note(Record{Kind: Begin, Command: p.Command, Args: args})
	if err != nil {
		return err
	}
	op := first.Op
	before := p.basis
	if err := e.unmark(p.Command); err != nil {
		return err
	}
	for i, s := range p.steps {
		// If this can't be written, the step isn't done either.
		if _, err := e.note(Record{Op: op, Kind: Doing, Step: i + 1, Text: s.text, Before: before, Expect: s.expect}); err != nil {
			return err
		}
		err := s.do()
		if err == nil {
			err = e.save()
		}
		v := e.View()
		if err == nil && v.Err != nil {
			err = v.Err
		}
		if err == nil && s.expect != "" && v.State != s.expect {
			err = fmt.Errorf("%w: the array is %s, not %s", ErrUncertain, v.State, s.expect)
		}
		now := ""
		if v.Status != nil {
			now = fingerprint(v.Status)
		}
		if err != nil {
			kind := Stuck
			if i == 0 && (now == p.basis || errors.As(err, &untouched{})) {
				kind = Failed
			}
			_, e2 := e.note(Record{Op: op, Kind: kind, Step: i + 1, Text: shorten(err.Error())})
			return errors.Join(fmt.Errorf("step %d (%s): %w", i+1, s.text, err), e2)
		}
		if _, err := e.note(Record{Op: op, Kind: Did, Step: i + 1}); err != nil {
			return err
		}
		before = now
	}
	_, err = e.note(Record{Op: op, Kind: Done})
	return err
}

// shorten keeps an error message small enough for one journal record.
func shorten(s string) string {
	const most = 500 // even if every character needs escaping
	if len(s) > most {
		return s[:most]
	}
	return s
}

func (e *Engine) setBusy(c Command) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.busy, e.command = c != "", c
	e.calm.Store(slices.Contains(stickless, c))
}

// History returns the journal, oldest first.
func (e *Engine) History() []Record {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.j.Records()
}

// Finding says in plain words what is known about a change that was cut short.
func (e *Engine) Finding() string {
	e.mu.Lock()
	recs := e.j.Unfinished()
	e.mu.Unlock()
	if recs == nil {
		return ""
	}
	s, err := e.g.Status()
	if err != nil {
		return "The array driver can't be read: " + err.Error()
	}
	return explain(recs, s, Classify(s, e.host.Maintenance()))
}

func explain(recs []Record, s *driver.Status, state State) string {
	first, last := recs[0], recs[len(recs)-1]
	head := fmt.Sprintf("%q was cut short on %s. ", string(first.Command), first.Time.Format("2 January 2006, 15:04 MST"))
	if first.Kind != Begin {
		head = "A change was cut short, and its beginning is no longer in the journal. "
	}
	tail := fmt.Sprintf(" The array is now %s.", state)
	switch last.Kind {
	case Begin:
		return head + "Nothing had been done yet." + tail
	case Did:
		return head + fmt.Sprintf("Step %d finished. Nothing after it was started.", last.Step) + tail
	case Stuck:
		return head + fmt.Sprintf("Step %d failed: %s.", last.Step, last.Text) + tail
	}
	what := fmt.Sprintf("Step %d (%s) ", last.Step, last.Text)
	switch {
	case last.Before == fingerprint(s):
		return head + what + "had no effect." + tail
	case last.Expect != "" && last.Expect == state:
		return head + what + "seems to have finished, but that wasn't confirmed." + tail
	}
	return head + what + "was started. It isn't known how far it got." + tail
}
