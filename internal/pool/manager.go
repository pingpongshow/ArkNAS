package pool

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/BurntSushi/toml"

	"arrayinspect/internal/disk"
	"arrayinspect/internal/health"
	"arrayinspect/internal/luks"
	"arrayinspect/internal/match"
	"arrayinspect/internal/unraidcfg"
)

// Command is something a person can ask for.
type Command string

const (
	CmdImport Command = "pool import"
	CmdOpen   Command = "pool open"
	CmdClose  Command = "pool close"
	CmdForget Command = "pool forget"
)

// Commands lists them all.
func Commands() []Command {
	return []Command{CmdImport, CmdOpen, CmdClose, CmdForget, CmdCreate, CmdAdd, CmdReplace, CmdRemove, CmdConvert, CmdScrub, CmdScrubStop, CmdTrim, CmdKey, CmdHeader, CmdEncrypt, CmdDecrypt, CmdMove, CmdMoveStop}
}

// Args are a command's choices.
type Args struct {
	Name     string
	From     string // a copy of the Unraid stick's config folder
	Degraded bool   // open it although a drive is missing
	Force    bool   // although it wasn't closed properly by the system that used it last
	Key      luks.Secret
	NewKey   luks.Secret

	// For changing which drives a pool has:
	FS, Profile string
	Disks       []string // serial numbers of the new drives
	Erase       []string // those again whose contents may be lost
	Old         string   // the drive that leaves
}

// Plan is what a person sees before confirming.
type Plan struct {
	Token    string
	Command  Command
	Steps    []string
	Erases   []string
	Risks    []string
	Estimate time.Duration
	Expires  time.Time
}

// PlanLife is how long a plan can be confirmed.
const PlanLife = 10 * time.Minute

var (
	ErrBusy    = errors.New("another change is running")
	ErrToken   = errors.New("this plan isn't known. It may have been used already")
	ErrExpired = errors.New("this plan is too old. Please ask for a new one")
	ErrMoved   = errors.New("the pools have changed since this plan was made. Please ask for a new one")
)

// Refused explains why a command isn't possible now.
type Refused struct {
	Command Command
	Reason  string
}

func (r *Refused) Error() string { return fmt.Sprintf("%q isn't possible: %s", r.Command, r.Reason) }

// Host is the computer, as far as pools need it.
type Host interface {
	// Drives reads what is on every drive that could belong to a pool.
	Drives() ([]Drive, func(), error)
	Connected() string // changes whenever a drive comes, goes, or joins the array; it reads no drive
	Config(dir string) ([]unraidcfg.Pool, error)
	// Peek opens a pool without changing one byte of its drives, and Close ends that.
	Peek(p *Pool, degraded bool) (*View, error)
	Close(p *Pool) error
	// Unlock opens encrypted devices, and Lock forgets their keys.
	Unlock(p *Pool, key luks.Secret, ro bool) error
	Lock(p *Pool) error
	// Open makes a pool usable at /mnt/NAME. Its notes say what isn't as it should be.
	Open(p *Pool, degraded, force bool) (notes []string, err error)
	Shut(p *Pool) error           // closes it cleanly; fails if something is in use
	Where(p *Pool) string         // the folder of an open pool, or ""
	Usage(p *Pool) (*View, error) // of an open one, without waking its drives
	Ours(p *Pool) bool            // this computer was the last to use it
	Load() ([]Saved, error)

	Find(serial string) (*Blank, error)
	// Erase gives a drive one partition, encrypted if there is a key. It can be written then.
	Erase(b *Blank, key luks.Secret) (Device, error)
	Make(p *Pool) error                        // a new filesystem on its devices
	Fits(p *Pool, key luks.Secret) error       // is it the key of this pool?
	Number(p *Pool, d *Device) (string, error) // see Change.Device; d is nil for the missing one
	// Begin starts the next part of a change of an open pool, and doesn't wait for its end.
	Begin(p *Pool, c *Change) error
	Progress(p *Pool, c *Change) (Progress, error)
	Watch(p *Pool) Condition // how an open pool is
	// Opens tries a key on one drive.
	Opens(d Device, key luks.Secret) error
	AddKey(d Device, old, new luks.Secret) error
	DropKey(d Device, key luks.Secret) error
	Header(d Device) ([]byte, error)
	// PutHeader tries a header on a drive, and returns what is inside and how to write it.
	PutHeader(id string, header []byte, key luks.Secret) (fs string, put func() error, err error)
	Room(p *Pool) Room   // how full it is
	Scrub(p *Pool) error // begins one, and doesn't wait for its end
	ScrubStop(p *Pool) error
	Pass(p *Pool) (Pass, error)
	// For adding or taking away encryption; see recrypt.go.
	Shrink(p *Pool) error // of an open pool, so that there is room for headers
	Grow(p *Pool) error
	Save(p *Pool, c *Change) error // of a closed one: keeps what Turn overwrites
	Turn(p *Pool, c *Change, key luks.Secret) error
	Undo(drives []string, c *Change) error
	Work(p *Pool, c *Change, key luks.Secret) error // begins the long part, and doesn't wait for it
	Clean(p *Pool) error                            // removes what remains on a closed one
	Fit(p *Pool) error                              // is there room for headers in a ZFS pool?
	Renew(p *Pool, c *Change, key luks.Secret) error
	Rest(p *Pool, id string) bool                  // does old data stay in the free space of a drive after Renew?
	Clear(p *Pool, ids []string) (Progress, error) // overwrites the free space of these drives. Failed: the pool isn't whole
	Fill(p *Pool, c *Change, key luks.Secret) error
	Forget(p *Pool) error // resets the counts of errors
	CanTrim(p *Pool) bool
	Hide(on bool)                 // don't tell encrypted drives which space is free
	Hidden(p *Pool) bool          // encryption keeps its SSDs from being told
	Trim(p *Pool) error           // begins it
	Rejoin(p *Pool) error         // uses a drive again that was away for a while, if that is safe
	End(p *Pool, c *Change) error // what remains to be done when it's complete
	// For moving an XFS pool to another drive; see move.go. Begin and Progress do the copying
	// while it's open. Finish copies once more from a folder, and waits for the end. Unmove
	// stops the copying, and lets go of the new drive.
	Finish(p *Pool, c *Change, from string) error
	Unmove(p *Pool, c *Change) error
	Store([]Saved) error // must survive a power cut when it returns
}

// View is what is seen in an open pool.
type View struct {
	Root        string // the folder with its contents
	Bytes, Used uint64
	Profile     string
	Folders     []string // at the top
	State       string   // in the filesystem's own words, if it says one
}

// Room is how full an open pool is.
type Room struct {
	Bytes, Used uint64
	Tight       bool // Btrfs has no room left for its own records
}

// Saved is a pool in our own settings.
type Saved struct {
	Name    string       `toml:"name"`
	FS      string       `toml:"filesystem"`
	Profile string       `toml:"profile,omitempty"`
	UUID    string       `toml:"uuid"`
	Vault   bool         `toml:"encrypted,omitempty"`
	Start   bool         `toml:"open_at_start"`
	Drives  []SavedDrive `toml:"drive"`
	Change  *Change      `toml:"change,omitempty"`
	Since   time.Time    `toml:"since,omitempty"` // when it came here
	Scrub   *Scrub       `toml:"scrub,omitempty"`
	Trimmed time.Time    `toml:"trimmed,omitempty"`
}

type SavedDrive struct {
	ID   string `toml:"id"`
	Role string `toml:"role,omitempty"`
}

// known turns the settings into the form that Arrange compares with the drives.
func known(ss []Saved) (out []unraidcfg.Pool) {
	for _, s := range ss {
		by := map[string][]string{}
		for _, d := range s.Drives {
			by[d.Role] = append(by[d.Role], d.ID)
		}
		fs := s.FS
		if s.Vault {
			fs = "luks:" + fs
		}
		for _, role := range slices.Sorted(maps.Keys(by)) {
			c := unraidcfg.Pool{Name: s.Name, FSType: fs, Profile: s.Profile, UUID: s.UUID, DiskIDs: by[role]}
			if role != "" {
				c.Name += "~" + role
			}
			out = append(out, c)
		}
	}
	return out
}

func saved(p *Pool) Saved {
	s := Saved{Name: p.Name, FS: p.FS, Profile: p.Profile, UUID: p.UUID, Vault: p.Vault, Start: true}
	for _, d := range p.Devices {
		s.Drives = append(s.Drives, SavedDrive{d.ID, d.Role})
	}
	return s
}

// newly is a pool that has just come here. Its first scrub is due after the usual time.
func (m *Manager) newly(p *Pool) Saved {
	s := saved(p)
	s.Since = m.Now().UTC().Truncate(time.Second)
	return s
}

// strays locks encrypted drives that no pool uses. A crash may have left them unlocked.
func (m *Manager) strays() error {
	ds, end, err := m.h.Drives()
	if err != nil {
		return err
	}
	var out []Device
	for _, d := range ds {
		for _, x := range d.On {
			if !x.Vault || x.Info.Type == "luks" || slices.ContainsFunc(m.pools, func(p Pool) bool {
				return m.h.Where(&p) != "" && slices.ContainsFunc(p.Devices, func(y Device) bool { return y.Node == x.Node })
			}) || slices.ContainsFunc(m.saved, func(s Saved) bool { // it's about to join
				return s.Change != nil && slices.ContainsFunc(append([]string{s.Change.Old}, s.Change.New...), func(id string) bool {
					return id != "" && len(match.Find(id, []*disk.Disk{d.Disk})) > 0
				})
			}) {
				continue
			}
			out = append(out, x)
		}
	}
	end()
	if len(out) == 0 {
		return nil
	}
	return m.h.Lock(&Pool{Devices: out})
}

type step struct {
	text string
	do   func() error
}

type pending struct {
	Plan
	key   luks.Secret
	steps []step
	basis string
	pool  string
}

// Manager carries out changes of pools, one at a time.
type Manager struct {
	h   Host
	Now func() time.Time
	// Learn is called with a new key before any drive gets it. It may be nil.
	Learn func(luks.Secret) error
	// Limit tells ZFS how much of the memory it may use. It may be nil.
	Limit func(percent int)
	// Past keeps what was done with the pools. It may be nil.
	Past *Past

	change   sync.Mutex // held while something changes
	mu       sync.Mutex // guards the rest
	plans    map[string]*pending
	saved    []Saved
	pools    []Pool              // as last read
	seen     string              // what was connected then
	joined   string              // what was connected when pools were last offered drives that came back
	busy     string              // the pool that a change is about
	fault    error               // the settings can't be read
	progress map[string]Progress // of changes
	away     map[string]bool     // pools that were closed for the last step of a change
	allow    string              // an old drive of a pool that takes its own place
	state    map[string]Condition
	care     Care
	pass     map[string]Pass
	asked    map[string]bool // ZFS pools whose last scrub was looked up. m.change guards it
	use      map[string]Room
	full     map[string]health.Level // the last alert about space
	shut     map[string]bool         // closed on purpose
	held     map[string]luks.Secret  // keys of pools whose drives are being encrypted in turn
	said     map[string]string       // why a pool isn't open, or what isn't in order
}

func New(h Host) *Manager {
	return &Manager{h: h, Now: time.Now, plans: map[string]*pending{}, said: map[string]string{}, held: map[string]luks.Secret{}, progress: map[string]Progress{}, away: map[string]bool{}, state: map[string]Condition{}, shut: map[string]bool{}, care: Usual, pass: map[string]Pass{}, asked: map[string]bool{}, use: map[string]Room{}, full: map[string]health.Level{}}
}

// Status is a pool as people see it.
type Status struct {
	Pool
	Where    string // the folder, if it's open
	Use      *View  // if it's open
	Start    bool   // it's opened when the server starts
	Why      string // why it isn't open, or what isn't in order
	Busy     bool
	Change   *Change // what is being done with its drives
	Progress Progress
	Condition
	Scrub *Scrub // the last one, or the one that runs
	Pass  Pass
}

// stale reports whether a drive came or went since the drives were last read.
func (m *Manager) stale() bool {
	now := m.h.Connected()
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.seen != now
}

// List shows every pool. It reads drives only if one was connected since the last time.
func (m *Manager) List() ([]Status, error) {
	if m.stale() && m.change.TryLock() {
		err := m.look()
		m.change.Unlock()
		if err != nil {
			return nil, err
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Status{}
	for _, p := range m.pools {
		s := Status{Pool: p, Where: m.h.Where(&p), Why: m.said[p.Name], Busy: m.busy != "" && m.busy == p.Name}
		for _, x := range m.saved {
			if p.Listed && x.Name == p.Name {
				s.Start, s.Change, s.Progress, s.Scrub, s.Pass = x.Start, x.Change, m.progress[x.Name], x.Scrub, m.pass[x.Name]
			}
		}
		if s.Where != "" {
			s.Condition = m.state[p.Name]
			if len(p.Devices) == 0 { // all of them are gone
				s.Problems = nil
			}
			if s.Grade != Dead { // it may not answer any more
				s.Use, _ = m.h.Usage(&p)
			}
		}
		out = append(out, s)
	}
	return out, m.fault
}

// Folder is where an open pool is.
type Folder struct{ Name, Where string }

// Folders lists the open pools that can be read. One that has failed might not answer, and
// whoever asked would wait for ever. It reads nothing from a drive.
func (m *Manager) Folders() (out []Folder) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range m.pools {
		if w := m.h.Where(&p); w != "" && m.state[p.Name].Grade != Dead {
			out = append(out, Folder{p.Name, w})
		}
	}
	return out
}

// look reads the settings and the drives again. m.change must be held.
func (m *Manager) look() error {
	ss, err := m.h.Load()
	if err != nil { // then nothing is known about which drives belong to a pool
		m.mu.Lock()
		defer m.mu.Unlock()
		m.fault = fmt.Errorf("the settings of the pools can't be read: %w", err)
		return m.fault
	}
	seen := m.h.Connected()
	ds, end, err := m.h.Drives()
	if err != nil {
		return err
	}
	ps := moved(ss, settle(ds, ss))
	end()
	unmended(ss, ps)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.saved, m.pools, m.seen, m.fault = ss, ps, seen, nil
	return nil
}

func (m *Manager) find(cfg []unraidcfg.Pool) ([]Pool, error) {
	ds, end, err := m.h.Drives()
	if err != nil {
		return nil, err
	}
	defer end()
	return Arrange(ds, cfg), nil
}

// Owner names the pool that a drive belongs to, also while that pool is closed, or "".
// same tells whether a model and serial number is the drive's.
func (m *Manager) Owner(same func(id string) bool) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fault != nil {
		return "", m.fault
	}
	for _, s := range m.saved {
		if m.allow != "" && same(m.allow) { // it's just being made a new one
			continue
		}
		if slices.ContainsFunc(s.Drives, func(d SavedDrive) bool { return same(d.ID) }) {
			return s.Name, nil
		}
		if s.Change != nil && slices.ContainsFunc(s.Change.New, same) {
			return s.Name, nil
		}
	}
	return "", nil
}

func (m *Manager) get(name string) *Pool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range m.pools {
		if p.Listed && p.Name == name {
			return &p
		}
	}
	return nil
}

// Boot opens every pool that should be open. It never opens one with a missing drive,
// nor one that another system didn't close. What went wrong is in the list.
func (m *Manager) Boot(start bool) error {
	m.change.Lock()
	defer m.change.Unlock()
	if err := m.look(); err != nil {
		return err
	}
	var bad []error
	if err := m.mend(); err != nil {
		bad = append(bad, err)
	}
	if err := m.look(); err != nil {
		return err
	}
	if !start {
		return errors.Join(bad...)
	}
	if err := m.strays(); err != nil {
		bad = append(bad, err)
	}
	if err := m.look(); err != nil { // without what was locked just now
		return err
	}
	for _, s := range m.saved {
		p := m.get(s.Name)
		if p == nil || !s.Start || m.h.Where(p) != "" {
			continue
		}
		var err error
		switch {
		case len(p.Problems) > 0:
			err = errors.New(p.Problems[0])
		case p.Locked:
			err = errors.New("it's encrypted, and waits for its key")
		case p.Degraded && !p.lacksOne(s.Change):
			err = fmt.Errorf("%s is missing. It isn't opened without that until someone decides so", strings.Join(p.Missing, " and "))
		case !p.Clean && p.FS == "zfs" && !m.h.Ours(p):
			err = errors.New("another system used it last and didn't close it")
		default:
			err = m.open(p, p.lacksOne(s.Change), false)
		}
		if err != nil {
			m.say(p.Name, err.Error())
			bad = append(bad, fmt.Errorf("pool %s: %w", p.Name, err))
		}
	}
	m.watch()
	return errors.Join(bad...)
}

func (m *Manager) say(name, text string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if text == "" {
		delete(m.said, name)
	} else {
		m.said[name] = text
	}
}

func (m *Manager) open(p *Pool, degraded, force bool) error {
	notes, err := m.h.Open(p, degraded, force)
	if err == nil && m.h.Where(p) == "" {
		err = errors.New("it was opened, but its folder isn't there")
	}
	if err == nil {
		m.say(p.Name, strings.Join(notes, ". "))
		m.mu.Lock()
		delete(m.shut, p.Name)
		m.mu.Unlock()
	}
	return err
}

// Stop closes every pool, before the computer is switched off. One that can't be closed
// doesn't keep the others open.
func (m *Manager) Stop() error {
	m.change.Lock()
	defer m.change.Unlock()
	m.mu.Lock()
	ps := slices.Clone(m.pools)
	m.mu.Unlock()
	var bad []error
	for _, p := range ps {
		if p.Listed && m.h.Where(&p) != "" {
			if err := m.shutdown(&p); err != nil {
				bad = append(bad, fmt.Errorf("pool %s: %w", p.Name, err))
			}
		}
	}
	return errors.Join(bad...)
}

// ---- plans

type draft struct {
	key           luks.Secret // the plan's own copy
	steps         []step
	erases, risks []string
	estimate      time.Duration
}

var builders = map[Command]func(*Manager, Args) (*draft, error){
	CmdImport: (*Manager).planImport,
	CmdOpen:   (*Manager).planOpen,
	CmdClose:  (*Manager).planClose,
	CmdForget: (*Manager).planForget,

	CmdCreate:   (*Manager).planCreate,
	CmdAdd:      (*Manager).planAdd,
	CmdReplace:  (*Manager).planReplace,
	CmdRemove:   (*Manager).planRemove,
	CmdConvert:  (*Manager).planConvert,
	CmdMove:     (*Manager).planMove,
	CmdMoveStop: (*Manager).planMoveStop,

	CmdScrub:     (*Manager).planScrub,
	CmdScrubStop: (*Manager).planScrubStop,
	CmdTrim:      (*Manager).planTrim,
	CmdKey:       (*Manager).planKey,
	CmdHeader:    (*Manager).planHeader,
	CmdEncrypt:   (*Manager).planEncrypt,
	CmdDecrypt:   (*Manager).planDecrypt,
}

// patience is how long a request waits. The daemon's own regular look after the pools
// takes moments, unless it's just finishing something.
var patience = 30 * time.Second

func (m *Manager) take() bool {
	for end := time.Now().Add(patience); !m.change.TryLock(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			return false
		}
	}
	return true
}

// Plan checks a command and says what it would do. Nothing is changed.
func (m *Manager) Plan(c Command, a Args) (*Plan, error) {
	if !m.take() {
		return nil, ErrBusy
	}
	defer m.change.Unlock()
	if err := m.look(); err != nil {
		return nil, err
	}
	build := builders[c]
	if build == nil {
		return nil, fmt.Errorf("there is no command %q", string(c))
	}
	d, err := build(m, a)
	if err != nil {
		return nil, err
	}
	var t [16]byte
	if _, err := rand.Read(t[:]); err != nil {
		return nil, err
	}
	p := &pending{key: d.key, steps: d.steps, basis: m.basis(), pool: a.Name, Plan: Plan{Token: "pool-" + hex.EncodeToString(t[:]), Command: c,
		Erases: d.erases, Risks: d.risks, Estimate: d.estimate, Expires: m.Now().Add(PlanLife)}}
	for _, s := range d.steps {
		p.Steps = append(p.Steps, s.text)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	maps.DeleteFunc(m.plans, func(_ string, p *pending) bool {
		old := m.Now().After(p.Expires)
		if old {
			p.key.Wipe()
		}
		return old
	})
	m.plans[p.Token] = p
	out := p.Plan
	return &out, nil
}

// basis covers everything that would make a plan wrong.
func (m *Manager) basis() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	h := sha256.New()
	fmt.Fprintf(h, "%q\n", encode(m.saved))
	for _, p := range m.pools {
		fmt.Fprintln(h, p.Name, p.UUID, p.Missing, p.Problems, m.h.Where(&p))
		for _, d := range p.Devices {
			fmt.Fprintln(h, d.Node, d.ID, d.Bytes, d.Info.UUID)
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Planned says which command a token stands for, if it can still be confirmed.
func (m *Manager) Planned(token string) (Command, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch p := m.plans[token]; {
	case p == nil:
		return "", ErrToken
	case m.Now().After(p.Expires):
		return "", ErrExpired
	default:
		return p.Command, nil
	}
}

// Confirm carries out a plan. A token works once.
func (m *Manager) Confirm(token string) (err error) {
	if !m.take() {
		return ErrBusy
	}
	defer m.change.Unlock()
	if _, err := m.Planned(token); err != nil {
		return err
	}
	m.mu.Lock()
	p := m.plans[token]
	delete(m.plans, token)
	m.mu.Unlock()
	defer p.key.Wipe()
	if err := m.look(); err != nil {
		return err
	}
	if m.basis() != p.basis {
		return ErrMoved
	}
	defer func() { m.mu.Lock(); m.busy = ""; m.mu.Unlock() }()
	ended := m.begun(p)
	defer func() { ended(err) }()
	for i, s := range p.steps {
		if err := s.do(); err != nil {
			return errors.Join(fmt.Errorf("step %d (%s): %w", i+1, s.text, err), m.look())
		}
	}
	return m.look()
}

func (m *Manager) working(name string) { m.mu.Lock(); m.busy = name; m.mu.Unlock() }

func (m *Manager) store(f func([]Saved) []Saved) error {
	m.mu.Lock()
	ss := f(slices.Clone(m.saved))
	m.mu.Unlock()
	if err := m.h.Store(ss); err != nil {
		return fmt.Errorf("the settings can't be saved on the boot stick: %w", err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.saved = ss
	return nil
}

// A pool's name is also its folder, beside those of the array and the shares.
var good = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,39}$`)
var taken = regexp.MustCompile(`^(disk[0-9]*|disks|user|user0|parity[0-9]*|remotes|rootshare|addons|flash|boot)$`)

func valid(name string) error {
	if !good.MatchString(name) {
		return fmt.Errorf("%q can't be a pool's name. Use small letters, digits, - and _, beginning with a letter", name)
	}
	if taken.MatchString(name) {
		return fmt.Errorf("the name %q is needed for something else", name)
	}
	return nil
}

// ready says why a pool can't be opened, and which risks opening it has.
func (m *Manager) ready(c Command, p *Pool, a Args) (risks []string, err error) {
	no := func(f string, x ...any) ([]string, error) {
		return nil, &Refused{c, p.Name + ": " + fmt.Sprintf(f, x...)}
	}
	if len(p.Problems) > 0 {
		return no("%s", strings.Join(p.Problems, ". "))
	}
	if p.Degraded {
		if !a.Degraded {
			return no("%s is missing. Look for it first. If it's really lost, the pool can be opened without it on purpose", strings.Join(p.Missing, " and "))
		}
		risks = append(risks, fmt.Sprintf("%s is missing. If another drive fails before it's replaced, the pool may be lost", strings.Join(p.Missing, " and ")))
	}
	if !p.Clean && !p.Locked && !m.h.Ours(p) { // a locked one says nothing about that yet
		if !a.Force {
			return no("the system that used it last didn't close it. Start that system once more if you can, and stop its array. If that isn't possible, it can be opened anyway on purpose")
		}
		risks = append(risks, "The system that used it last didn't close it. Make sure that it isn't running now with these drives. What was written last may be lost")
	}
	if p.Profile == "raid5" || p.Profile == "raid6" {
		if p.FS == "btrfs" {
			risks = append(risks, "Btrfs' own RAID 5 and 6 can lose data after a power cut. Move to another profile when you can")
		}
	}
	for _, n := range p.Notes {
		risks = append(risks, p.Name+": "+n)
	}
	return risks, nil
}

func (m *Manager) planImport(a Args) (*draft, error) {
	if a.From == "" {
		return m.planFound(a)
	}
	cfg, err := m.h.Config(a.From)
	if err != nil {
		return nil, &Refused{CmdImport, err.Error()}
	}
	ps, err := m.find(cfg)
	if err != nil {
		return nil, err
	}
	d := &draft{}
	var all []string
	m.mu.Lock()
	have := slices.Clone(m.saved)
	m.mu.Unlock()
	for _, p := range ps {
		if !p.Listed {
			continue
		}
		all = append(all, p.Name)
		old := slices.ContainsFunc(have, func(s Saved) bool { return s.Name == p.Name || s.UUID != "" && s.UUID == p.UUID })
		if a.Name != "" && p.Name != a.Name || a.Name == "" && old {
			continue
		}
		if old {
			return nil, &Refused{CmdImport, p.Name + " is in use here already"}
		}
		if err := m.importOne(d, p, a); err != nil {
			return nil, err
		}
	}
	if len(d.steps) == 0 {
		switch {
		case len(all) == 0:
			return nil, &Refused{CmdImport, "Unraid's settings have no pools"}
		case a.Name != "":
			return nil, &Refused{CmdImport, fmt.Sprintf("Unraid's settings have no pool named %q. They have %s", a.Name, strings.Join(all, ", "))}
		}
		return nil, &Refused{CmdImport, "every pool of Unraid's settings is in use here already"}
	}
	d.risks = append(d.risks, "The pool's format and features stay as they are, so Unraid can use it again after it was closed here")
	return d, nil
}

// planFound uses a pool that was only found on the drives, as from a system whose settings
// are lost, or from another one with ZFS, Btrfs or XFS. Its name is that of the pool.
func (m *Manager) planFound(a Args) (*draft, error) {
	ps, err := m.find(nil)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	have := slices.Clone(m.saved)
	m.mu.Unlock()
	known := func(p Pool) bool {
		return slices.ContainsFunc(have, func(s Saved) bool { return s.Name == p.Name || s.UUID != "" && s.UUID == p.UUID })
	}
	var free []string
	for _, p := range ps {
		if p.Name != "" && !known(p) {
			free = append(free, p.Name)
		}
	}
	others := "No other pool was found on the drives"
	if len(free) > 0 {
		others = "Found: " + strings.Join(free, ", ")
	}
	if a.Name == "" {
		return nil, &Refused{CmdImport, "say which pool, or where the copy of Unraid's config folder is. " + others}
	}
	i := slices.IndexFunc(ps, func(p Pool) bool { return p.Name == a.Name })
	if i < 0 {
		return nil, &Refused{CmdImport, fmt.Sprintf("no pool named %q was found on the drives. %s", a.Name, others)}
	}
	p := ps[i]
	switch {
	case known(p):
		return nil, &Refused{CmdImport, p.Name + " is in use here already"}
	case p.Vault:
		return nil, &Refused{CmdImport, p.Name + " is encrypted with LUKS. Without the settings of the system that made it, it isn't known which drives and key belong together"}
	}
	d := &draft{}
	if err := m.importOne(d, p, a); err != nil {
		return nil, err
	}
	if slices.ContainsFunc(p.Devices, func(x Device) bool {
		return x.Info.ZFS != nil && slices.Contains(x.Info.ZFS.Features, "com.datto:encryption")
	}) {
		d.risks = append(d.risks, "Its encrypted datasets stay locked until their key is given on the page ZFS")
	}
	d.risks = append(d.risks, "The pool's format and features stay as they are. Nothing is upgraded")
	return d, nil
}

func (m *Manager) importOne(d *draft, p Pool, a Args) error {
	if err := valid(p.Name); err != nil {
		return &Refused{CmdImport, err.Error()}
	}
	risks, err := m.ready(CmdImport, &p, a)
	if err != nil {
		return err
	}
	key := d.key // several pools may have the same one
	if key == nil {
		key = slices.Clone(a.Key)
	}
	if p.Locked {
		if len(key) == 0 {
			return &Refused{CmdImport, p.Name + " is encrypted, so its key is needed"}
		}
		// Look inside, and lock it again.
		if err := m.h.Unlock(&p, key, true); err != nil {
			return &Refused{CmdImport, p.Name + ": " + err.Error()}
		}
		defer m.h.Lock(&p)
		in, err := m.again(p)
		if err != nil {
			return err
		}
		if p = *in; p.Locked {
			return &Refused{CmdImport, p.Name + ": it's still locked"}
		}
		if risks, err = m.ready(CmdImport, &p, a); err != nil {
			return err
		}
	}
	v, err := m.h.Peek(&p, a.Degraded)
	if err != nil {
		return &Refused{CmdImport, p.Name + " can't be opened for a look: " + err.Error()}
	}
	if err := m.h.Close(&p); err != nil {
		return err
	}
	if risks, err = m.ready(CmdImport, &p, a); err != nil { // XFS shows only now whether it was closed
		return err
	}
	what := fmt.Sprintf("%s on %s, %s used of %s", p.FS, drives(len(p.Devices)), size(v.Used), size(v.Bytes))
	if v.Profile != "" {
		what = v.Profile + " " + what
		p.Profile = v.Profile
	}
	if len(v.Folders) > 0 {
		what += ", with " + few(v.Folders)
	}
	d.risks = append(d.risks, risks...)
	if p.Vault {
		d.key = key
	}
	d.steps = append(d.steps,
		step{fmt.Sprintf("Open the pool %s at /mnt/%s (%s)", p.Name, p.Name, what), func() error {
			m.working(p.Name)
			if p.Vault {
				if err := m.h.Unlock(&p, key, false); err != nil {
					return err
				}
			}
			if err := m.open(&p, a.Degraded, a.Force); err != nil {
				return errors.Join(err, m.h.Lock(&p))
			}
			return nil
		}},
		step{"Remember it, and open it at every start", func() error {
			err := m.store(func(ss []Saved) []Saved { return append(ss, m.newly(&p)) })
			if err != nil { // otherwise it would be open now, and closed after the next start
				err = errors.Join(err, m.h.Shut(&p))
			}
			return err
		}})
	return nil
}

// again reads one pool anew, for example after it was unlocked.
func (m *Manager) again(p Pool) (*Pool, error) {
	s := saved(&p)
	if e := m.entry(p.Name); e.Change != nil { // then the labels have to say which drives belong to it
		s = e
	}
	ds, end, err := m.h.Drives()
	if err != nil {
		return nil, err
	}
	ps := settle(ds, []Saved{s})
	end()
	for _, x := range ps {
		if x.Listed && x.Name == p.Name {
			return &x, nil
		}
	}
	return nil, fmt.Errorf("%s can't be found any more", p.Name)
}

func (m *Manager) named(c Command, a Args) (*Pool, error) {
	if a.Name == "" {
		return nil, &Refused{c, "say which pool"}
	}
	p := m.get(a.Name)
	if p == nil {
		return nil, &Refused{c, fmt.Sprintf("there is no pool named %q", a.Name)}
	}
	return p, nil
}

func (m *Manager) planOpen(a Args) (*draft, error) {
	p, err := m.named(CmdOpen, a)
	if err != nil {
		return nil, err
	}
	if m.h.Where(p) != "" {
		return nil, &Refused{CmdOpen, p.Name + " is open already"}
	}
	key := slices.Clone(a.Key)
	if c := m.changing(p.Name); p.Locked && c.recrypts() && len(key) > 0 && len(p.Problems) == 0 {
		// Looking into it first isn't possible without changing it, because what was cut
		// short is put in order when it's unlocked.
		for _, d := range p.vaults() {
			if err := m.h.Opens(d, key); err != nil {
				return nil, &Refused{CmdOpen, p.Name + ": " + d.ID + ": " + err.Error()}
			}
		}
		return &draft{key: key, steps: []step{{fmt.Sprintf("Open the pool %s at /mnt/%s, and go on with %s", p.Name, p.Name, c), func() error {
			m.working(p.Name)
			if err := m.reopen(p.Name, key); err != nil {
				return err
			}
			return m.goOn(p.Name, key)
		}}}}, nil
	}
	if p.Locked {
		if len(key) == 0 {
			return nil, &Refused{CmdOpen, p.Name + " is encrypted, so its key is needed"}
		}
		if err := m.h.Unlock(p, key, true); err != nil {
			return nil, &Refused{CmdOpen, p.Name + ": " + err.Error()}
		}
		defer m.h.Lock(p)
		if p, err = m.again(*p); err != nil {
			return nil, err
		}
	}
	risks, err := m.ready(CmdOpen, p, a)
	if err != nil {
		return nil, err
	}
	q := *p
	return &draft{key: key, risks: risks, steps: []step{{fmt.Sprintf("Open the pool %s at /mnt/%s", p.Name, p.Name), func() error {
		m.working(q.Name)
		if q.Vault {
			if err := m.h.Unlock(&q, key, false); err != nil {
				return err
			}
		}
		if err := m.open(&q, a.Degraded, a.Force); err != nil {
			return errors.Join(err, m.h.Lock(&q))
		}
		return nil
	}}}}, nil
}

func (m *Manager) planClose(a Args) (*draft, error) {
	p, err := m.named(CmdClose, a)
	if err != nil {
		return nil, err
	}
	if m.h.Where(p) == "" {
		return nil, &Refused{CmdClose, p.Name + " isn't open"}
	}
	return &draft{risks: []string{"Programs that keep their files there can't work until it's open again"}, steps: []step{
		{"Close the pool " + p.Name + " cleanly. Its drives can't be written then", func() error {
			m.working(p.Name)
			err := m.shutdown(p)
			if err == nil {
				m.say(p.Name, "")
				m.mu.Lock()
				m.shut[p.Name] = true
				m.mu.Unlock()
			}
			return err
		}}}}, nil
}

// shutdown closes a pool, and also locks a drive that is out of it only for a while.
func (m *Manager) shutdown(p *Pool) error {
	if err := m.h.Shut(p); err != nil {
		return err
	}
	m.hold(p.Name, nil)
	if c := m.changing(p.Name); c.recrypts() && c.Old != "" {
		ds, end, err := m.h.Drives()
		if err != nil {
			return err
		}
		end()
		for _, d := range ds {
			if len(match.Find(c.Old, []*disk.Disk{d.Disk})) > 0 {
				return m.h.Lock(&Pool{Devices: d.On})
			}
		}
	}
	return nil
}

func (m *Manager) planForget(a Args) (*draft, error) {
	p, err := m.named(CmdForget, a)
	if err != nil {
		return nil, err
	}
	if m.h.Where(p) != "" {
		return nil, &Refused{CmdForget, p.Name + " is open. Close it first"}
	}
	return &draft{risks: []string{"Nothing on its drives is changed. It can be imported again"}, steps: []step{
		{"Remove the pool " + p.Name + " from the settings", func() error {
			return m.store(func(ss []Saved) []Saved { return slices.DeleteFunc(ss, func(s Saved) bool { return s.Name == p.Name }) })
		}}}}, nil
}

func drives(n int) string {
	if n == 1 {
		return "1 drive"
	}
	return fmt.Sprintf("%d drives", n)
}

func few(s []string) string {
	if len(s) > 6 {
		return fmt.Sprintf("%s and %d more", strings.Join(s[:6], ", "), len(s)-6)
	}
	return strings.Join(s, ", ")
}

func size(b uint64) string {
	switch {
	case b >= 1e12:
		return fmt.Sprintf("%.1f TB", float64(b)/1e12)
	case b >= 1e9:
		return fmt.Sprintf("%.1f GB", float64(b)/1e9)
	}
	return fmt.Sprintf("%.0f MB", float64(b)/1e6)
}

func encode(ss []Saved) []byte {
	var b bytes.Buffer
	if err := toml.NewEncoder(&b).Encode(struct {
		Schema int     `toml:"schema"`
		Pools  []Saved `toml:"pool"`
	}{1, ss}); err != nil {
		return nil // decode refuses that
	}
	return b.Bytes()
}

// decode reads the settings. A person may have changed them, so they're checked.
func decode(b []byte) ([]Saved, error) {
	var s struct {
		Schema int     `toml:"schema"`
		Pools  []Saved `toml:"pool"`
	}
	m, err := toml.Decode(string(b), &s)
	if err != nil {
		return nil, err
	}
	if u := m.Undecoded(); len(u) > 0 {
		return nil, fmt.Errorf("%q isn't a setting", u[0].String())
	}
	if s.Schema != 1 {
		return nil, fmt.Errorf("schema %d is from another version", s.Schema)
	}
	seen := map[string]bool{}
	for _, p := range s.Pools {
		if err := valid(p.Name); err != nil {
			return nil, err
		}
		if seen[p.Name] {
			return nil, fmt.Errorf("the pool %s is there twice", p.Name)
		}
		seen[p.Name] = true
		if len(p.Drives) == 0 {
			return nil, fmt.Errorf("the pool %s has no drives", p.Name)
		}
	}
	return s.Pools, nil
}
