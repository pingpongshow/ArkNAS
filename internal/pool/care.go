package pool

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"arrayinspect/internal/health"
	"arrayinspect/internal/luks"
)

const (
	CmdScrub     Command = "pool scrub"
	CmdScrubStop Command = "pool scrub --stop"
	CmdTrim      Command = "pool trim"
)

// Care is how pools are looked after. 0 days means never.
type Care struct {
	Scrub  int  `json:"scrub_days" toml:"scrub_days"`
	Trim   int  `json:"trim_days" toml:"trim_days"`
	From   int  `json:"from" toml:"from_minute"`                                // minutes after midnight, when work may begin by itself
	Full   int  `json:"full_percent" toml:"full_percent"`                       // from here on people are warned
	Urgent int  `json:"urgent_percent" toml:"urgent_percent"`                   // and from here on urgently
	Hide   bool `json:"trim_not_encrypted" toml:"trim_not_encrypted,omitempty"` // encrypted drives aren't told which space is free
	Memory int  `json:"zfs_memory_percent" toml:"zfs_memory_percent,omitempty"` // most that ZFS keeps of files in memory. 0 is its own choice
}

// Usual is for people who chose nothing.
var Usual = Care{Scrub: 30, Trim: 7, From: 3 * 60, Full: 90, Urgent: 97}

func (c Care) Valid() error {
	switch {
	case c.Scrub < 0 || c.Scrub > 366 || c.Trim < 0 || c.Trim > 366:
		return errors.New("the days between two scrubs or trims are out of range")
	case c.Memory != 0 && (c.Memory < 5 || c.Memory > 90):
		return errors.New("ZFS can have between 5 and 90 percent of the memory")
	case c.From < 0 || c.From >= 24*60:
		return errors.New("from isn't a time of day")
	case c.Full < 50 || c.Full >= c.Urgent || c.Urgent > 100:
		return errors.New("full_percent must be at least 50, and less than urgent_percent")
	}
	return nil
}

// arc is that part of the memory in bytes. For 0 it's what ZFS takes by itself, which has to
// be given as a number once there was another limit.
func arc(all uint64, percent int) uint64 {
	if percent == 0 {
		return max(all*5/8, all-min(all, 1<<30))
	}
	return max(all/100*uint64(percent), 64<<20)
}

// Scrub is a run through all files of a pool. Every copy is compared with its checksum,
// and a wrong one is written again from a right one.
type Scrub struct {
	Began time.Time `toml:"began" json:"began"`
	Ended time.Time `toml:"ended,omitempty" json:"ended,omitzero"`
	By    string    `toml:"by,omitempty" json:"by,omitempty"` // "schedule" or ""
	Tries int       `toml:"tries,omitempty" json:"-"`
	// Outcome is "finished", "stopped", "failed", or "" while it runs.
	Outcome string   `toml:"outcome,omitempty" json:"outcome,omitempty"`
	Why     string   `toml:"why,omitempty" json:"why,omitempty"`
	Fixed   uint64   `toml:"fixed_bytes,omitempty" json:"fixed_bytes"` // wrong copies that are right now
	Lost    uint64   `toml:"lost,omitempty" json:"lost"`               // places without any right copy
	Files   []string `toml:"files,omitempty" json:"files,omitempty"`   // files that are damaged, if the filesystem names them
}

func (s *Scrub) running() bool { return s != nil && s.Outcome == "" }

// Pass is how far a scrub is, as the filesystem says.
type Pass struct {
	Running, Finished bool
	Percent           int
	Fixed, Lost       uint64
	Files             []string
	Why               string // why it ended early
	// When the filesystem says it was. Only ZFS keeps that in the pool itself.
	Began, Ended time.Time
}

// SetCare changes how pools are looked after.
func (m *Manager) SetCare(c Care) {
	m.mu.Lock()
	m.care = c
	m.mu.Unlock()
	m.h.Hide(c.Hide)
	if m.Limit != nil {
		m.Limit(c.Memory)
	}
}

func (m *Manager) entry(name string) (s Saved) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if i := slices.IndexFunc(m.saved, func(s Saved) bool { return s.Name == name }); i >= 0 {
		return m.saved[i]
	}
	return s
}

func (m *Manager) edit(name string, f func(*Saved)) error {
	return m.store(func(ss []Saved) []Saved {
		for i := range ss {
			if ss[i].Name == name {
				f(&ss[i])
			}
		}
		return ss
	})
}

// cared finds an open pool that can be looked after now.
func (m *Manager) cared(c Command, a Args) (*Pool, error) {
	p, err := m.named(c, a)
	if err != nil {
		return nil, err
	}
	switch {
	case m.h.Where(p) == "":
		return nil, &Refused{c, p.Name + ": open it first"}
	case m.condition(p.Name).Grade == Dead:
		return nil, &Refused{c, p.Name + " has failed: " + m.condition(p.Name).Text}
	}
	return p, nil
}

func (m *Manager) condition(name string) Condition {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state[name]
}

func (m *Manager) planScrub(a Args) (*draft, error) {
	p, err := m.cared(CmdScrub, a)
	if err != nil {
		return nil, err
	}
	if p.FS != "btrfs" && p.FS != "zfs" {
		return nil, &Refused{CmdScrub, p.Name + ": " + p.FS + " stores no checksums of files, so it can't tell whether one is damaged"}
	}
	if c := m.changing(p.Name); c != nil {
		return nil, &Refused{CmdScrub, p.Name + ": wait for the end of the work on it (" + c.String() + ")"}
	}
	if m.entry(p.Name).Scrub.running() {
		return nil, &Refused{CmdScrub, p.Name + ": it runs already"}
	}
	d := &draft{risks: []string{"It may take hours, and the pool is slower meanwhile"}}
	if survives(p.Profile, len(p.data())) == 0 {
		d.risks = append(d.risks, "Files have only one copy in this pool, so damage is found but can't be repaired")
	}
	d.steps = []step{{"Read every file of " + p.Name + ", compare it with its checksum, and repair damaged copies", func() error {
		m.working(p.Name)
		return m.scrub(p, &Scrub{Began: m.Now().UTC().Truncate(time.Second)})
	}}}
	return d, nil
}

// scrub notes it first, so that one that is cut short is started again.
func (m *Manager) scrub(p *Pool, s *Scrub) error {
	if err := m.edit(p.Name, func(x *Saved) { x.Scrub = s }); err != nil {
		return err
	}
	err := m.h.Scrub(p)
	if err != nil {
		err = errors.Join(err, m.scrubbed(p, *s, "failed", err.Error()))
	}
	return err
}

// lastScrub is the last scrub that is known. ZFS also remembers those that another system
// or a person began, so a newer one of these counts too.
func (m *Manager) lastScrub(p *Pool) *Scrub {
	s := m.entry(p.Name).Scrub
	if p.FS != "zfs" || s.running() || m.h.Where(p) == "" {
		return s
	}
	g, err := m.h.Pass(p)
	if err != nil || !g.Finished || g.Began.IsZero() || g.Ended.Before(g.Began) || g.Ended.After(m.Now()) || s != nil && !g.Began.After(s.Ended) {
		return s
	}
	return &Scrub{Began: g.Began.UTC(), Ended: g.Ended.UTC(), Outcome: "finished", Fixed: g.Fixed, Lost: g.Lost, Files: g.Files}
}

func (m *Manager) scrubbed(p *Pool, s Scrub, how, why string) error {
	s.Ended, s.Outcome, s.Why = m.Now().UTC().Truncate(time.Second), how, why
	m.mu.Lock()
	delete(m.pass, p.Name)
	m.mu.Unlock()
	return m.edit(p.Name, func(x *Saved) { x.Scrub = &s })
}

func (m *Manager) planScrubStop(a Args) (*draft, error) {
	p, err := m.cared(CmdScrubStop, a)
	if err != nil {
		return nil, err
	}
	s := m.entry(p.Name).Scrub
	if !s.running() {
		return nil, &Refused{CmdScrubStop, p.Name + ": no scrub is running"}
	}
	return &draft{steps: []step{{"Stop the scrub of " + p.Name + ". What was repaired stays repaired", func() error {
		if err := m.h.ScrubStop(p); err != nil {
			return err
		}
		if g, err := m.h.Pass(p); err == nil && g.Finished {
			_, err := m.tend(p) // it ended just before that, so its result counts
			return err
		}
		return m.scrubbed(p, *s, "stopped", "")
	}}}}, nil
}

func (m *Manager) planTrim(a Args) (*draft, error) {
	p, err := m.cared(CmdTrim, a)
	if err != nil {
		return nil, err
	}
	if !m.h.CanTrim(p) && m.h.Hidden(p) {
		return nil, &Refused{CmdTrim, p.Name + ": " + m.untold()}
	} else if !m.h.CanTrim(p) {
		return nil, &Refused{CmdTrim, p.Name + ": its drives don't support that, or don't need it"}
	}
	return &draft{steps: []step{{"Tell the SSDs of " + p.Name + " which space is free", func() error { return m.trim(p) }}}}, nil
}

// untold is why the SSDs of an encrypted pool aren't told which space is free.
func (m *Manager) untold() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.care.Hide {
		return "it's encrypted, and TRIM is off for encrypted pools"
	}
	return "it's encrypted, and TRIM works from its next opening on, such as after a restart"
}

func (m *Manager) trim(p *Pool) error {
	if err := m.edit(p.Name, func(s *Saved) { s.Trimmed = m.Now().UTC().Truncate(time.Second) }); err != nil {
		return err
	}
	return m.h.Trim(p)
}

// tend goes on with scrubs, and begins what is due. m.change must be held.
func (m *Manager) tend(p *Pool) (news string, err error) {
	s := m.entry(p.Name)
	if m.condition(p.Name).Grade == Dead {
		return "", nil
	}
	m.mu.Lock()
	care := m.care
	m.mu.Unlock()
	now := m.Now()
	if c := s.Scrub; c.running() {
		g, err := m.h.Pass(p)
		if err != nil {
			return "", err
		}
		m.mu.Lock()
		m.pass[p.Name] = g
		m.mu.Unlock()
		switch {
		case g.Running:
			return "", nil
		case g.Finished:
			r := *c
			r.Fixed, r.Lost, r.Files = g.Fixed, g.Lost, g.Files
			if err := m.scrubbed(p, r, "finished", ""); err != nil {
				return "", err
			}
			text := "the scrub has ended, and every file is right"
			switch {
			case r.Lost > 0:
				text = fmt.Sprintf("the scrub found %d places without any right copy", r.Lost)
			case r.Fixed > 0:
				text = "the scrub has ended. Damaged copies (" + size(r.Fixed) + ") were repaired, and every file is right"
			}
			if r.Lost == 0 { // the errors counted so far are history
				err = m.h.Forget(p)
			}
			return text, err
		case g.Why != "":
			return "the scrub failed: " + g.Why, m.scrubbed(p, *c, "failed", g.Why)
		case c.Tries >= maxTries:
			return "the scrub was given up", m.scrubbed(p, *c, "failed", "it was cut short several times")
		}
		r := *c
		r.Tries++
		return "", m.scrub(p, &r)
	}
	if s.Scrub == nil && p.FS == "zfs" && !m.asked[p.UUID] { // a pool from another system
		m.asked[p.UUID] = true
		if s.Scrub = m.lastScrub(p); s.Scrub != nil {
			if err := m.edit(p.Name, func(x *Saved) { x.Scrub = s.Scrub }); err != nil {
				return "", err
			}
		}
	}
	if s.Change != nil || p.Degraded {
		return "", nil
	}
	// By the clock of people: at night, and not if the server was just switched off then.
	at := now.Hour()*60 + now.Minute() - care.From
	if at < 0 {
		at += 24 * 60
	}
	if at >= 180 {
		return "", nil
	}
	due := func(last time.Time, days int) bool { // some hours early, so that it doesn't move on by a day each time
		return days > 0 && now.Sub(last) > time.Duration(days)*24*time.Hour-6*time.Hour
	}
	last := s.Since
	if s.Scrub != nil {
		last = s.Scrub.Began
	}
	if (p.FS == "btrfs" || p.FS == "zfs") && due(last, care.Scrub) {
		return "the regular scrub begins", m.scrub(p, &Scrub{Began: now.UTC().Truncate(time.Second), By: "schedule"})
	}
	if due(s.Trimmed, care.Trim) && m.h.CanTrim(p) {
		return "its SSDs are told which space is free", m.trim(p)
	}
	return "", nil
}

// Upkeep is what is done regularly for a pool.
type Upkeep struct {
	Status
	Scrubs  bool // it has checksums
	ScrubAt time.Time
	Trims   bool // its drives can be told which space is free
	TrimAt  time.Time
	Trimmed time.Time // the last time
	Untold  string    // why they aren't, although they could be
}

// Upkeeps says when that comes next. Pools that aren't open or have trouble wait.
func (m *Manager) Upkeeps() (out []Upkeep, err error) {
	ps, err := m.List()
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	care := m.care
	m.mu.Unlock()
	now := m.Now()
	next := func(last time.Time, days int) time.Time {
		if days == 0 {
			return time.Time{}
		}
		from := last.Add(time.Duration(days)*24*time.Hour - 6*time.Hour)
		if from.Before(now) {
			from = now
		}
		from = from.In(now.Location())
		for i := -1; ; i++ { // the first night in which it's still early enough
			at := time.Date(from.Year(), from.Month(), from.Day()+i, 0, care.From, 0, 0, now.Location())
			if at.Add(3 * time.Hour).After(from) {
				if at.Before(from) {
					return from
				}
				return at
			}
		}
	}
	for _, p := range ps {
		if !p.Listed || p.Where == "" || p.Grade == Dead {
			continue
		}
		s := m.entry(p.Name)
		u := Upkeep{Status: p, Scrubs: p.FS == "btrfs" || p.FS == "zfs", Trims: m.h.CanTrim(&p.Pool), Trimmed: s.Trimmed}
		last := s.Since
		if s.Scrub != nil {
			last = s.Scrub.Began
		}
		if u.Scrubs {
			u.ScrubAt = next(last, care.Scrub)
		}
		if u.Trims {
			u.TrimAt = next(s.Trimmed, care.Trim)
		} else if m.h.Hidden(&p.Pool) {
			u.Untold = m.untold()
		}
		out = append(out, u)
	}
	return out, nil
}

// fullness warns before a pool is full. A pool without free space can hardly be repaired:
// Btrfs and ZFS need some even for deleting.
func (m *Manager) fullness(p *Pool) (l health.Level, text, do string) {
	u := m.use[p.Name]
	if u.Bytes == 0 {
		return "", "", ""
	}
	percent := float64(u.Used) / float64(u.Bytes) * 100
	free := size(u.Bytes - min(u.Used, u.Bytes))
	before := m.full[p.Name] // an alert ends only when there is clearly more room
	was := func(x health.Level) float64 {
		if before == x || before == health.Urgent && x == health.Warning {
			return 2
		}
		return 0
	}
	switch {
	case percent >= float64(m.care.Urgent)-was(health.Urgent):
		l = health.Urgent
	case u.Tight:
		m.full[p.Name] = health.Urgent
		return health.Urgent, "has no room left for its own records, although " + free + " are free for files", "Delete something you don't need, or add a drive. Then run \"pool convert\" with its present profile, which frees space that is only reserved"
	case percent >= float64(m.care.Full)-was(health.Warning):
		l = health.Warning
	}
	m.full[p.Name] = l
	if l == "" {
		return "", "", ""
	}
	return l, fmt.Sprintf("is %.0f%% full. %s are free", percent, free), "Delete or move files, or add a drive. Programs that keep their files there stop working when it's full"
}

// damage describes the result of the last scrub, if files were lost.
func damage(s *Scrub, btrfs bool) string {
	if s == nil || s.Lost == 0 {
		return ""
	}
	t := fmt.Sprintf("has damaged files. The scrub of %s found %d places without any right copy", s.Began.Format("2 January 2006"), s.Lost)
	if len(s.Files) > 0 {
		t += ": " + strings.Join(s.Files[:min(len(s.Files), 5)], ", ")
		if n := len(s.Files) - 5; n > 0 {
			t += fmt.Sprintf(" and %d more", n)
		}
		if btrfs { // Linux leaves out messages when there are many
			t += ", and maybe others"
		}
	}
	return t
}

// Use tells what watches the drives' health how pools use them.
func (m *Manager) Use(u *health.Use) {
	u.Other = append(u.Other, m.Alerts()...)
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range m.pools {
		if !p.Listed {
			continue
		}
		for _, s := range m.saved {
			if s.Name != p.Name {
				continue
			}
			for _, d := range p.Devices {
				u.Labels[d.Drive] = "pool " + p.Name
				switch {
				case s.Change != nil:
					u.Busy[d.Drive] = health.Work{What: "a change of the pool " + p.Name, Alone: true}
				case s.Scrub.running():
					u.Busy[d.Drive] = health.Work{What: "a scrub of the pool " + p.Name, Alone: true}
				}
			}
		}
	}
}

// Waiting lists the pools that should be open, but whose key is missing.
func (m *Manager) Waiting() (out []string) {
	m.mu.Lock()
	ps, ss, shut := slices.Clone(m.pools), slices.Clone(m.saved), map[string]bool{}
	for n, x := range m.shut {
		shut[n] = x
	}
	m.mu.Unlock()
	for _, s := range ss {
		for _, p := range ps {
			if s.Start && !shut[s.Name] && p.Listed && p.Name == s.Name && p.Locked && len(p.Problems) == 0 && m.h.Where(&p) == "" {
				out = append(out, p.Name)
			}
		}
	}
	return out
}

// Opened lists the encrypted pools that are in use.
func (m *Manager) Opened() (out []string) {
	m.mu.Lock()
	ps := slices.Clone(m.pools)
	m.mu.Unlock()
	for _, p := range ps {
		if p.Vault && m.h.Where(&p) != "" {
			out = append(out, p.Name)
		}
	}
	return out
}

// Changing names the pool that is being changed right now, or whose drives are.
func (m *Manager) Changing() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.busy != "" {
		return m.busy
	}
	for _, s := range m.saved {
		if s.Change != nil {
			return s.Name
		}
	}
	return ""
}

// Try says which encrypted pools a key opens, and which it doesn't.
func (m *Manager) Try(k luks.Secret) (opens, other []string, err error) {
	m.mu.Lock()
	ps := slices.Clone(m.pools)
	m.mu.Unlock()
	for _, p := range ps {
		if !p.Listed || !p.Vault {
			continue
		}
		switch err := m.h.Fits(&p, k); {
		case err == nil:
			opens = append(opens, "pool "+p.Name)
		case errors.Is(err, luks.ErrKey):
			other = append(other, "pool "+p.Name)
		default:
			return nil, nil, fmt.Errorf("pool %s: %w", p.Name, err)
		}
	}
	return opens, other, nil
}
