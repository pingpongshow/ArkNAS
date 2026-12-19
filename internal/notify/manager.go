package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/BurntSushi/toml"
)

// Settings are the ways to reach people, and what they are told when.
type Settings struct {
	Ways  []Way `toml:"way" json:"ways"`
	Over  bool  `toml:"tell_solved" json:"tell_solved"`           // also say when something is in order again
	Short bool  `toml:"only_titles,omitempty" json:"only_titles"` // nothing more than the title leaves the server
	// Looks say how often something looks for newer versions.
	Looks  Looks  `toml:"look_for_updates,omitempty" json:"look_for_updates"`
	Report Report `toml:"report,omitempty" json:"report"`
	Quiet  Quiet  `toml:"quiet,omitempty" json:"quiet"`
	PopUps PopUps `toml:"pop_ups" json:"pop_ups"`
}

// Looks are each "" for once a day, "weekly" or "never".
type Looks struct {
	System     string `toml:"system,omitempty" json:"system"`
	Plugins    string `toml:"plugins,omitempty" json:"plugins"`
	Containers string `toml:"containers,omitempty" json:"containers"`
}

// Report says from time to time how the server is.
type Report struct {
	Every string `toml:"every,omitempty" json:"every"` // "daily", "weekly" on Mondays, "monthly" on the first. "" is never
	At    string `toml:"at,omitempty" json:"at"`       // such as "08:00"
}

// Quiet are hours in which only what is urgent is sent. The rest follows afterwards.
type Quiet struct {
	On   bool   `toml:"on,omitempty" json:"on"`
	From string `toml:"from,omitempty" json:"from"`
	To   string `toml:"to,omitempty" json:"to"`
}

// PopUps appear on the server's pages while somebody has them open.
type PopUps struct {
	Takes   []string `toml:"takes" json:"takes"` // some of Sorts
	Place   string   `toml:"place" json:"place"` // one of Places
	Seconds int      `toml:"seconds" json:"seconds"`
}

// Places are corners of the page.
var Places = []string{"top-right", "top-left", "bottom-right", "bottom-left"}

// usual is what a new server has.
func usual() Settings {
	return Settings{Ways: []Way{}, Over: true, Report: Report{At: "08:00"}, Quiet: Quiet{From: "22:00", To: "07:00"}, PopUps: PopUps{Takes: []string{"urgent", "warning"}, Place: Places[0], Seconds: 8}}
}

// minutes reads a time of the day.
func minutes(s string) (int, error) {
	t, err := time.Parse("15:04", s)
	if err != nil {
		return 0, fmt.Errorf("%q isn't a time such as 08:00", s)
	}
	return t.Hour()*60 + t.Minute(), nil
}

func (s *Settings) valid() (err error) {
	for _, l := range []string{s.Looks.System, s.Looks.Plugins, s.Looks.Containers} {
		if !slices.Contains([]string{"", "weekly", "never"}, l) {
			return fmt.Errorf("%q isn't how often to look for updates", l)
		}
	}
	if !slices.Contains([]string{"", "daily", "weekly", "monthly"}, s.Report.Every) {
		return fmt.Errorf("%q isn't how often to report", s.Report.Every)
	}
	if !slices.Contains(Places, s.PopUps.Place) || s.PopUps.Seconds < 2 || s.PopUps.Seconds > 60 {
		return errors.New("pop-ups need a corner, and stay between 2 and 60 seconds")
	}
	if s.PopUps.Takes, err = sorts(s.PopUps.Takes); err != nil {
		return err
	}
	var at [3]int
	for i, t := range []string{s.Report.At, s.Quiet.From, s.Quiet.To} {
		if at[i], err = minutes(t); err != nil {
			return err
		}
	}
	if s.Quiet.On && at[1] == at[2] {
		return errors.New("the quiet hours end when they begin")
	}
	return nil
}

// now says whether it's one of them.
func (q Quiet) now(t time.Time) bool {
	from, _ := minutes(q.From)
	to, _ := minutes(q.To)
	m := t.Hour()*60 + t.Minute()
	if from < to {
		return q.On && m >= from && m < to
	}
	return q.On && (m >= from || m < to)
}

// last is when it was due most recently.
func (r Report) last(now time.Time) time.Time {
	m, _ := minutes(r.At)
	at := func(y int, mo time.Month, d int) time.Time {
		return time.Date(y, mo, d, m/60, m%60, 0, 0, now.Location())
	}
	y, mo, d := now.Date()
	t := at(y, mo, d)
	switch r.Every {
	case "weekly":
		d -= (int(now.Weekday()) + 6) % 7
		if t = at(y, mo, d); t.After(now) {
			t = at(y, mo, d-7)
		}
	case "monthly":
		if t = at(y, mo, 1); t.After(now) {
			t = at(y, mo-1, 1)
		}
	default:
		if t.After(now) {
			t = at(y, mo, d-1)
		}
	}
	return t
}

// Fact is something that isn't in order right now.
type Fact struct {
	Key   string // the same as long as it's the same problem
	Level Level
	Title string
	Text  string
	Do    string
	Page  string // of our pages, where it can be settled
	Sort  string // one of Sorts, if that isn't clear from the level
}

func (f Fact) sort() string { return or(f.Sort, string(f.Level)) }

// Notice is what people get to know.
type Notice struct {
	ID    int       `json:"id"`
	Time  time.Time `json:"time"`
	Level Level     `json:"level"`
	Title string    `json:"title"`
	Text  string    `json:"text,omitempty"`
	Do    string    `json:"do,omitempty"`
	Page  string    `json:"page,omitempty"`
	Lasts bool      `json:"lasts"`         // it's still so
	Over  time.Time `json:"over,omitzero"` // since when it isn't any more
	Away  bool      `json:"archived"`      // somebody has read it and put it aside
	Sort  string    `json:"sort,omitempty"`
	Key   string    `json:"-"`
}

// Fault is a way that doesn't work.
type Fault struct {
	Way     string    `json:"way"`
	Since   time.Time `json:"since"`
	Problem string    `json:"problem"`
	Waiting int       `json:"waiting"` // messages that are tried again
}

// View is what the pages show, the newest first.
type View struct {
	Notices []Notice `json:"notices"`
	Faults  []Fault  `json:"faults"`
	// Sent says when each way has last worked.
	Sent   map[string]time.Time `json:"sent"`
	PopUps PopUps               `json:"pop_ups"`
}

// parcel is a message on its way.
type parcel struct {
	Way     string    `json:"way"`
	Message Message   `json:"message"`
	Next    time.Time `json:"next"`
	Tries   int       `json:"tries"`
	busy    bool
}

// watch follows one fact.
type watch struct {
	Since time.Time `json:"since"`
	Last  time.Time `json:"last"`
	Told  Level     `json:"told,omitempty"`
	When  time.Time `json:"when,omitzero"` // it was told
	ID    int       `json:"id,omitempty"`
}

type state struct {
	Last    int               `json:"last"`
	Notices []*kept           `json:"notices"`
	Watch   map[string]*watch `json:"watch"`
	Parcels []*parcel         `json:"parcels"`
	Faults  map[string]Fault  `json:"faults"`
	Once    map[string]bool   `json:"once"`
	// Sent is when each way has last worked, and Reported when the last report was made.
	Sent     map[string]time.Time `json:"sent,omitempty"`
	Reported time.Time            `json:"reported,omitzero"`
}

// kept is a notice with its key, which isn't shown.
type kept struct {
	Notice
	Key string `json:"key"`
}

const (
	calm    = time.Minute     // a problem that is over sooner isn't worth a message
	gone    = 2 * time.Minute // and it's only over when it has been for so long
	remind  = 24 * time.Hour  // what is urgent is said again
	give    = 24 * time.Hour  // after this a message isn't tried any more
	most    = 300             // notices
	waiting = 200             // messages for each way
)

// lasting is what outlives a restart of the server. Messages that wait, and what is only
// being watched, don't.
type lasting struct {
	Last    int               `json:"last"`
	Notices []*kept           `json:"notices"`
	Watch   map[string]*watch `json:"watch"`

	Reported time.Time `json:"reported,omitzero"`
}

// The boot stick wears out by writing, so new notices are only saved so often. What is in
// between is saved when the server ends in order.
const (
	rarely = 10 * time.Minute
	soon   = time.Minute // after somebody archived some
)

// Manager collects notices and sends them.
type Manager struct {
	File    string // "/etc/arknas/notify.toml"
	Run     string // a file that is gone after a restart of the server
	Stick   string // one that stays, "/etc/arknas/notices.json". Empty if there is none
	Persist func() error
	Server  func() string // its name
	// Language is the one of the whole server, such as "de". Messages go out in it.
	Language func() string
	Log      func(string)
	Now      func() time.Time
	// Post sends. Tests use their own.
	Post func(context.Context, Way, Message) error
	// Retired says which notices of earlier versions are of a kind that isn't made any more.
	// They're dropped when the notices are read.
	Retired func(key string, l Level) bool

	mu  sync.Mutex
	set Settings
	st  state
	out sync.WaitGroup

	news, asked bool      // something isn't saved on the stick yet, and somebody asked for it
	saved       time.Time // the last time that was done
}

func (m *Manager) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

// Load reads the settings and what was going on.
func (m *Manager) Load() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.set = usual()
	var bad error
	if b, err := os.ReadFile(m.File); err == nil {
		s := m.set
		if _, err := toml.Decode(string(b), &s); err != nil {
			bad = fmt.Errorf("%s can't be read: %w", filepath.Base(m.File), err)
		} else {
			for i, w := range s.Ways {
				s.Ways[i] = w.told()
			}
			if err := s.valid(); err != nil { // the ways work nevertheless
				u := usual()
				u.Ways, u.Over, bad = s.Ways, s.Over, fmt.Errorf("%s: %w", filepath.Base(m.File), err)
				s = u
			}
			m.set = s
		}
	} else if !os.IsNotExist(err) {
		bad = err
	}
	if b, err := os.ReadFile(m.Run); err == nil {
		json.Unmarshal(b, &m.st)
		m.news = true // whoever wrote it may not have come to saving it
	} else if b, err := os.ReadFile(m.Stick); err == nil && m.Stick != "" {
		m.wake(b)
	}
	if m.Retired != nil {
		m.st.Notices = slices.DeleteFunc(m.st.Notices, func(n *kept) bool { return n != nil && m.Retired(n.Key, n.Level) })
		for k, w := range m.st.Watch {
			if w != nil && m.Retired(k, w.Told) {
				delete(m.st.Watch, k)
			}
		}
	}
	if m.st.Watch == nil {
		m.st.Watch = map[string]*watch{}
	}
	if m.st.Faults == nil {
		m.st.Faults = map[string]Fault{}
	}
	if m.st.Once == nil {
		m.st.Once = map[string]bool{}
	}
	if m.st.Sent == nil {
		m.st.Sent = map[string]time.Time{}
	}
	return bad
}

// wake takes over what was known before the server started.
func (m *Manager) wake(b []byte) {
	var l lasting
	if json.Unmarshal(b, &l) != nil {
		return
	}
	l.Notices = slices.DeleteFunc(l.Notices, func(n *kept) bool { return n == nil })
	m.st = state{Last: l.Last, Notices: l.Notices, Watch: map[string]*watch{}, Once: map[string]bool{}, Reported: l.Reported}
	for k, w := range l.Watch {
		if w != nil {
			w.Last = time.Time{} // whether it's still so will be seen
			m.st.Watch[k] = w
		}
	}
	for _, n := range l.Notices {
		if !n.Lasts {
			m.st.Once[n.Key] = true
		}
	}
}

// Save puts the notices on the boot stick if it's time for that, or if the server ends.
func (m *Manager) Save(end bool) error {
	m.mu.Lock()
	now := m.now()
	if m.Stick == "" || !m.news || !end && now.Sub(m.saved) < rarely && !(m.asked && now.Sub(m.saved) >= soon) {
		m.mu.Unlock()
		return nil
	}
	l := lasting{m.st.Last, m.st.Notices, map[string]*watch{}, m.st.Reported}
	for k, w := range m.st.Watch {
		if w.Told != "" {
			l.Watch[k] = w
		}
	}
	b, err := json.Marshal(l)
	if err == nil {
		if err = os.WriteFile(m.Stick+".new", b, 0o600); err == nil {
			err = os.Rename(m.Stick+".new", m.Stick)
		}
	}
	m.saved = now // also if it fails, so that it isn't tried all the time
	if err == nil {
		m.news, m.asked = false, false
	}
	m.mu.Unlock()
	if err == nil {
		err = m.Persist()
	}
	return err
}

// Archive puts notices aside, or back with away false. What isn't there any more is left out.
func (m *Manager) Archive(ids []int, away bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, n := range m.st.Notices {
		if n.Away != away && slices.Contains(ids, n.ID) {
			n.Away, m.news, m.asked = away, true, true
		}
	}
	if m.news {
		m.keep()
	}
}

func (m *Manager) keep() {
	b, err := json.Marshal(m.st)
	if err == nil {
		if err = os.WriteFile(m.Run+".new", b, 0o600); err == nil {
			err = os.Rename(m.Run+".new", m.Run)
		}
	}
	if err != nil && m.Log != nil {
		m.Log("notices can't be noted: " + err.Error())
	}
}

// Settings are shown without secrets.
func (m *Manager) Settings() Settings {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.set
	s.Ways, s.PopUps.Takes = []Way{}, slices.Clone(s.PopUps.Takes)
	for _, w := range m.set.Ways {
		w.Has = w.Secret != "" || w.secretURL()
		w.Secret = ""
		if w.secretURL() {
			w.URL = ""
		}
		s.Ways = append(s.Ways, w)
	}
	return s
}

// told turns the level of a way into the messages that it's for.
func (w Way) told() Way {
	if w.Takes == nil && slices.Contains(levels, w.Level) {
		w.Takes = []string{}
		for _, l := range levels {
			if l.AtLeast(w.Level) {
				w.Takes = append(w.Takes, string(l))
			}
		}
		if w.Level == Note {
			w.Takes = slices.Clone(Sorts)
		}
	}
	if l, err := sorts(w.Takes); err == nil && w.Takes != nil {
		w.Takes = l
	}
	w.Level = ""
	return w
}

// fill puts the secret that is known into a way that comes without one. It's only used for
// the same service: otherwise somebody could have it sent to themselves.
func (m *Manager) fill(w Way) (Way, error) {
	w.Has = false
	w = w.told()
	was := or(w.Was, w.Name)
	w.Was = ""
	for _, o := range m.set.Ways {
		if o.Name != was || o.Kind != w.Kind {
			continue
		}
		if w.secretURL() && w.URL == "" {
			w.URL = o.URL
		}
		if w.Secret == "" && o.Secret != "" && !w.secretURL() {
			if o.target() != w.target() {
				return w, fmt.Errorf("%s: it's another service or name now, so give the password or token again", w.Name)
			}
			w.Secret = o.Secret
		}
	}
	return w, w.Valid()
}

// Set replaces the ways. A secret that isn't given stays as it was.
func (m *Manager) Set(s Settings) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := s
	out.Ways = []Way{}
	if err := out.valid(); err != nil {
		return err
	}
	names := map[string]bool{}
	for _, w := range s.Ways {
		w, err := m.fill(w)
		if err != nil {
			return err
		}
		if names[w.Name] {
			return fmt.Errorf("there are two ways with the name %s", w.Name)
		}
		names[w.Name] = true
		out.Ways = append(out.Ways, w)
	}
	b, err := toml.Marshal(out)
	if err != nil {
		return err
	}
	old, had := os.ReadFile(m.File)
	if err = os.WriteFile(m.File+".new", b, 0o600); err == nil {
		err = os.Rename(m.File+".new", m.File)
	}
	if err == nil {
		err = m.Persist()
	}
	if err != nil {
		if had == nil {
			os.WriteFile(m.File, old, 0o600)
		} else {
			os.Remove(m.File)
		}
		return err
	}
	if out.Report != m.set.Report {
		m.st.Reported = m.now() // the next one comes at its time, and not at once
	}
	m.set = out
	maps.DeleteFunc(m.st.Sent, func(n string, _ time.Time) bool { return !names[n] })
	m.st.Parcels = slices.DeleteFunc(m.st.Parcels, func(p *parcel) bool { return !names[p.Way] })
	for n := range m.st.Faults {
		delete(m.st.Faults, n)
	}
	for _, p := range m.st.Parcels {
		p.Next = time.Time{}
	}
	m.keep()
	return nil
}

func (m *Manager) post(ctx context.Context, w Way, x Message) error {
	if m.Language != nil {
		x = x.in(m.Language())
	}
	if m.Post != nil {
		return m.Post(ctx, w, x)
	}
	return w.Send(ctx, x)
}

// Test sends a message by one way now, also by one that isn't saved yet.
func (m *Manager) Test(ctx context.Context, w Way) error {
	m.mu.Lock()
	w, err := m.fill(w)
	m.mu.Unlock()
	if err != nil {
		return err
	}
	if err = m.post(ctx, w, Message{Server: m.Server(), Level: Note, Title: "this is a test", Text: "If you can read this, messages from your server arrive here.", Time: m.now()}); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if slices.ContainsFunc(m.set.Ways, func(o Way) bool { return o.Name == w.Name && o.target() == w.target() && o.Secret == w.Secret }) {
		m.st.Sent[w.Name] = m.now()
		delete(m.st.Faults, w.Name)
		for _, p := range m.st.Parcels { // what waits can go now
			if p.Way == w.Name {
				p.Next = time.Time{}
			}
		}
		m.keep()
	}
	return nil
}

// Chats finds the chats of a Telegram bot, also of one that isn't saved yet.
func (m *Manager) Chats(ctx context.Context, w Way) ([]Chat, error) {
	m.mu.Lock()
	if w.Secret == "" {
		for _, o := range m.set.Ways {
			if o.Name == or(w.Was, w.Name) && o.Kind == "telegram" {
				w.Secret = o.Secret
			}
		}
	}
	m.mu.Unlock()
	if w.Kind != "telegram" || !token.MatchString(w.Secret) {
		return nil, errors.New("give the token of the bot first")
	}
	return w.Chats(ctx)
}

// Every is how long to wait before looking for newer versions again, of "system", "plugins" or
// "containers". 0 is never.
func (m *Manager) Every(of string) time.Duration {
	m.mu.Lock()
	defer m.mu.Unlock()
	l := m.set.Looks
	switch map[string]string{"system": l.System, "plugins": l.Plugins, "containers": l.Containers}[of] {
	case "never":
		return 0
	case "weekly":
		return 7 * 24 * time.Hour
	}
	return 24 * time.Hour
}

// Plan makes a report if it's time for one.
func (m *Manager) Plan(say func() Fact) {
	m.mu.Lock()
	now := m.now()
	due := m.set.Report.Every != ""
	if due && m.st.Reported.IsZero() {
		m.st.Reported, due = now, false
	}
	due = due && m.set.Report.last(now).After(m.st.Reported)
	m.mu.Unlock()
	if !due {
		return
	}
	f := say() // it asks others, which takes a moment
	f.Sort = "report"
	m.mu.Lock()
	defer m.mu.Unlock()
	m.st.Reported = now
	if f.Level == Note { // all is in order: only the ways that take reports get it
		m.send(Message{Level: f.Level, Title: f.Title, Text: f.Text, Do: f.Do, Time: now, Sort: f.sort()})
		m.news = true
	} else {
		m.tell(f, false, now)
	}
	m.keep()
}

// tell makes a notice, and a message for each way that wants it.
func (m *Manager) tell(f Fact, lasts bool, now time.Time) int {
	m.st.Last++
	m.news = true
	m.st.Notices = append(m.st.Notices, &kept{Notice{ID: m.st.Last, Time: now, Level: f.Level, Title: f.Title, Text: f.Text, Do: f.Do, Page: f.Page, Lasts: lasts, Sort: f.sort()}, f.Key})
	if n := len(m.st.Notices) - most; n > 0 {
		m.st.Notices = m.st.Notices[n:]
	}
	m.send(Message{Level: f.Level, Title: f.Title, Text: f.Text, Do: f.Do, Time: now, Sort: f.sort()})
	if m.Log != nil {
		m.Log("notice (" + string(f.Level) + "): " + f.Title)
	}
	return m.st.Last
}

func (m *Manager) send(x Message) {
	x.Server = m.Server()
	if m.set.Short && x.Sort != "report" { // a report is nothing without its text
		x.Text, x.Do = "", ""
	}
	for _, w := range m.set.Ways {
		if !w.On || !slices.Contains(w.Takes, or(x.Sort, string(x.Level))) {
			continue
		}
		n := 0
		for _, p := range m.st.Parcels {
			if p.Way == w.Name {
				n++
			}
		}
		if n < waiting {
			m.st.Parcels = append(m.st.Parcels, &parcel{Way: w.Name, Message: x})
		}
	}
}

// Once tells something that happened, and never again for the same key.
func (m *Manager) Once(f Fact) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.st.Once[f.Key] {
		return
	}
	m.st.Once[f.Key] = true
	m.tell(f, false, m.now())
	m.keep()
}

// Known notes that something happened before we looked, so that nobody is told.
// It says whether that is new.
func (m *Manager) Known(key string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.st.Once[key] {
		return false
	}
	m.st.Once[key] = true
	m.keep()
	return true
}

// Look compares what isn't in order now with what was. If some part couldn't be asked, its
// facts are neither new nor over: unsure says which keys those are.
func (m *Manager) Look(fs []Fact, unsure func(key string) bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now, changed := m.now(), false
	seen := map[string]bool{}
	for _, f := range fs {
		if seen[f.Key] {
			continue
		}
		seen[f.Key] = true
		w := m.st.Watch[f.Key]
		if w == nil {
			w = &watch{Since: now}
			m.st.Watch[f.Key], changed = w, true
		}
		w.Last = now
		wait := calm
		if f.Level == Urgent {
			wait = calm / 4
		}
		worse := w.Told != "" && f.Level.AtLeast(w.Told) && f.Level != w.Told
		again := w.Told == Urgent && f.Level == Urgent && now.Sub(w.When) >= remind
		if w.Told == "" && now.Sub(w.Since) >= wait || worse || again {
			old := m.find(w.ID)
			w.ID = m.tell(f, true, now)
			if old != nil { // the new one stands for it
				m.find(w.ID).Away = old.Away && !worse
				old.Lasts, old.Away = false, true
			}
			w.Told, w.When, changed = f.Level, now, true
		} else if n := m.find(w.ID); n != nil && (n.Text != f.Text || n.Title != f.Title || n.Do != f.Do) {
			n.Title, n.Text, n.Do = f.Title, f.Text, f.Do // such as another number. That's no news
			changed = true
		}
	}
	for k, w := range m.st.Watch {
		if seen[k] {
			continue
		}
		if unsure != nil && unsure(k) {
			w.Last = now
			continue
		}
		if w.Last.IsZero() { // it was so before the server started, and may need a moment
			w.Last = now
			continue
		}
		if now.Sub(w.Last) < gone && w.Told != "" {
			continue
		}
		if n := m.find(w.ID); n != nil {
			n.Lasts, n.Over, m.news = false, now, true
			if m.set.Over {
				m.send(Message{Level: n.Level, Title: n.Title, Text: "This is in order again.", Over: true, Time: now, Sort: n.Sort})
			}
		}
		delete(m.st.Watch, k)
		changed = true
	}
	if changed {
		m.keep()
	}
}

func (m *Manager) find(id int) *kept {
	if i := slices.IndexFunc(m.st.Notices, func(n *kept) bool { return n.ID == id }); i >= 0 && id != 0 {
		return m.st.Notices[i]
	}
	return nil
}

// View is for the pages.
func (m *Manager) View() View {
	m.mu.Lock()
	defer m.mu.Unlock()
	v := View{Notices: []Notice{}, Faults: []Fault{}, Sent: maps.Clone(m.st.Sent), PopUps: m.set.PopUps}
	for _, n := range m.st.Notices {
		v.Notices = append(v.Notices, n.Notice)
	}
	slices.Reverse(v.Notices)
	for _, w := range m.set.Ways {
		if f, ok := m.st.Faults[w.Name]; ok {
			f.Waiting = 0
			for _, p := range m.st.Parcels {
				if p.Way == w.Name {
					f.Waiting++
				}
			}
			v.Faults = append(v.Faults, f)
		}
	}
	return v
}

// Send sends what is due. It returns at once, and Wait waits until all is sent or put off.
func (m *Manager) Send(ctx context.Context) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	going := map[string]bool{} // one at a time, so that they arrive in order
	for _, p := range m.st.Parcels {
		going[p.Way] = going[p.Way] || p.busy
	}
	quiet := m.set.Quiet.now(now)
	for _, p := range m.st.Parcels {
		if going[p.Way] || quiet && p.Message.Level != Urgent {
			continue
		}
		going[p.Way] = true // the first one that waits holds up the others
		i := slices.IndexFunc(m.set.Ways, func(w Way) bool { return w.Name == p.Way })
		if i < 0 || now.Before(p.Next) {
			continue
		}
		p.busy = true
		w, x := m.set.Ways[i], p.Message
		m.out.Add(1)
		go func() {
			defer m.out.Done()
			m.sent(p, m.post(ctx, w, x), ctx.Err() != nil)
		}()
	}
}

// Wait waits until nothing is being sent.
func (m *Manager) Wait() { m.out.Wait() }

func (m *Manager) sent(p *parcel, err error, ended bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	defer m.keep()
	p.busy = false
	if err != nil && ended { // the service ends, which isn't the way's fault
		return
	}
	drop := func() { m.st.Parcels = slices.DeleteFunc(m.st.Parcels, func(o *parcel) bool { return o == p }) }
	if err == nil {
		delete(m.st.Faults, p.Way)
		m.st.Sent[p.Way] = m.now()
		drop()
		return
	}
	now := m.now()
	f, ok := m.st.Faults[p.Way]
	if !ok {
		f = Fault{Way: p.Way, Since: now}
		if m.Log != nil {
			m.Log("no message can be sent by " + strconv.Quote(p.Way) + ": " + err.Error())
		}
	}
	f.Problem = err.Error()
	m.st.Faults[p.Way] = f
	p.Tries++
	var n never
	if errors.As(err, &n) && p.Tries >= 3 || now.Sub(p.Message.Time) > give {
		drop()
		return
	}
	p.Next = now.Add(min(time.Minute<<min(p.Tries-1, 6), time.Hour))
}
