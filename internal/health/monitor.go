package health

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"maps"
	"slices"
	"sync"
	"time"
)

// Drive is a connected drive.
type Drive struct {
	Name string // the kernel's name, such as sda. It can change at every start
	ID   string // model and serial number
	WWN  string // the number that its maker gave it, if it says one
	Kind Kind
	// Keep means that the drive never sleeps by our doing, like the boot stick.
	Keep bool
	// Above are the kernel's names of devices that use this drive, such as the array's.
	// Requests to them say best who wanted something.
	Above []string
}

// Power is what a drive does with its motor.
type Power string

const (
	Awake   Power = "awake"
	Asleep  Power = "asleep"
	Unclear Power = ""
)

// ErrAsleep is returned instead of waking a drive.
var ErrAsleep = errors.New("the drive is asleep")

// ErrStuck means that an earlier question to the drive was never answered.
var ErrStuck = errors.New("the drive doesn't react")

// Host is the computer, as far as the drives' health needs it. Only Sleep, Wake and
// the tests change anything. Every call that asks a drive gives up with its context.
type Host interface {
	Drives() ([]Drive, error) // from the kernel's memory, without asking any drive
	// Count is a number that changes with every request that reaches a drive. It comes
	// from the kernel's counters. busy means that requests are still on their way.
	Count(name string) (n uint64, busy bool, err error)
	Read(ctx context.Context, d Drive) (*Reading, error) // ErrAsleep rather than waking it
	Power(ctx context.Context, d Drive) (Power, error)
	Sleep(ctx context.Context, d Drive) error
	Wake(ctx context.Context, d Drive) error
	Test(ctx context.Context, d Drive, k TestKind) error
	StopTest(ctx context.Context, d Drive) error
	// Watch starts noting who uses these drives, and Who says who was first since then.
	Watch(asleep []Drive)
	Who(d Drive) string // "" if it isn't known
	Load() ([]byte, error)
	Store([]byte) error
}

// Settings are a person's choices.
type Settings struct {
	Every           time.Duration            // between two readings
	Short, Extended time.Duration            // between two tests; 0 means never
	Rest            time.Duration            // how long a hard disk is idle before it sleeps; 0 means never
	RestOf          map[string]time.Duration // the same for single drives, by ID
	// Groups of drive IDs that sleep and wake together.
	Groups [][]string
	// Hot has two limits for each kind, in degrees Celsius: too hot, and far too hot.
	Hot   map[Kind][2]int
	HotOf map[string][2]int // the same for single drives, by ID
	// Quiet are Signs that aren't told, and Also are more numbers of SATA drives to watch.
	Quiet []string
	Also  []int
	// Ask is how smartctl has to talk to single drives, by ID, if it can't find that out.
	Ask map[string]string
}

// Defaults are the settings until someone changes them.
func Defaults() Settings {
	return Settings{Every: 30 * time.Minute, Short: 7 * day, Extended: 91 * day, Rest: 30 * time.Minute,
		Hot: map[Kind][2]int{HDD: {50, 60}, SSD: {60, 70}, NVMe: {70, 80}}}
}

const (
	day      = 24 * time.Hour
	rescan   = 30 * time.Second // how often we look for new drives
	patience = time.Minute      // the longest that one question to a drive may take
	again    = 5 * time.Minute  // before asking a drive that didn't answer once more
	kept     = 20               // results and wake-ups that are remembered
	forget   = 400 * day        // a drive that has been away this long
)

// Use is what the rest of the system does with the drives now.
type Use struct {
	Labels map[string]string   // kernel name → what people call it, such as "disk 1"
	Above  map[string][]string // kernel name → devices that use it
	Busy   map[string]Work
	// Other alerts that concern people, but aren't found here.
	Other []Alert
}

// Work is something that goes on with a drive. It's never put to sleep then, and no
// test begins by itself anywhere.
type Work struct {
	What  string // such as "a rebuild"
	Alone bool   // tests have to stop for it
}

// Test is a test that is running.
type Test struct {
	Kind  TestKind  `json:"kind"`
	By    string    `json:"by"` // Person or Schedule
	Began time.Time `json:"began"`
	Hours int       `json:"hours"` // the drive's age then
}

// Who can start a test.
const (
	Person   = "person"
	Schedule = "schedule"
)

// Result is a test that has ended.
type Result struct {
	Test
	Ended   time.Time `json:"ended"`
	Outcome Outcome   `json:"outcome"`
	Text    string    `json:"text,omitempty"`
}

// Woke says when a sleeping drive was used again, and by whom if that is known.
type Woke struct {
	At    time.Time
	Who   string
	Slept time.Duration
}

// Status is what people see of a drive.
type Status struct {
	Drive
	Label   string
	Power   Power
	Since   time.Time // when it fell asleep, or was last used
	Reading *Reading  // the latest one, or nil
	Trouble string    // why there is no new reading
	// Restless says why it can't be put to sleep.
	Restless string
	Test     *Test
	Results  []Result
	Alerts   []Alert
	Wakes    []Woke
}

type drive struct {
	Drive
	count      uint64
	used       time.Time // when it was last used, as far as we saw
	asleep     bool
	since      time.Time // when it fell asleep
	wakes      []Woke
	reading    *Reading
	asked      time.Time // the last try to get one
	fails      int
	trouble    string
	awakeUntil time.Time // it can't or won't sleep, so we don't try before this
	working    bool      // one question at a time
	testing    bool      // a test is just being started
	restless   string
}

// notes is what is kept over restarts.
type notes struct {
	Drives map[string]*record `json:"drives"`
	Other  map[string]*Alert  `json:"other,omitempty"`
}

// Monitor looks after all drives.
type Monitor struct {
	h    Host
	send Sender // may be nil
	Now  func() time.Time
	Go   func(func()) // starts slow work; tests run it at once
	// NoTests leaves the drives' own tests out, because the drives have to stay as they are.
	NoTests bool

	disk    sync.Mutex // held while the notes are stored
	mu      sync.Mutex
	set     Settings
	use     Use
	notes   *notes
	drives  map[string]*drive
	scanned time.Time
	watched string
	over    []Alert // ended, but nobody was told yet
	stale   bool    // the notes have to be stored soon
	minor   bool    // or some time
	stored  time.Time
	tried   time.Time
	saving  bool
	telling bool
	err     error
}

func New(h Host, s Sender, set Settings) *Monitor {
	m := &Monitor{h: h, send: s, Now: time.Now, Go: func(f func()) { go f() }, drives: map[string]*drive{}}
	m.Set(set)
	return m
}

// Set changes the settings.
func (m *Monitor) Set(s Settings) {
	m.mu.Lock()
	m.set = s
	m.mu.Unlock()
	if h, ok := m.h.(interface{ Talk(map[string]string) }); ok {
		h.Talk(s.Ask)
	}
}

func (m *Monitor) load() error {
	if m.notes != nil {
		return nil
	}
	b, err := m.h.Load()
	if err != nil {
		return err
	}
	n := &notes{}
	if b != nil && json.Unmarshal(b, n) != nil {
		n = &notes{} // nice to have, but the drives can tell nearly all of it again
	}
	if n.Drives == nil {
		n.Drives = map[string]*record{}
	}
	if n.Other == nil {
		n.Other = map[string]*Alert{}
	}
	maps.DeleteFunc(n.Drives, func(_ string, r *record) bool { return r == nil || m.Now().Sub(r.Seen) > forget })
	m.notes = n
	return nil
}

// Tick is called every few seconds and returns at once. Whatever could take time
// happens in the background, with at most one question to each drive.
func (m *Monitor) Tick(u Use) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.load(); err != nil {
		return err
	}
	now := m.Now()
	m.use = u
	if err := m.scan(now); err != nil {
		return err
	}
	m.look(now)
	m.others(u.Other, now)
	for _, id := range slices.Sorted(maps.Keys(m.drives)) {
		if d := m.drives[id]; !d.working {
			m.next(d, now)
		}
	}
	m.tell(now)
	m.save(now)
	return m.err
}

// scan notices drives that come and go.
func (m *Monitor) scan(now time.Time) error {
	if !m.scanned.IsZero() && now.Sub(m.scanned) < rescan && now.After(m.scanned) {
		return nil
	}
	ds, err := m.h.Drives()
	if err != nil {
		return err
	}
	m.scanned = now
	here := map[string]bool{}
	for _, x := range ds {
		here[x.ID] = true
		d := m.drives[x.ID]
		if d == nil || d.Name != x.Name {
			d = &drive{Drive: x, used: now}
			d.count, _, _ = m.h.Count(x.Name)
			m.drives[x.ID] = d
		}
		d.Drive = x
		d.Above = m.use.Above[x.Name]
		r := m.notes.Drives[x.ID]
		if r == nil {
			r = &record{First: now, Done: map[TestKind]time.Time{}}
			m.notes.Drives[x.ID], m.minor = r, true
		}
		if now.Sub(r.Seen) > 30*day { // written rarely
			r.Seen, m.minor = now, true
		}
	}
	maps.DeleteFunc(m.drives, func(id string, _ *drive) bool { return !here[id] })
	return nil
}

// look reads the kernel's counters, and so finds out which drives are in use.
func (m *Monitor) look(now time.Time) {
	for _, d := range m.drives {
		n, busy, err := m.h.Count(d.Name)
		if err != nil || n == d.count && !busy {
			continue
		}
		d.count, d.used = n, now
		if d.asleep {
			m.woke(d, m.h.Who(d.Drive), now)
		}
	}
	var asleep []Drive
	key := ""
	for _, id := range slices.Sorted(maps.Keys(m.drives)) {
		if d := m.drives[id]; d.asleep {
			asleep, key = append(asleep, d.Drive), key+d.Name+" "
		}
	}
	if key != m.watched {
		m.h.Watch(asleep)
		m.watched = key
	}
}

func (m *Monitor) woke(d *drive, who string, now time.Time) {
	d.asleep = false
	d.wakes = append(d.wakes, Woke{now, who, now.Sub(d.since)})
	d.wakes = d.wakes[max(0, len(d.wakes)-kept):]
	for _, id := range m.group(d.ID) {
		if x := m.drives[id]; x != nil && x.asleep && !x.working {
			x.asleep, x.used = false, now
			m.ask(x, func(ctx context.Context) error { return m.h.Wake(ctx, x.Drive) }, func(error) {})
		}
	}
}

func (m *Monitor) group(id string) []string {
	for _, g := range m.set.Groups {
		if slices.Contains(g, id) {
			return g
		}
	}
	return []string{id}
}

// ask does something slow with a drive, and then notes the result.
func (m *Monitor) ask(d *drive, f func(context.Context) error, then func(error)) {
	d.working = true
	m.Go(func() {
		ctx, stop := context.WithTimeout(context.Background(), patience)
		err := f(ctx)
		stop()
		m.mu.Lock()
		defer m.mu.Unlock()
		d.working = false
		then(err)
	})
}

// next decides what to do with one drive, if anything.
func (m *Monitor) next(d *drive, now time.Time) {
	r, w := m.notes.Drives[d.ID], m.use.Busy[d.Name]
	switch {
	case r.Test != nil && w.Alone:
		m.ask(d, func(ctx context.Context) error { return m.h.StopTest(ctx, d.Drive) }, func(error) {
			m.ended(r, Aborted, "stopped because of "+w.What)
		})
	case !d.asleep && now.Sub(d.asked) >= m.pause(d, r, now):
		m.read(d, nil)
	case m.wants(d, r, now) != "":
		k := m.wants(d, r, now)
		r.Tried, d.testing = now, true // also if it doesn't work out
		m.ask(d, func(ctx context.Context) error { return m.h.Test(ctx, d.Drive, k) }, func(err error) {
			d.testing = false
			if err != nil {
				d.trouble = fmt.Sprintf("The %s test couldn't be started: %v", k, err)
				return
			}
			m.began(d, r, k, Schedule)
		})
	case m.mayRest(d, r, now):
		m.rest(d, r)
	}
}

// pause is how long to wait between two readings.
func (m *Monitor) pause(d *drive, r *record, now time.Time) time.Duration {
	switch {
	case d.asked.IsZero():
		return 0
	case d.fails > 0 && d.fails < 5:
		return min(again, m.set.Every)
	case r.Test != nil && r.Test.Kind == Short:
		return min(time.Minute, m.set.Every)
	case r.Test != nil:
		return min(10*time.Minute, m.set.Every)
	}
	return m.set.Every
}

// read asks a drive how it is, and then goes on with more if that went well.
func (m *Monitor) read(d *drive, more func(*Reading)) {
	var x *Reading
	m.ask(d, func(ctx context.Context) (err error) { x, err = m.h.Read(ctx, d.Drive); return err }, func(err error) {
		if m.took(d, x, err) && more != nil {
			more(x)
		}
	})
}

// took notes the result of a reading.
func (m *Monitor) took(d *drive, x *Reading, err error) bool {
	now, r := m.Now(), m.notes.Drives[d.ID]
	d.asked = now
	if errors.Is(err, ErrAsleep) { // it went to sleep by itself
		if !d.asleep {
			d.asleep, d.since = true, now
		}
		return false
	}
	if err != nil {
		d.fails++
		d.trouble = err.Error()
		// Only a drive that answered before has changed.
		if r.Known && d.fails >= 3 {
			before := r.Alerts[Mute] != nil
			r.raise(now, Mute, Warning, "The drive no longer answers questions about its health", "Check its cable and power. If the array reports errors on it as well, treat it as failed")
			m.stale = m.stale || !before
		}
		return false
	}
	d.fails, d.trouble = 0, ""
	x.At, d.reading = now, x
	was, old := maps.Clone(r.Alerts), r.Last
	known := r.Known
	r.judge(x, d.Kind, m.limits(d), now, m.set.Quiet, m.set.Also)
	for what, a := range was {
		if r.Alerts[what] == nil {
			m.stale = true
			if a.Told {
				m.over = append(m.over, *a)
			}
		}
	}
	for what := range r.Alerts {
		m.stale = m.stale || was[what] == nil
	}
	m.minor = m.minor || old != r.Last || !known
	m.finish(r, x)
	if d.Keep {
		d.trouble = "USB sticks don't report their health"
	} else if d.Kind == HDD && x.Silent {
		d.trouble = "It doesn't report its health. Some USB cases don't pass that on"
	}
	return true
}

// ---- tests

func (m *Monitor) began(d *drive, r *record, k TestKind, by string) {
	t := &Test{Kind: k, By: by, Began: m.Now()}
	if d.reading != nil {
		t.Hours = d.reading.Hours
	}
	r.Test, m.stale = t, true
	d.asked = m.Now() // the next look comes after a moment
	d.trouble, d.asleep, d.used = "", false, m.Now()
}

func (m *Monitor) ended(r *record, o Outcome, text string) {
	if r.Test == nil {
		return
	}
	now := m.Now()
	r.Results = append(r.Results, Result{*r.Test, now, o, text})
	r.Results = r.Results[max(0, len(r.Results)-kept):]
	if o != Aborted {
		if r.Done == nil {
			r.Done = map[TestKind]time.Time{}
		}
		if r.Done[Short] = now; r.Test.Kind == Extended {
			r.Done[Extended] = now
		}
	}
	r.Test, m.stale = nil, true
}

// finish looks whether a test has ended, and how.
func (m *Monitor) finish(r *record, x *Reading) {
	t := r.Test
	if t == nil || x.Running {
		return
	}
	for _, e := range x.Log { // the newest comes first
		// The hours tell it apart from an earlier one.
		if e.Kind == t.Kind && uint16(e.Hours-t.Hours) < 1<<15 {
			m.ended(r, e.Outcome, e.Text)
			return
		}
		break
	}
	if m.Now().Sub(t.Began) > 2*time.Minute {
		m.ended(r, Aborted, "the drive has no result for it")
	}
}

// due says when a test should be done next. Drives that are new to us get different
// first dates, so that they aren't all tested on the same day.
func (m *Monitor) due(id string, r *record, k TestKind) (at time.Time, every time.Duration) {
	every = map[TestKind]time.Duration{Short: m.set.Short, Extended: m.set.Extended}[k]
	if every <= 0 {
		return at, 0
	}
	if at = r.Done[k]; at.IsZero() {
		h := fnv.New64a()
		h.Write([]byte(k + TestKind(id)))
		return r.First.Add(time.Duration(h.Sum64()>>1) % every), every
	}
	return at.Add(every), every
}

// Next says when the plan asks for the next test of a kind, of any drive. It begins when that
// drive is awake and nothing else is done.
func (m *Monitor) Next(k TestKind) (at time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.load() != nil {
		return at
	}
	for id, d := range m.drives {
		r := m.notes.Drives[id]
		if r == nil || d.reading != nil && d.reading.Silent {
			continue
		}
		if t, every := m.due(id, r, k); every > 0 && (at.IsZero() || t.Before(at)) {
			at = t
		}
	}
	return at
}

// wants returns the test that the schedule asks for now, if it may begin. A sleeping
// drive isn't woken for it at first. But if nobody uses it for as long as the test's
// interval again, the test wakes it.
func (m *Monitor) wants(d *drive, r *record, now time.Time) TestKind {
	if m.NoTests || len(m.use.Busy) > 0 || !d.asleep && d.reading == nil || d.reading != nil && d.reading.Silent || now.Sub(r.Tried) < day {
		return ""
	}
	for _, x := range m.drives { // one after the other
		if r := m.notes.Drives[x.ID]; x.testing || r.Test != nil || x.reading != nil && x.reading.Running {
			return ""
		}
	}
	for _, k := range []TestKind{Extended, Short} {
		at, every := m.due(d.ID, r, k)
		if d.asleep {
			at = at.Add(every)
		}
		if every > 0 && !now.Before(at) {
			return k
		}
	}
	return ""
}

// ---- sleeping

func (m *Monitor) restAfter(id string) time.Duration {
	if t, ok := m.set.RestOf[id]; ok {
		return t
	}
	return m.set.Rest
}

// idle reports whether a drive could sleep, apart from what the others of its group do.
func (m *Monitor) idle(d *drive, r *record, now time.Time) bool {
	after := m.restAfter(d.ID)
	return after > 0 && d.Kind == HDD && !d.Keep && m.use.Busy[d.Name].What == "" && r.Test == nil &&
		(d.reading == nil || !d.reading.Running) && now.Sub(d.used) >= after
}

func (m *Monitor) mayRest(d *drive, r *record, now time.Time) bool {
	if d.asleep || now.Before(d.awakeUntil) {
		return false
	}
	for _, id := range m.group(d.ID) {
		if x := m.drives[id]; x != nil && !x.asleep && !m.idle(x, m.notes.Drives[id], now) {
			return false
		}
	}
	return m.idle(d, r, now)
}

// limits are the temperatures that are too much for a drive.
func (m *Monitor) limits(d *drive) [2]int {
	if l, ok := m.set.HotOf[d.ID]; ok {
		return l
	}
	return m.set.Hot[d.Kind]
}

// Spin puts drives to sleep or wakes them because somebody wants it. Without names it's
// about all. It returns at once, and says why some stay as they are.
func (m *Monitor) Spin(ids []string, down bool) (stay map[string]string, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.load(); err != nil {
		return nil, err
	}
	stay = map[string]string{}
	all := len(ids) == 0
	if all {
		ids = slices.Sorted(maps.Keys(m.drives))
	}
	for _, id := range ids {
		d := m.drives[id]
		if d == nil {
			return stay, fmt.Errorf("the drive %s isn't connected", id)
		}
		if !down {
			if d.Kind == HDD && !d.Keep && !d.working && (d.asleep || !all) {
				if d.asleep {
					m.woke(d, "someone, on the server's pages", m.Now())
				}
				d.used = m.Now()
				m.ask(d, func(ctx context.Context) error { return m.h.Wake(ctx, d.Drive) }, func(err error) {
					if err != nil {
						d.restless = "It didn't wake up: " + err.Error()
					}
				})
			}
			continue
		}
		r, w := m.notes.Drives[id], m.use.Busy[d.Name]
		why := ""
		switch {
		case d.asleep:
			continue
		case d.Kind != HDD:
			why = "it has no motor"
		case d.Keep:
			why = "it's a USB stick"
		case w.What != "":
			why = w.What + " is running"
		case r.Test != nil || d.reading != nil && d.reading.Running:
			why = "a test is running"
		case d.working:
			why = "it's being asked something. Try again in a moment"
		}
		if why != "" {
			if !all || d.Kind == HDD && !d.Keep {
				stay[id] = why
			}
			continue
		}
		d.awakeUntil, d.restless = time.Time{}, ""
		m.rest(d, r)
	}
	return stay, nil
}

// rest puts a drive to sleep. Someone may have started a test with another program,
// so it's asked once more.
func (m *Monitor) rest(d *drive, r *record) {
	count := d.count
	var x *Reading
	var p Power
	told := false
	m.ask(d, func(ctx context.Context) (err error) {
		if x, err = m.h.Read(ctx, d.Drive); err != nil && !errors.Is(err, ErrNoReport) {
			return err
		}
		if x != nil && x.Running {
			return nil
		}
		if n, busy, e := m.h.Count(d.Name); e != nil || busy || n != count {
			return e
		}
		if err = m.h.Sleep(ctx, d.Drive); err == nil {
			told = true
			p, err = m.h.Power(ctx, d.Drive)
		}
		return err
	}, func(err error) {
		if x != nil {
			m.took(d, x, nil)
		}
		switch now := m.Now(); {
		case errors.Is(err, ErrAsleep):
			m.took(d, nil, err)
		case err != nil:
			d.awakeUntil, d.restless = now.Add(day), "It can't be put to sleep: "+err.Error()
		case p == Awake:
			d.awakeUntil, d.restless = now.Add(day), "It was told to sleep, but it stays awake"
		case told:
			d.asleep, d.since, d.restless = true, now, ""
		}
	})
}

// ---- alerts and notes

// others takes over what the rest of the system found.
func (m *Monitor) others(all []Alert, now time.Time) {
	here := map[string]bool{}
	for _, a := range all {
		key := a.What + " " + a.Drive
		here[key] = true
		old := m.notes.Other[key]
		if old == nil || rank(a.Level) > rank(old.Level) {
			a.Told, m.stale = false, true
			if a.Since.IsZero() {
				a.Since = now
			}
			m.notes.Other[key] = &a
			continue
		}
		old.Level, old.Text, old.Do = a.Level, a.Text, a.Do
	}
	for k, a := range m.notes.Other {
		if !here[k] {
			if a.Told {
				m.over = append(m.over, *a)
			}
			delete(m.notes.Other, k)
			m.stale = true
		}
	}
}

// alerts lists what is wrong now. Drives that aren't connected are left out.
func (m *Monitor) alerts() (out []*Alert) {
	for _, k := range slices.Sorted(maps.Keys(m.notes.Other)) {
		out = append(out, m.notes.Other[k])
	}
	for _, id := range slices.Sorted(maps.Keys(m.drives)) {
		r := m.notes.Drives[id]
		for _, k := range slices.Sorted(maps.Keys(r.Alerts)) {
			r.Alerts[k].Drive = id
			out = append(out, r.Alerts[k])
		}
	}
	slices.SortStableFunc(out, func(a, b *Alert) int { return cmp.Compare(rank(b.Level), rank(a.Level)) })
	return out
}

// tell gives the sender what is new.
func (m *Monitor) tell(now time.Time) {
	if m.send == nil || m.telling || now.Sub(m.tried) < time.Minute && now.After(m.tried) {
		return
	}
	var fresh []Alert
	for _, a := range m.alerts() {
		if !a.Told {
			fresh = append(fresh, *a)
		}
	}
	over := m.over
	if len(fresh)+len(over) == 0 {
		return
	}
	m.telling, m.over = true, nil
	m.Go(func() {
		var failed []Alert
		told := map[string]Level{}
		for _, a := range over {
			if m.send.Over(a) != nil {
				failed = append(failed, a)
			}
		}
		for _, a := range fresh {
			if m.send.Raised(a) == nil {
				told[a.What+" "+a.Drive] = a.Level
			}
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		m.telling, m.over = false, append(failed, m.over...)
		if len(failed) > 0 || len(told) < len(fresh) {
			m.tried = m.Now()
		}
		for _, a := range m.alerts() {
			if told[a.What+" "+a.Drive] == a.Level {
				a.Told, m.stale = true, true
			}
		}
	})
}

// keep stores the notes while the caller waits. m.mu must not be held.
func (m *Monitor) keep() error {
	m.disk.Lock() // one after the other, so that the newest are stored last
	defer m.disk.Unlock()
	m.mu.Lock()
	b, err := json.Marshal(m.notes)
	m.stale, m.minor, m.stored = false, false, m.Now()
	m.mu.Unlock()
	if err == nil {
		err = m.h.Store(b)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.err = nil
	if err != nil {
		m.err, m.stale = fmt.Errorf("the notes about the drives' health can't be stored: %w", err), true
	}
	return m.err
}

// save stores the notes in the background: soon if something important changed, and
// otherwise at most every six hours, to spare the boot stick.
func (m *Monitor) save(now time.Time) {
	if m.saving || !m.stale && !(m.minor && now.Sub(m.stored) >= 6*time.Hour) || m.err != nil && now.Sub(m.stored) < time.Minute {
		return
	}
	m.saving = true
	m.Go(func() {
		m.keep()
		m.mu.Lock()
		m.saving = false
		m.mu.Unlock()
	})
}

// ---- what people ask for

// List shows every drive, without asking any.
func (m *Monitor) List() (out []Status) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.load() != nil {
		return nil
	}
	for _, id := range slices.Sorted(maps.Keys(m.drives)) {
		d, r := m.drives[id], m.notes.Drives[id]
		s := Status{Drive: d.Drive, Label: m.use.Labels[d.Name], Power: Awake, Since: d.used, Reading: d.reading, Trouble: d.trouble,
			Results: slices.Clone(r.Results), Restless: d.restless, Wakes: slices.Clone(d.wakes)}
		if d.asleep {
			s.Power, s.Since = Asleep, d.since
		}
		if r.Test != nil {
			t := *r.Test
			s.Test = &t
		}
		for _, k := range slices.Sorted(maps.Keys(r.Alerts)) {
			a := *r.Alerts[k]
			a.Drive = id
			s.Alerts = append(s.Alerts, a)
		}
		out = append(out, s)
	}
	return out
}

// Sleeping says whether a drive sleeps, by the kernel's name for it.
func (m *Monitor) Sleeping(name string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, d := range m.drives {
		if d.Name == name {
			return d.asleep
		}
	}
	return false
}

// Alerts lists everything that is wrong now, the worst first.
func (m *Monitor) Alerts() (out []Alert) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.load() != nil {
		return nil
	}
	for _, a := range m.alerts() {
		out = append(out, *a)
	}
	return out
}

// Accept makes the present numbers of bad sectors and transfer errors the normal
// ones, so that only new ones raise an alert.
func (m *Monitor) Accept(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.load(); err != nil {
		return err
	}
	r := m.notes.Drives[id]
	if r == nil {
		return fmt.Errorf("no drive %s is known", id)
	}
	r.accept()
	m.stale = true
	return nil
}

// find returns a connected drive, also if it has only just been connected. m.mu must
// be held.
func (m *Monitor) find(name string) (*drive, error) {
	if err := m.load(); err != nil {
		return nil, err
	}
	m.scanned = time.Time{}
	if err := m.scan(m.Now()); err != nil {
		return nil, err
	}
	for _, d := range m.drives {
		if d.Name == name {
			return d, nil
		}
	}
	return nil, fmt.Errorf("the drive %s isn't connected", name)
}

// own waits until nothing else asks this drive, and then does so itself, while the
// caller waits. then runs with m.mu held.
func (m *Monitor) own(name string, f func(context.Context, *drive) error, then func(*drive, *record)) error {
	ctx, stop := context.WithTimeout(context.Background(), patience)
	defer stop()
	m.mu.Lock()
	defer m.mu.Unlock()
	d, err := m.find(name)
	for err == nil && d.working {
		m.mu.Unlock()
		select {
		case <-ctx.Done():
			m.mu.Lock()
			return ErrStuck
		case <-time.After(50 * time.Millisecond):
		}
		m.mu.Lock()
		d, err = m.find(name)
	}
	if err != nil {
		return err
	}
	d.working = true
	m.mu.Unlock()
	err = f(ctx, d)
	m.mu.Lock()
	d.working = false
	if err == nil {
		then(d, m.notes.Drives[d.ID])
	}
	return err
}

// Fresh asks a drive how it is while the caller waits, unless it sleeps or was asked
// a moment ago.
func (m *Monitor) Fresh(name string) (Status, error) {
	var x *Reading
	sleeps := false
	err := m.own(name, func(ctx context.Context, d *drive) (err error) {
		if d.reading != nil && m.Now().Sub(d.reading.At) < time.Minute {
			return nil
		}
		if x, err = m.h.Read(ctx, d.Drive); errors.Is(err, ErrAsleep) {
			sleeps = true
			return nil
		}
		return err
	}, func(d *drive, _ *record) {
		if sleeps {
			m.took(d, nil, ErrAsleep)
		} else if x != nil {
			m.took(d, x, nil)
		}
	})
	for _, s := range m.List() {
		if s.Name == name {
			return s, err
		}
	}
	return Status{}, err
}

// Start begins a test that a person asked for.
func (m *Monitor) Start(name string, k TestKind) error {
	if err := m.own(name, func(ctx context.Context, d *drive) error { return m.h.Test(ctx, d.Drive, k) }, func(d *drive, r *record) {
		m.began(d, r, k, Person)
	}); err != nil {
		return err
	}
	m.keep() // if it fails, the clock tries again
	return nil
}

// Stop ends a test.
func (m *Monitor) Stop(name string) error {
	if err := m.own(name, func(ctx context.Context, d *drive) error { return m.h.StopTest(ctx, d.Drive) }, func(d *drive, r *record) {
		if m.ended(r, Aborted, "stopped by a person"); d.reading != nil {
			d.reading.Running = false
		}
	}); err != nil {
		return err
	}
	m.keep()
	return nil
}

// lately is how much use may lie between an extended test and relying on it.
const lately = 2200 // hours, about three months

// Advice says what to know about a drive before giving it new work.
func (s *Status) Advice() (out []string) {
	x := s.Reading
	if x == nil && s.Power == Asleep {
		return []string{"This disk is asleep, so it wasn't asked about its health. Nothing is known about that yet"}
	}
	if x == nil || x.Silent {
		return []string{"This disk doesn't report its health, so nothing is known about that"}
	}
	for _, a := range s.Alerts {
		if a.What == Failing {
			out = append(out, "This disk says that it will fail soon. Don't use it")
		} else if a.What != Hot {
			out = append(out, "This disk isn't in order: "+a.Text+". "+a.Do)
		}
	}
	switch e := x.last(Extended); {
	case s.Test != nil && s.Test.Kind == Extended || x.Running:
		out = append(out, "A test is running on this disk. Wait for its result, unless this is urgent")
	case e == nil:
		out = append(out, "No extended test of this disk is known. If there is time, run \"disk test\" first. A used disk can have faults that show only when all of it is read")
	case e.Outcome == Passed && x.ago(e) > lately:
		out = append(out, fmt.Sprintf("The last extended test of this disk passed, but %d hours of use ago. If there is time, run \"disk test\" first", x.ago(e)))
	}
	return out
}
