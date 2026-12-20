package backup

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"arrayinspect/internal/keep"
	"arrayinspect/internal/script"

	"github.com/BurntSushi/toml"
)

// Host is what the manager needs to know of the server.
type Host interface {
	// Ready says why a folder can't be used now, or "".
	Ready(path string) string
	// Checking says whether the array's parity is being checked.
	Checking() bool
	// Plugged are the drives that are connected from outside.
	Plugged() ([]Plugged, error)
	// Open gives the folder of such a drive. mine says that it wasn't open before.
	Open(serial, key string) (dir string, mine bool, err error)
	// Prepare erases a drive. model is what somebody typed to agree.
	Prepare(serial, model, label, key string) error
	Close(serial string) error
	// Freeze finds where a folder can be read while it's changed: in a snapshot, if there can be one.
	Freeze(ctx context.Context, path, id string) (from string, within map[string]string, done func(), err error)
	// Own puts something of the server itself into an empty folder, or names one where it is.
	Own(ctx context.Context, item, dir string, step func(Step)) (from string, notes []string, err error)
}

// Plugged is a drive that is connected from outside.
type Plugged struct {
	Serial string `json:"serial"`
	Model  string `json:"model"`
	Bytes  int64  `json:"bytes"`
	Label  string `json:"label,omitempty"`
	At     string `json:"at,omitempty"` // where it's open
	Free   int64  `json:"free_bytes,omitempty"`
	Why    string `json:"why,omitempty"` // it can't be used for backups as it is
	Locked bool   `json:"locked,omitempty"`
	Ours   bool   `json:"ours,omitempty"` // it was prepared here
	Risk   string `json:"risk,omitempty"` // what could happen if it's changed
}

// Run is one try to make a backup.
type Run struct {
	ID      string    `json:"id"`
	Job     string    `json:"job"`
	Name    string    `json:"name"`
	Why     string    `json:"why"` // "plan", "hand", "connected" or "again"
	Began   time.Time `json:"began"`
	Ended   time.Time `json:"ended,omitzero"`
	State   string    `json:"state"` // "done", "failed", "stopped", "waits" or "asks"
	Version string    `json:"version,omitempty"`
	Files   int64     `json:"files"`
	Bytes   int64     `json:"bytes"`
	Copied  int64     `json:"copied_files"`
	Moved   int64     `json:"copied_bytes"`
	Sent    int64     `json:"sent_bytes,omitempty"` // through a network
	Error   string    `json:"error,omitempty"`
	Notes   []string  `json:"notes,omitempty"`
	Back    bool      `json:"back,omitempty"` // something was brought back

	part   bool
	oldest time.Time
}

// Now is how far a run is.
type Now struct {
	Phase string    `json:"phase"` // what is being done, in words
	File  string    `json:"file,omitempty"`
	Files int64     `json:"files"`
	Bytes int64     `json:"bytes"`
	Moved int64     `json:"copied_bytes"`
	OfAll int64     `json:"of_bytes,omitempty"` // as far as it's known from the version before
	Began time.Time `json:"began"`
	Drive string    `json:"drive,omitempty"`
}

// Asks is something that only a person can decide, before old versions are removed.
type Asks struct {
	Text    string    `json:"text"`
	Version string    `json:"version,omitempty"` // that was made, or none
	At      time.Time `json:"at"`
}

// Kept is what is known of a job.
type Kept struct {
	Seeded  time.Time            `json:"seeded,omitzero"` // the first copy was written onto a drive, to be carried to the other server
	At      time.Time            `json:"at,omitzero"`     // up to here its plan is done
	ProofAt time.Time            `json:"proof_at,omitzero"`
	Last    *Run                 `json:"last,omitempty"`
	Good    time.Time            `json:"good,omitzero"` // when everything was complete last
	Since   time.Time            `json:"since,omitzero"`
	Pending string               `json:"pending,omitempty"` // it has to run, and why it was begun
	Waits   string               `json:"waits,omitempty"`   // for what
	Asks    *Asks                `json:"asks,omitempty"`
	Sure    bool                 `json:"sure,omitempty"`   // the next run doesn't ask
	Drives  map[string]time.Time `json:"drives,omitempty"` // when each drive got its part last
	Proof   *Proven              `json:"proof,omitempty"`
	Turn    uint32               `json:"turn,omitempty"` // which part is read again next
	Told    time.Time            `json:"told,omitzero"`  // the last reminder
	Redo    bool                 `json:"redo,omitempty"` // copies there are damaged: the next run compares contents
	Again   time.Time            `json:"again,omitzero"` // when the other side is tried again
	Tries   int                  `json:"tries,omitempty"`
	Wants   bool                 `json:"wants_proof,omitempty"`
	Tried   bool                 `json:"tried,omitempty"` // something was brought back once
}

// Proven is the last time that copies were read again.
type Proven struct {
	At      time.Time `json:"at"`
	Version string    `json:"version"`
	Whole   bool      `json:"whole"`
	Proof
	Error string `json:"error,omitempty"`
}

type state struct {
	Jobs    map[string]*Kept             `json:"jobs"`
	Runs    []Run                        `json:"runs"`
	Where   map[string]map[string]string `json:"where"` // for each set of drives: which unit is on which one
	Sizes   map[string]Size              `json:"sizes"`
	Seen    map[string]time.Time         `json:"seen"` // drives
	Meter   Meter                        `json:"meter"`
	Skipped bool                         `json:"trial_over,omitempty"`
}

// Size is what was measured last.
type Size struct {
	Files int64     `json:"files"`
	Bytes int64     `json:"bytes"`
	At    time.Time `json:"at"`
}

// Meter counts what went through the internet this month.
type Meter struct {
	From time.Time `json:"from"`
	Sent int64     `json:"sent_bytes"`
}

// Event is told to the owner.
type Event struct {
	Key, Title, Text, Do string
	Bad                  bool
}

// Manager knows all jobs and runs them.
type Manager struct {
	File    string // the settings
	State   string // what is known, which is written after each run
	Secrets string // a folder for keys and passwords of other places
	Temp    string // a folder of its own in memory
	Persist func() error
	Log     func(string)
	Told    func(Event)
	Host    Host
	Now     func() time.Time
	Run     func(ctx context.Context, env []string, in string, line func(string), program string, a ...string) error

	mu      sync.Mutex
	set     Settings
	st      state
	runs    map[string]*going
	plugged map[string]bool // drives that were connected at the last look
	drives  []Plugged
	looked  time.Time // when drives was read
	held    int
	first   bool
	kick    chan struct{}
	measure map[string]bool
	opened  map[string]time.Time // drives that we opened, and when they were used last
	using   map[string]int
}

type going struct {
	job   string
	place string
	net   bool
	now   Now
	stop  context.CancelCauseFunc
	over  chan struct{}
	what  string         // "backup", "proof", "back" or "seed"
	dirs  map[string]int // where drives are open that it uses now
}

// Why a run ends before it's complete. After all but the first one it goes on by itself.
var (
	errStopped = errors.New("it was stopped")
	errLeft    = errors.New("storage is being closed")
	errParity  = errors.New("the array is being checked")
	errHours   = errors.New("the hours in which the internet may be used are over")
	errUnsaved = errors.New("its key has to be saved somewhere else first. Without it, nobody could read this backup if this server is lost")
	errBudget  = errors.New("this month's limit for the internet is used up")
)

func waits(err error) bool {
	return errors.Is(err, errLeft) || errors.Is(err, errParity) || errors.Is(err, errHours) || errors.Is(err, errBudget) || errors.Is(err, errAway) || errors.Is(err, errNet)
}

// Load reads the settings and what is known. Without a file there are none yet.
func (m *Manager) Load() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.opened, m.using = map[string]time.Time{}, map[string]int{}
	m.runs, m.measure, m.kick = map[string]*going{}, map[string]bool{}, make(chan struct{}, 1)
	if m.Now == nil {
		m.Now = time.Now
	}
	m.set = clone(Usual)
	var bad error
	if b, err := os.ReadFile(m.File); err == nil {
		x := clone(Usual)
		x.Rules.Leave = nil
		if err := toml.Unmarshal(b, &x); err != nil {
			bad = fmt.Errorf("the settings of backups can't be read: %w", err)
		} else if err := x.valid(); err != nil {
			bad = fmt.Errorf("the settings of backups can't be used: %w", err)
		} else {
			m.set = x
		}
	} else if !os.IsNotExist(err) {
		bad = err
	}
	if b, err := os.ReadFile(m.State); err == nil {
		if err := json.Unmarshal(b, &m.st); err != nil {
			m.st = state{}
		}
	}
	for _, p := range []any{&m.st.Jobs, &m.st.Where, &m.st.Sizes, &m.st.Seen} {
		switch p := p.(type) {
		case *map[string]*Kept:
			if *p == nil {
				*p = map[string]*Kept{}
			}
		case *map[string]map[string]string:
			if *p == nil {
				*p = map[string]map[string]string{}
			}
		case *map[string]Size:
			if *p == nil {
				*p = map[string]Size{}
			}
		case *map[string]time.Time:
			if *p == nil {
				*p = map[string]time.Time{}
			}
		}
	}
	// A run that the server's end cut off goes on.
	for i := range m.st.Runs {
		if r := &m.st.Runs[i]; r.Ended.IsZero() {
			r.Ended, r.State, r.Error = m.Now(), "waits", "the server was switched off or started anew"
		}
	}
	return bad
}

func clone(s Settings) Settings {
	s.Sets, s.Places, s.Jobs = slices.Clone(s.Sets), slices.Clone(s.Places), slices.Clone(s.Jobs)
	for i := range s.Sets {
		s.Sets[i].Items, s.Sets[i].Leave = slices.Clone(s.Sets[i].Items), slices.Clone(s.Sets[i].Leave)
	}
	for i := range s.Places {
		s.Places[i].Drives = slices.Clone(s.Places[i].Drives)
	}
	s.Rules.Leave, s.Rules.Internet.Hours, s.Rules.Internet.Free = slices.Clone(s.Rules.Leave), slices.Clone(s.Rules.Internet.Hours), slices.Clone(s.Rules.Internet.Free)
	return s
}

// Settings returns a copy.
func (m *Manager) Settings() Settings {
	m.mu.Lock()
	defer m.mu.Unlock()
	return clone(m.set)
}

// put checks new settings and writes them. m.mu is locked.
func (m *Manager) put(s Settings) error {
	if err := s.valid(); err != nil {
		return err
	}
	for _, g := range m.runs {
		a, b := m.set.job(g.job), s.job(g.job)
		if b == nil || a == nil || a.Set != b.Set || a.Place != b.Place || a.Dir() != b.Dir() {
			return fmt.Errorf("%s is running. Stop it first", a.Name)
		}
	}
	b, err := toml.Marshal(s)
	if err != nil {
		return err
	}
	old, e := os.ReadFile(m.File)
	if err := errors.Join(os.WriteFile(m.File+".new", b, 0o600), os.Rename(m.File+".new", m.File)); err != nil {
		return err
	}
	if err := m.Persist(); err != nil {
		if e == nil {
			return errors.Join(err, os.WriteFile(m.File, old, 0o600))
		}
		return errors.Join(err, os.Remove(m.File))
	}
	now := m.Now()
	for _, j := range s.Jobs {
		was, k := m.set.job(j.ID), m.kept(j.ID)
		// A plan counts from now on, not from when it would have been due before.
		if was == nil || was.When != j.When || was.On != j.On {
			k.At = now
		}
		if was == nil || was.Proof != j.Proof {
			k.ProofAt = now
		}
		if !j.On && was != nil && was.On {
			k.Pending, k.Waits = "", ""
		}
	}
	for id := range m.st.Jobs {
		if s.job(id) == nil {
			delete(m.st.Jobs, id)
		}
	}
	m.set = s
	m.keepState()
	m.poke()
	return nil
}

// change lets f change a copy of the settings, and writes it.
func (m *Manager) change(f func(*Settings) error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := clone(m.set)
	if err := f(&s); err != nil {
		return err
	}
	return m.put(s)
}

func newID(used func(string) bool) string {
	for n := time.Now().UnixMilli(); ; n++ {
		if id := fmt.Sprintf("b%x", n&0xffffffffff); !used(id) {
			return id
		}
	}
}

// PutSet makes or changes one. Without a number it's new.
func (m *Manager) PutSet(x Set) (string, error) {
	err := m.change(func(s *Settings) error {
		if x.ID == "" {
			x.ID = newID(func(id string) bool { return s.set(id) != nil })
			s.Sets = append(s.Sets, x)
		} else if p := s.set(x.ID); p != nil {
			*p = x
		} else {
			return errors.New("this set isn't there any more")
		}
		return nil
	})
	if err == nil {
		m.Measure(x.Items...)
	}
	return x.ID, err
}

// PutJob makes or changes one. Its folder keeps its name, also when the job gets another one.
func (m *Manager) PutJob(x Job) (string, error) {
	err := m.change(func(s *Settings) error {
		if x.ID == "" {
			x.ID = newID(func(id string) bool { return s.job(id) != nil })
			x.At, x.Taken = "", false
			x.At = x.Dir()
			s.Jobs = append(s.Jobs, x)
		} else if p := s.job(x.ID); p != nil {
			x.Taken, x.At = p.Taken, p.Dir()
			*p = x
		} else {
			return errors.New("this job isn't there any more")
		}
		return nil
	})
	return x.ID, err
}

// PutPlace makes or changes one.
func (m *Manager) PutPlace(x Place) (string, error) {
	err := m.change(func(s *Settings) error {
		for i := range x.Drives { // how large one is, is known while it's connected
			for _, d := range m.drives {
				if d.Serial == x.Drives[i].Serial {
					x.Drives[i].Bytes = d.Bytes
				}
			}
		}
		if x.ID == "" {
			x.ID = newID(func(id string) bool { return s.place(id) != nil })
			s.Places = append(s.Places, x)
		} else if p := s.place(x.ID); p != nil {
			if p.Kind != x.Kind {
				return errors.New("a destination can't become one of another kind. Make a new one")
			}
			x.Folder, x.Encrypt = p.Folder, p.Encrypt
			*p = x
		} else {
			return errors.New("this destination isn't there any more")
		}
		return nil
	})
	return x.ID, err
}

// PutRules changes what counts for all.
func (m *Manager) PutRules(r Rules) error {
	return m.change(func(s *Settings) error { s.Rules = r; return nil })
}

// Drop removes a set, a destination or a job. What was copied stays where it is.
func (m *Manager) Drop(kind, id string) error {
	was := m.Settings()
	err := m.change(func(s *Settings) error {
		for _, j := range s.Jobs {
			if kind == "sets" && j.Set == id || kind == "places" && j.Place == id {
				return fmt.Errorf("the job %s still needs it", j.Name)
			}
		}
		switch kind {
		case "sets":
			s.Sets = slices.DeleteFunc(s.Sets, func(x Set) bool { return x.ID == id })
		case "places":
			s.Places = slices.DeleteFunc(s.Places, func(x Place) bool { return x.ID == id })
		case "jobs":
			if m.runs[id] != nil {
				return errors.New("it's running. Stop it first")
			}
			s.Jobs = slices.DeleteFunc(s.Jobs, func(x Job) bool { return x.ID == id })
		default:
			return errors.New("there is no such thing")
		}
		return nil
	})
	if j := was.job(id); err == nil && kind == "jobs" && j != nil {
		// Our snapshots on the originals would keep room for ever.
		if p := was.place(j.Place); p != nil && p.Kind == "pool" {
			go func() {
				if err := m.forgetPool(context.Background(), *j); err != nil {
					m.Log(fmt.Sprintf("backup: the snapshots of the removed job %s are still there: %v", j.Name, err))
				}
			}()
		}
	}
	if err == nil && kind == "places" && m.Secrets != "" {
		os.RemoveAll(filepath.Join(m.Secrets, id))
		return m.Persist()
	}
	return err
}

func (m *Manager) kept(id string) *Kept {
	if m.st.Jobs[id] == nil {
		m.st.Jobs[id] = &Kept{At: m.Now(), ProofAt: m.Now(), Since: m.Now()}
	}
	return m.st.Jobs[id]
}

// keepState writes what is known. It isn't worth an error: only the history would be gone.
func (m *Manager) keepState() {
	b, err := json.Marshal(m.st)
	if err == nil {
		err = errors.Join(os.WriteFile(m.State+".new", b, 0o600), os.Rename(m.State+".new", m.State))
	}
	if err == nil {
		err = m.Persist()
	}
	if err != nil {
		m.Log(fmt.Sprintf("backup: the history can't be written: %v", err))
	}
}

func (m *Manager) poke() {
	select {
	case m.kick <- struct{}{}:
	default:
	}
}

// Work runs the plans until ctx ends.
func (m *Manager) Work(ctx context.Context) {
	t := time.NewTicker(20 * time.Second)
	defer t.Stop()
	for {
		m.Tick(ctx)
		select {
		case <-ctx.Done():
			m.mu.Lock()
			var all []*going
			for _, g := range m.runs {
				g.stop(errLeft)
				all = append(all, g)
			}
			m.mu.Unlock()
			for _, g := range all {
				<-g.over
			}
			return
		case <-t.C:
		case <-m.kick:
		}
	}
}

// Start lets a job run as soon as it can.
func (m *Manager) Start(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	j := m.set.job(id)
	if j == nil {
		return errors.New("this job isn't there any more")
	}
	if g := m.runs[id]; g != nil {
		return errors.New("it's running already")
	}
	if p := m.set.place(j.Place); p.Encrypt && !p.Saved {
		return errUnsaved
	}
	if k := m.kept(id); k.Asks != nil {
		return errors.New("it waits for your answer first")
	} else {
		k.Pending, k.Waits, k.Again, k.Tries = "hand", "", time.Time{}, 0
	}
	m.poke()
	return nil
}

// SeedFolder is on a drive that carries the first version to another server by hand.
const SeedFolder = "arknas-first-copy"

// Seed writes the first version of a job for another server onto a drive here. Carried there by
// hand, it saves sending everything through the internet. The next run goes on from it.
func (m *Manager) Seed(ctx context.Context, id, serial string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	j := m.set.job(id)
	if j == nil {
		return errors.New("this job isn't there any more")
	}
	p := *m.set.place(j.Place)
	if p.Kind != "server" {
		return errors.New("only for another server the first copy can be carried there")
	}
	if m.runs[id] != nil {
		return errors.New("this job is running. Wait for its end, or stop it")
	}
	if m.held > 0 {
		return errLeft
	}
	i := slices.IndexFunc(m.drives, func(d Plugged) bool { return d.Serial == serial })
	if i < 0 || !m.plugged[serial] {
		return errors.New("this drive isn't connected")
	}
	if why := m.drives[i].Why; why != "" {
		return errors.New("this drive can't be used: " + why)
	}
	for _, x := range m.set.set(j.Set).Items {
		if !strings.HasPrefix(x, "arknas:") {
			if why := m.Host.Ready(x); why != "" {
				return errors.New(why)
			}
		}
	}
	on := Place{ID: p.ID, Name: p.Name, Kind: "drive", Folder: SeedFolder, Drives: []Drive{{Serial: serial, Name: cmp.Or(m.drives[i].Label, m.drives[i].Model, serial)}}}
	y := *j
	y.Keep, y.Room = keep.Rule{Last: 1}, false
	set := *m.set.set(j.Set)
	set.Leave = append(slices.Clone(m.set.Rules.Leave), set.Leave...)
	c, stop := context.WithCancelCause(context.WithoutCancel(ctx))
	g := &going{job: id, place: p.ID, stop: stop, over: make(chan struct{}), what: "seed", now: Now{Phase: "begins", Began: m.Now()}}
	m.runs[id] = g
	r := &Run{ID: newID(func(id string) bool { return slices.ContainsFunc(m.st.Runs, func(r Run) bool { return r.ID == id }) }), Job: id, Name: j.Name, Why: "seed", Began: m.Now().UTC()}
	go (&work{m: m, job: y, place: on, set: set, rules: m.set.Rules, g: g, run: r, sure: true}).do(c)
	return nil
}

// seeded ends that run. What is on the drive isn't a backup yet. m.mu is locked.
func (m *Manager) seeded(g *going, r *Run, err error) {
	r.State = "done"
	e := Event{Key: "backup first " + r.ID, Title: "The first copy of “" + r.Name + "” is on the drive", Text: fmt.Sprintf("%d files. Take the drive to the other server, and copy the folder there", r.Files)}
	if errors.Is(err, errStopped) {
		r.State, e.Title = "stopped", ""
	} else if err != nil {
		r.State, r.Error = "failed", err.Error()
		e = Event{Key: e.Key, Title: "The first copy of “" + r.Name + "” didn't work", Text: err.Error(), Bad: true}
	} else if m.set.job(r.Job) != nil {
		m.kept(r.Job).Seeded = r.Ended
	}
	m.st.Runs = append(m.st.Runs, *r)
	delete(m.runs, g.job)
	g.stop(nil)
	close(g.over)
	m.keepState()
	if e.Title != "" && m.Told != nil && (m.set.Rules.Tell == "all" || m.set.Rules.Tell == "problems" && e.Bad) {
		go m.Told(e)
	}
}

// Prove reads the newest version of a job completely.
func (m *Manager) Prove(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.set.job(id) == nil {
		return errors.New("this job isn't there any more")
	}
	m.kept(id).Wants = true
	m.poke()
	return nil
}

// Stop ends what a job does. It doesn't go on by itself then.
func (m *Manager) Stop(id string) error {
	m.mu.Lock()
	g, k := m.runs[id], m.kept(id)
	k.Pending, k.Waits, k.Wants = "", "", false
	m.mu.Unlock()
	if g != nil {
		g.stop(errStopped)
	}
	return nil
}

// Answer is for a job that asks. yes means that the changes are right.
func (m *Manager) Answer(id string, yes bool) error {
	m.mu.Lock()
	j, k := m.set.job(id), m.kept(id)
	if j == nil || k.Asks == nil {
		m.mu.Unlock()
		return errors.New("it doesn't ask anything any more")
	}
	made := k.Asks.Version
	m.mu.Unlock()
	if yes {
		m.mu.Lock()
		k.Asks = nil
		// With a version the old ones are sorted out by the next run. Without one it has to be made.
		if made == "" {
			k.Sure, k.Pending = true, "hand"
		} else if t, err := when(made); err == nil && t.After(k.Good) {
			k.Good = t.UTC() // it was complete all the time
		}
		m.keepState()
		m.mu.Unlock()
		m.poke()
		return nil
	}
	return m.change(func(s *Settings) error {
		s.job(id).On = false
		k.Asks = nil
		return nil
	})
}

// Leave ends all runs, because storage is being closed. Nothing begins until the returned
// function is called.
//
// Folders are what is being closed. If they are only drives beside the array and the pools, such
// as the one that a backup has just been made on, then all else goes on.
func (m *Manager) Leave(folders []string) (func(), error) {
	all_ := !Aside(folders)
	m.mu.Lock()
	if all_ {
		m.held++
	}
	var all []*going
	for _, g := range m.runs {
		if !all_ && !m.touches(g, folders) {
			continue
		}
		g.stop(errLeft)
		all = append(all, g)
	}
	m.mu.Unlock()
	back := func() {
		m.mu.Lock()
		if all_ {
			m.held--
		}
		m.mu.Unlock()
		m.poke()
	}
	end := time.After(45 * time.Second)
	for _, g := range all {
		select {
		case <-g.over:
		case <-end:
			back()
			return nil, errors.New("a backup is running, and it doesn't end")
		}
	}
	return back, nil
}

// Aside says whether folders are only on drives beside the array and the pools, or on other
// computers. These are closed while everything else goes on.
func Aside(folders []string) bool {
	return len(folders) > 0 && !slices.ContainsFunc(folders, func(f string) bool {
		return !strings.HasPrefix(f, "/mnt/disks/") && !strings.HasPrefix(f, "/mnt/remotes/")
	})
}

// touches says whether a run reads or writes in one of these folders. m.mu is locked.
func (m *Manager) touches(g *going, folders []string) bool {
	var at []string
	for d := range g.dirs {
		at = append(at, d)
	}
	if j := m.set.job(g.job); j != nil {
		at = append(at, m.set.set(j.Set).Items...)
	}
	if p := m.set.place(g.place); p != nil && p.Kind == "folder" {
		at = append(at, p.Path)
	}
	return slices.ContainsFunc(at, func(a string) bool {
		return slices.ContainsFunc(folders, func(f string) bool {
			return a == f || strings.HasPrefix(a, f+"/") || strings.HasPrefix(f, a+"/")
		})
	})
}

// Tick starts what is due.
func (m *Manager) Tick(ctx context.Context) {
	drives, err := m.Host.Plugged()
	checking := m.Settings().Rules.Parity && m.Host.Checking()
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.Now()
	if err == nil {
		here := map[string]bool{}
		for _, d := range drives {
			here[d.Serial] = true
			m.st.Seen[d.Serial] = now
		}
		for _, j := range m.set.Jobs {
			p := m.set.place(j.Place)
			for _, d := range p.Drives {
				// Only one that is connected now, not one that was when the server started.
				if j.On && j.Plug && here[d.Serial] && !m.plugged[d.Serial] && m.first && m.kept(j.ID).Asks == nil && m.runs[j.ID] == nil {
					m.kept(j.ID).Pending = "connected"
				}
			}
		}
		m.plugged, m.drives, m.first, m.looked = here, drives, true, time.Now()
	}
	if m.held > 0 || ctx.Err() != nil {
		return
	}
	m.meter(now)
	if checking {
		for _, g := range m.runs {
			g.stop(errParity)
		}
	}
	for _, g := range m.runs {
		if g.net && g.what == "backup" {
			if why := m.mayUse(now); why != nil {
				g.stop(why)
			}
		}
	}
	var list []Job
	for _, j := range m.set.Jobs {
		k := m.kept(j.ID)
		if j.On && j.When != "" && k.Asks == nil {
			if n, err := script.Next(j.When, k.At); err == nil && !n.IsZero() && !n.After(now) {
				k.At = now
				if m.runs[j.ID] == nil {
					k.Pending = "plan"
				}
			}
		}
		if j.On && j.Proof != "" {
			if n, err := script.Next(j.Proof, k.ProofAt); err == nil && !n.IsZero() && !n.After(now) {
				k.ProofAt, k.Wants = now, true
			}
		}
		m.remind(&j, k, now)
		if m.runs[j.ID] == nil && (k.Pending != "" || k.Wants) {
			list = append(list, j)
		}
	}
	slices.SortStableFunc(list, func(a, b Job) int { return a.Rank - b.Rank })
	for _, j := range list {
		k, p := m.kept(j.ID), m.set.place(j.Place)
		what := "backup"
		if k.Pending == "" {
			what = "proof"
		}
		if now.Before(k.Again) && k.Pending != "hand" {
			k.Waits = "the next try"
			continue
		}
		if why := m.mayRun(&j, p, what, checking, now); why != "" {
			k.Waits = why
			continue
		}
		m.begin(ctx, j, what)
	}
	m.weighNext(ctx)
	m.closeIdle(now)
}

// mayRun says for what a job has to wait.
func (m *Manager) mayRun(j *Job, p *Place, what string, checking bool, now time.Time) string {
	if checking {
		return "the end of the parity check"
	}
	if p.Encrypt && !p.Saved {
		return errUnsaved.Error()
	}
	busy := 0
	for _, g := range m.runs {
		if g.place == p.ID {
			return "another job with the same destination"
		}
		if g.net && p.Metered {
			return "another job that uses the internet"
		}
		if g.what != "back" && g.what != "seed" {
			busy++
		}
	}
	if busy >= 2 {
		return "other jobs"
	}
	if p.Metered && what == "backup" {
		if why := m.mayUse(now); why != nil {
			return why.Error()
		}
	}
	if len(p.Drives) > 0 && !slices.ContainsFunc(p.Drives, func(d Drive) bool { return m.plugged[d.Serial] }) {
		if p.Kind == "drive" {
			return "the drive " + p.Drives[0].Name
		}
		return "one of its drives"
	}
	if p.Kind == "folder" {
		if why := m.Host.Ready(p.Path); why != "" {
			return why
		}
	}
	if p.Kind == "pool" {
		if why := m.poolReady(p.Path); why != "" {
			return why
		}
	}
	for _, x := range m.set.set(j.Set).Items {
		if what == "backup" && !strings.HasPrefix(x, "arknas:") {
			if why := m.Host.Ready(x); why != "" {
				return why
			}
		}
	}
	return ""
}

// begin starts a run. m.mu is locked.
func (m *Manager) begin(ctx context.Context, j Job, what string) {
	k, p := m.kept(j.ID), *m.set.place(j.Place)
	set := *m.set.set(j.Set)
	set.Leave = append(slices.Clone(m.set.Rules.Leave), set.Leave...)
	ctx, stop := context.WithCancelCause(ctx)
	g := &going{job: j.ID, place: p.ID, net: p.Metered, stop: stop, over: make(chan struct{}), what: what, now: Now{Phase: "begins", Began: m.Now()}}
	m.runs[j.ID] = g
	k.Waits = ""
	r := Run{ID: newID(func(id string) bool { return slices.ContainsFunc(m.st.Runs, func(r Run) bool { return r.ID == id }) }), Job: j.ID, Name: j.Name, Why: k.Pending, Began: m.Now().UTC()}
	if k.Last != nil && k.Last.State == "waits" && k.Pending != "hand" {
		r.Why = "again"
	}
	if what == "proof" {
		go m.prove(ctx, j, p, g, true)
		return
	}
	sure := k.Sure
	w := &work{m: m, job: j, place: p, set: set, rules: m.set.Rules, g: g, run: &r, sure: sure}
	go w.do(ctx)
}

// over ends a run, and remembers how it went.
func (m *Manager) over(g *going, r *Run, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	defer m.poke()
	j, k := m.set.job(g.job), m.kept(g.job)
	r.Ended = m.Now().UTC()
	if g.what == "seed" {
		m.seeded(g, r, err)
		return
	}
	pending := k.Pending
	k.Pending, k.Sure = "", false
	// The other side may be away for a while. After two hours that's a fault.
	if k.Again = (time.Time{}); errors.Is(err, errNet) {
		if k.Tries++; k.Tries < 24 {
			k.Again = r.Ended.Add(5 * time.Minute)
		} else {
			err = errors.New(err.Error())
		}
	} else {
		k.Tries = 0
	}
	var asks *Asks
	e := Event{Key: "backup " + r.ID}
	switch {
	case err == nil:
		r.State = "done"
		if k.Good = r.Ended; r.part {
			// Some drives still wait for their part.
			k.Good = r.oldest
		}
		e.Title, e.Text = "Backup “"+r.Name+"” is done", fmt.Sprintf("%d files, of which %d were copied", r.Files, r.Copied)
		if p := m.set.place(j.Place); p != nil && p.Kind == "pool" {
			e.Text = fmt.Sprintf("%d files, of which %s were sent", r.Files, size(r.Moved))
		}
		if len(r.Notes) > 0 {
			e.Title, e.Bad = "Backup “"+r.Name+"” is done, with notes", true
			e.Text = strings.Join(r.Notes[:min(3, len(r.Notes))], ". ")
		}
	case errors.As(err, &asks):
		r.State, r.Error = "asks", asks.Text
		asks.At = r.Ended
		k.Asks = asks
		e.Title, e.Text, e.Bad = "Backup “"+r.Name+"” needs your answer", asks.Text, true
		e.Do = "No older version is removed until you answer on the page Backup"
	case errors.Is(err, errStopped):
		r.State = "stopped"
		e.Title = "" // whoever did it knows
	case waits(err):
		r.State, r.Error = "waits", err.Error()
		if k.Pending = pending; k.Pending == "" {
			k.Pending = "plan"
		}
		e.Title = ""
	default:
		r.State, r.Error = "failed", err.Error()
		e.Title, e.Text, e.Bad, e.Do = "Backup “"+r.Name+"” didn't work", err.Error(), true, "The versions from before are still there"
	}
	k.Last = r
	// One that only waited and did nothing isn't worth a line for each time.
	if n := len(m.st.Runs); r.State == "waits" && n > 0 && m.st.Runs[n-1].Job == r.Job && m.st.Runs[n-1].State == "waits" && r.Copied == 0 {
		m.st.Runs[n-1] = *r
	} else {
		m.st.Runs = append(m.st.Runs, *r)
	}
	if n := len(m.st.Runs) - 300; n > 0 {
		m.st.Runs = slices.Delete(m.st.Runs, 0, n)
	}
	delete(m.runs, g.job)
	g.stop(nil)
	close(g.over)
	if j != nil {
		m.keepState()
	}
	if e.Title != "" && m.Told != nil && (m.set.Rules.Tell == "all" || m.set.Rules.Tell == "problems" && e.Bad) {
		go m.Told(e)
	}
}

func (a *Asks) Error() string { return a.Text }

// remind tells once in a while that a job has had no success for too long.
func (m *Manager) remind(j *Job, k *Kept, now time.Time) {
	days := m.set.Rules.Stale
	if !j.On || days == 0 || m.Told == nil || m.set.Rules.Tell == "none" || j.When == "" && !j.Plug {
		return
	}
	long := time.Duration(days) * 24 * time.Hour
	last := k.Good
	if last.IsZero() {
		last = k.Since
	}
	if now.Sub(last) < long || now.Sub(k.Told) < long {
		return
	}
	k.Told = now
	e := Event{Key: "backup old " + j.ID + now.Format("2006-01-02"), Title: fmt.Sprintf("“%s” hasn't been backed up for %d days", j.Name, int(now.Sub(last).Hours()/24)), Bad: true}
	if p := m.set.place(j.Place); len(p.Drives) > 0 {
		e.Do = "Connect its drive"
	} else if k.Last != nil {
		e.Text = k.Last.Error
	}
	go m.Told(e)
}

// meter begins to count anew when a month is over.
func (m *Manager) meter(now time.Time) {
	from := time.Date(now.Year(), now.Month(), m.set.Rules.Internet.Day, 0, 0, 0, 0, now.Location())
	if from.After(now) {
		from = from.AddDate(0, -1, 0)
	}
	if !m.st.Meter.From.Equal(from) {
		m.st.Meter = Meter{From: from}
	}
}

// mayUse says why the internet can't be used for backups now.
func (m *Manager) mayUse(now time.Time) error {
	n := m.set.Rules.Internet
	if !n.On {
		return nil
	}
	if len(n.Hours) > 0 && !slices.ContainsFunc(n.Hours, func(h Hours) bool { return h.on(now) }) {
		return errHours
	}
	free := slices.ContainsFunc(n.Free, func(h Hours) bool { return h.on(now) })
	if n.Budget > 0 && m.st.Meter.Sent >= n.Budget && !free {
		return errBudget
	}
	return nil
}

// sent counts what went through the internet.
func (m *Manager) sent(n int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.Now()
	m.meter(now)
	if !slices.ContainsFunc(m.set.Rules.Internet.Free, func(h Hours) bool { return h.on(now) }) {
		m.st.Meter.Sent += n
	}
	if m.set.Rules.Internet.On && m.mayUse(now) != nil {
		for _, g := range m.runs {
			if g.net && g.what == "backup" {
				g.stop(m.mayUse(now))
			}
		}
	}
}

func (m *Manager) step(g *going, f func(*Now)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f(&g.now)
}

// Measure finds out how large folders are, one after the other.
func (m *Manager) Measure(paths ...string) {
	m.mu.Lock()
	for _, p := range paths {
		if strings.HasPrefix(p, "/") {
			m.measure[p] = true
		}
	}
	m.mu.Unlock()
	m.poke()
}

func (m *Manager) weighNext(ctx context.Context) {
	if m.measure["\x00"] || len(m.measure) == 0 {
		return
	}
	p := slices.Min(slices.Collect(maps.Keys(m.measure)))
	delete(m.measure, p)
	if m.Host.Ready(p) != "" {
		return
	}
	m.measure["\x00"] = true // one at a time
	ctx, stop := context.WithTimeout(ctx, 2*time.Hour)
	go func() {
		files, bytes, err := weigh(ctx, p)
		stop()
		m.mu.Lock()
		delete(m.measure, "\x00")
		if err == nil {
			m.st.Sizes[p] = Size{files, bytes, m.Now().UTC()}
		}
		m.mu.Unlock()
		m.poke()
	}()
}

// Job is a job with what is known of it.
type JobSeen struct {
	Job
	Kept    Kept      `json:"kept"`
	Next    time.Time `json:"next,omitzero"`
	Now     *Now      `json:"now,omitempty"`
	Doing   string    `json:"doing,omitempty"` // "backup", "proof", "back" or "seed"
	Folder  string    `json:"its_folder"`      // at the destination
	SetName string    `json:"set_name"`
	ToName  string    `json:"place_name"`
}

// PlaceSeen is a destination with what is known of it.
type PlaceSeen struct {
	Place
	Here   bool      `json:"here"` // it can be used now
	Why    string    `json:"why,omitempty"`
	Free   int64     `json:"free_bytes,omitempty"`
	Size   int64     `json:"size_bytes,omitempty"`
	Seen   time.Time `json:"seen,omitzero"` // the drive, last
	Plan   *Spread   `json:"spread,omitempty"`
	Secret bool      `json:"has_secret,omitempty"`
}

// View is everything for the pages.
type View struct {
	Sets    []Set           `json:"sets"`
	Places  []PlaceSeen     `json:"places"`
	Jobs    []JobSeen       `json:"jobs"`
	Rules   Rules           `json:"rules"`
	Runs    []Run           `json:"runs"` // the newest first
	Meter   Meter           `json:"meter"`
	Until   time.Time       `json:"meter_until"`
	Sizes   map[string]Size `json:"sizes"`
	Drives  []Plugged       `json:"drives"`
	Trial   bool            `json:"offer_trial"` // nothing was ever brought back
	Zone    string          `json:"zone"`
	Parity  bool            `json:"parity"`
	Getting bool            `json:"measuring"`
}

func (m *Manager) View() View {
	checking := m.Host.Checking()
	// The page sees drives as they are now: one that just became part of a pool isn't offered.
	m.mu.Lock()
	old := time.Since(m.looked) > 3*time.Second
	m.mu.Unlock()
	if old {
		if ds, err := m.Host.Plugged(); err == nil {
			m.mu.Lock()
			m.drives, m.looked = ds, time.Now()
			m.mu.Unlock()
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	s := clone(m.set)
	m.meter(m.Now())
	v := View{Sets: s.Sets, Rules: s.Rules, Runs: slices.Clone(m.st.Runs), Meter: m.st.Meter, Until: m.st.Meter.From.AddDate(0, 1, 0), Sizes: maps.Clone(m.st.Sizes), Drives: append([]Plugged{}, m.drives...), Zone: m.Now().Format("-07:00"), Places: []PlaceSeen{}, Jobs: []JobSeen{}, Parity: checking, Getting: len(m.measure) > 0}
	slices.Reverse(v.Runs)
	if v.Runs == nil {
		v.Runs = []Run{}
	}
	done, tried := false, m.st.Skipped
	for _, j := range s.Jobs {
		k := *m.kept(j.ID)
		k.Drives = maps.Clone(k.Drives)
		x := JobSeen{Job: j, Kept: k, Folder: j.Dir(), SetName: s.set(j.Set).Name, ToName: s.place(j.Place).Name}
		if j.On && j.When != "" {
			x.Next, _ = script.Next(j.When, m.Now())
		}
		if g := m.runs[j.ID]; g != nil {
			n := g.now
			x.Now, x.Doing = &n, g.what
		}
		done, tried = done || !k.Good.IsZero(), tried || k.Tried
		v.Jobs = append(v.Jobs, x)
	}
	v.Trial = done && !tried
	for _, p := range s.Places {
		v.Places = append(v.Places, m.look(p))
	}
	return v
}

// Correct sets what was sent this month, as the provider counts it.
func (m *Manager) Correct(sent int64) error {
	if sent < 0 {
		return errors.New("it can't be below zero")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.meter(m.Now())
	m.st.Meter.Sent = sent
	m.keepState()
	return nil
}

// NoTrial means that the owner doesn't want to try it.
func (m *Manager) NoTrial() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.st.Skipped = true
	m.keepState()
}

// look says whether a destination is there. m.mu is locked.
func (m *Manager) look(p Place) PlaceSeen {
	x := PlaceSeen{Place: p}
	switch p.Kind {
	case "folder":
		if x.Why = m.Host.Ready(p.Path); x.Why == "" {
			x.Here = true
			x.Free, x.Size = room(p.Path)
		}
	case "pool":
		if x.Why = m.poolReady(p.Path); x.Why == "" {
			x.Here = true
			x.Free, x.Size = room("/mnt/" + p.Path)
		}
	case "drive", "drives":
		for _, d := range p.Drives {
			if t := m.st.Seen[d.Serial]; t.After(x.Seen) {
				x.Seen = t
			}
			x.Size += d.Bytes
			for _, h := range m.drives {
				if h.Serial == d.Serial {
					x.Here = true
					x.Free += h.Free
				}
			}
		}
		if !x.Here {
			x.Why = "it isn't connected"
		}
		if p.Kind == "drives" {
			x.Plan = m.spread(&p)
		}
	default:
		x.Here = true
		x.Secret = m.hasSecret(p.ID)
	}
	return x
}

// versions lists the complete ones in a job's folder, the oldest first.
func versions(dir string) ([]string, error) {
	es, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range es {
		if _, err := when(e.Name()); err == nil && e.IsDir() {
			out = append(out, e.Name())
		}
	}
	slices.Sort(out)
	return out, nil
}

const nameForm = "2006-01-02_150405"

func when(name string) (time.Time, error) {
	return time.ParseInLocation(nameForm, name, time.Local)
}

// spare are the versions that a rule doesn't need any more.
func spare(r keep.Rule, names []string) (out []string) {
	at := make([]time.Time, len(names))
	for i, n := range names {
		at[i], _ = when(n)
	}
	for i, wanted := range r.Wanted(at) {
		if !wanted {
			out = append(out, names[i])
		}
	}
	return out
}
