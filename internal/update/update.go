// Package update replaces the system with a newer one from the server's pages. The work on
// the boot stick, and every check of a signature, is done by arknas-system. This package
// finds new versions and passes them on.
package update

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"arrayinspect/internal/bundle"
)

// Copy is a version of the system.
type Copy struct {
	Version string `json:"version"`
	Build   int64  `json:"build"`
	Kernel  string `json:"kernel"`
	Notes   string `json:"notes,omitempty"`
}

func Of(m *bundle.Manifest) Copy { return Copy{m.Version, m.Build, m.Kernel, m.Notes} }

// Copies are the two that the boot stick has room for.
type Copies struct {
	Running   Copy   `json:"running"`
	Slot      string `json:"slot"`            // "a" or "b", where it is on the stick
	Trial     bool   `json:"trial,omitempty"` // it was started to see whether it works
	Confirmed bool   `json:"confirmed"`       // it is known to work
	Other     *Copy  `json:"other,omitempty"`
	Next      bool   `json:"next,omitempty"`   // the other one starts at the next restart
	Failed    bool   `json:"failed,omitempty"` // the other one was tried and didn't work
	// Kept is when settings were kept, before the running version was installed.
	Kept time.Time `json:"kept,omitzero"`
}

// Found is a newer version at the address for updates.
type Found struct {
	Copy
	Bytes int64 `json:"bytes"`
}

// View is everything about it.
type View struct {
	Copies
	From    string    `json:"from"`   // the address for updates, or nothing
	GitHub  bool      `json:"github"` // it's ArkNAS's releases, and not the owner's own address
	Found   *Found    `json:"found,omitempty"`
	Looked  time.Time `json:"looked,omitzero"`
	Why     string    `json:"why,omitempty"`  // it didn't work the last time
	Again   time.Time `json:"again,omitzero"` // looking failed, and it's tried again then
	Busy    string    `json:"busy,omitempty"`
	Percent int       `json:"percent,omitempty"`

	Since   time.Time `json:"since,omitzero"`   // when the running version came here
	Reason  string    `json:"reason,omitempty"` // why the other one didn't work, if it could say so
	Restart time.Time `json:"restart,omitzero"` // the server restarts by itself then
	Away    int       `json:"away_seconds,omitempty"`
	Past    []Past    `json:"past"` // the last ten changes of the version, newest first
}

// Manager does one thing at a time.
type Manager struct {
	// Run starts arknas-system with these words.
	Run    func(ctx context.Context, in io.Reader, args ...string) ([]byte, error)
	Trust  func() (bundle.Trust, error)
	From   func() string // the address for updates
	Client *http.Client
	// Releases is the address that is a project's releases on GitHub, and LogAt has their notes.
	Releases, LogAt string
	Now             func() time.Time
	Done            func() // an update was written to the stick
	// Works is called once after each start, when the running version is known to work, with
	// its build. Update files that are no longer needed can go then.
	Works func(build int64)
	Every func() time.Duration // how long to wait before looking again. 0 is never
	// Book is a file with the history of versions and a planned restart. Settings are all settings in one piece.
	Book     string
	Persist  func() error
	Settings func() ([]byte, error)

	mu     sync.Mutex
	at     string // where found comes from
	file   string // the update file there
	found  *Found
	looked time.Time
	tried  time.Time
	missed int    // how often in a row looking failed
	lost   string // and why
	why    string
	busy   string
	done   int64
	all    int64
	noted  bool // which version runs is in the history
	asked  time.Time
	last   Copies    // as they were last read, also before the present work
	lastAt time.Time // when they were read; the zero time is never, or not since a change
	turn   int       // counts the changes, so that a read from before one isn't taken

	logs  sync.Mutex // for the change log
	log   []Release
	logAt time.Time
}

// held is how long the copies as read are taken without reading the stick again. Only this
// program changes them, and it forgets them then; a version on trial is read each time, since
// arknas-system confirms it. Reading means mounting the stick, which writes to the log.
const held = time.Hour

var ErrBusy = errors.New("an update is being worked on already")

func (m *Manager) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Manager) copies(ctx context.Context) (c Copies, err error) {
	m.mu.Lock()
	if !m.lastAt.IsZero() && !(m.last.Trial && !m.last.Confirmed) && m.now().Sub(m.lastAt) < held {
		c = m.last
		m.mu.Unlock()
		return c, nil
	}
	turn := m.turn
	m.mu.Unlock()
	b, err := m.Run(ctx, nil, "update", "status")
	if err == nil {
		err = json.Unmarshal(b, &c)
	}
	if err == nil {
		m.mu.Lock()
		if turn == m.turn {
			m.last, m.lastAt = c, m.now()
		}
		m.mu.Unlock()
	}
	return c, err
}

// Changed forgets the copies as read, after the stick was changed in another way.
func (m *Manager) Changed() {
	m.mu.Lock()
	m.turn++
	m.lastAt = time.Time{}
	m.mu.Unlock()
}

func (m *Manager) View(ctx context.Context) (View, error) {
	m.mu.Lock()
	v := View{From: m.From(), GitHub: m.Releases != "" && m.From() == m.Releases, Looked: m.looked, Why: m.why, Busy: m.busy}
	if m.at == v.From {
		v.Found = m.found
	}
	if next, on := m.next(); on && m.missed > 0 && m.why != "" && m.why == m.lost {
		v.Again = next
	}
	if m.all > 0 {
		v.Percent = int(min(100, m.done*100/m.all))
	}
	m.mu.Unlock()
	var err error
	if v.Busy != "" { // its stick is being written, so it isn't read now
		m.mu.Lock()
		v.Copies = m.last
		m.mu.Unlock()
		m.more(&v)
		return v, nil
	}
	v.Copies, err = m.copies(ctx)
	if v.Found != nil && (v.Found.Build <= v.Running.Build || v.Other != nil && v.Next && v.Other.Build == v.Found.Build) {
		v.Found = nil
	}
	m.more(&v)
	return v, err
}

func (m *Manager) begin(what string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.busy != "" {
		return ErrBusy
	}
	m.busy, m.done, m.all = what, 0, 0
	return nil
}

func (m *Manager) end(err error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.busy, m.done, m.all, m.why = "", 0, 0, ""
	m.turn++ // the stick may have changed
	m.lastAt = time.Time{}
	if err != nil {
		m.why = err.Error()
	}
	return err
}

// Valid checks an address for updates.
func Valid(s string) error {
	if s == "" {
		return nil
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil || len(s) > 300 {
		return errors.New("the address for updates begins with https:// and is a folder there")
	}
	return nil
}

func (m *Manager) get(ctx context.Context, from, name string) (*http.Response, error) {
	q, err := http.NewRequestWithContext(ctx, "GET", strings.TrimRight(from, "/")+"/"+name, nil)
	if err != nil {
		return nil, err
	}
	r, err := m.Client.Do(q)
	if err != nil {
		var u *url.Error
		if errors.As(err, &u) {
			err = u.Err
		}
		var d *net.DNSError
		if errors.As(err, &d) { // also for a while after a start, if the name server is a container here
			return nil, fmt.Errorf("the server can't look up %s. Check its internet connection and its DNS server", q.URL.Hostname())
		}
		return nil, fmt.Errorf("the address for updates can't be reached: %w", err)
	}
	if r.StatusCode != http.StatusOK {
		r.Body.Close()
		return nil, fmt.Errorf("the address for updates has no %s (%s)", name, r.Status)
	}
	return r, nil
}

// lasting is a file that is loaded while a slow stick is written. If the connection breaks
// meanwhile, it goes on from there. That it's still the same file is checked by its signature.
type lasting struct {
	ctx  context.Context
	m    *Manager
	r    *http.Response
	at   int64
	bad  int           // how often in a row it broke without anything new
	wait time.Duration // before it's tried again, and longer each time
}

func (l *lasting) Read(b []byte) (int, error) {
	for {
		n, err := l.r.Body.Read(b)
		if l.at += int64(n); n > 0 {
			l.bad = 0
			if err != io.EOF {
				err = nil // it comes again with the next read
			}
		}
		if n > 0 || err == nil || err == io.EOF {
			return n, err
		}
		for {
			if l.bad++; l.bad > 6 || l.ctx.Err() != nil {
				return 0, err
			}
			select {
			case <-l.ctx.Done():
				return 0, l.ctx.Err()
			case <-time.After(l.wait << (l.bad - 1)):
			}
			if r, again := l.rest(); r != nil {
				l.r.Body.Close()
				l.r = r
				break
			} else if !again {
				return 0, err
			}
		}
	}
}

// rest asks for what is still missing. Without an answer, again says whether another try may help.
func (l *lasting) rest() (r *http.Response, again bool) {
	q := l.r.Request
	for q.Response != nil { // GitHub leads to an address that is only good for a while
		q = q.Response.Request
	}
	q = q.Clone(l.ctx)
	q.Header.Set("Range", fmt.Sprintf("bytes=%d-", l.at))
	r, err := l.m.Client.Do(q)
	if err != nil {
		return nil, true
	}
	if r.StatusCode == http.StatusPartialContent && strings.HasPrefix(r.Header.Get("Content-Range"), fmt.Sprintf("bytes %d-", l.at)) {
		return r, true
	}
	r.Body.Close()
	return nil, r.StatusCode >= 500 || r.StatusCode == http.StatusTooManyRequests
}

func (l *lasting) Close() error { return l.r.Body.Close() }

func found(x *bundle.Manifest) *Found {
	f := &Found{Copy: Of(x)}
	for _, y := range x.Files {
		f.Bytes += y.Size
	}
	return f
}

// look reads which version is offered, and which file it is. Nothing about this server is sent.
func (m *Manager) look(ctx context.Context, from string) (*Found, string, error) {
	if from == "" {
		return nil, "", errors.New("there is no address for updates yet")
	}
	ctx, stop := context.WithTimeout(ctx, 30*time.Second)
	defer stop()
	if from == m.Releases {
		return m.newest(ctx, from)
	}
	var part [2][]byte
	for i, n := range []string{bundle.ManifestName, bundle.SigName} {
		r, err := m.get(ctx, from, n)
		if err != nil {
			return nil, "", err
		}
		b, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
		r.Body.Close()
		if err != nil {
			return nil, "", err
		}
		part[i] = b
	}
	t, err := m.Trust()
	if err != nil {
		return nil, "", err
	}
	x, err := bundle.Verify(part[0], part[1], t)
	if err != nil {
		return nil, "", fmt.Errorf("what is at the address for updates can't be trusted: %w", err)
	}
	return found(x), fmt.Sprintf("arknas-%s-%d.update", url.PathEscape(x.Version), x.Build), nil
}

// Look asks for a new version now.
func (m *Manager) Look(ctx context.Context) error {
	if err := m.begin("looking for a new version"); err != nil {
		return err
	}
	from := m.From()
	f, file, err := m.look(ctx, from)
	m.mu.Lock()
	m.tried = m.now()
	if err != nil {
		m.missed, m.lost = m.missed+1, err.Error()
	} else {
		m.missed = 0
		m.found, m.file, m.at, m.looked = f, file, from, m.now()
	}
	m.mu.Unlock()
	return m.end(err)
}

// Due says whether it's time to look by ourselves: once a day, if there is an address.
func (m *Manager) Due() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	next, on := m.next()
	return on && m.busy == "" && m.From() != "" && (m.at != "" && m.at != m.From() || m.now().After(next))
}

// next is when it looks again by itself, if it does. After a failure that is soon, and then
// less and less often. The lock is held.
func (m *Manager) next() (at time.Time, on bool) {
	every := 24 * time.Hour
	if m.Every != nil {
		every = m.Every()
	}
	wait := every
	if m.missed > 0 {
		wait = min(every, 5*time.Minute<<min(m.missed-1, 10))
	}
	return m.tried.Add(wait), every > 0
}

// Looks says whether it looks for new versions by itself, and when it did and will do that.
func (m *Manager) Looks() (on bool, last, next time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if on = m.From() != ""; on {
		if next, _ = m.next(); m.tried.IsZero() || next.Before(m.now()) {
			next = m.now()
		}
	}
	return on, m.tried, next
}

// New is the version that was found, if it's newer than build.
func (m *Manager) New(build int64) *Found {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.found != nil && m.at == m.From() && m.found.Build > build {
		return m.found
	}
	return nil
}

// What an update is at. arknas-system takes it only as fast as the stick does, so what it took
// is how far it is. Then it reads the stick again, without saying how far.
const (
	writing  = "writing the update to the stick"
	checking = "checking what was written"
)

type counted struct {
	io.Reader
	m   *Manager
	bad error // it broke off
}

func (c *counted) Read(b []byte) (int, error) {
	n, err := c.Reader.Read(b)
	c.m.mu.Lock()
	if err != nil && err != io.EOF {
		c.bad = err
	}
	if c.m.done += int64(n); err == io.EOF || c.m.all > 0 && c.m.done >= c.m.all {
		c.m.busy, c.m.all = checking, 0
	}
	c.m.mu.Unlock()
	return n, err
}

// install passes an update on while it arrives, because it would take up too much memory.
func (m *Manager) install(ctx context.Context, r io.Reader, all int64) error {
	m.mu.Lock()
	m.all = all
	m.mu.Unlock()
	c := &counted{Reader: r, m: m}
	_, err := m.Run(ctx, c, "update", "install", "-")
	m.mu.Lock()
	if err != nil && c.bad != nil { // the program only knows that something is missing
		err = fmt.Errorf("the update didn't arrive completely, so this version stays. Please try again: %w", c.bad)
	}
	m.mu.Unlock()
	if err == nil {
		m.keep(ctx)
		if m.Done != nil {
			go m.Done()
		}
	}
	return err
}

// File installs an update that somebody sends.
func (m *Manager) File(ctx context.Context, r io.Reader, all int64) error {
	if err := m.begin(writing); err != nil {
		return err
	}
	return m.end(m.install(ctx, r, all))
}

// Fetch installs the version that was found. It returns at once; the rest goes on.
func (m *Manager) Fetch(ctx context.Context) error {
	if err := m.begin(writing); err != nil {
		return err
	}
	m.mu.Lock()
	f, file, at := m.found, m.file, m.at
	m.mu.Unlock()
	if f == nil || at != m.From() {
		return m.end(errors.New("look for a new version first"))
	}
	go func() {
		m.end(func() error {
			r, err := m.get(ctx, at, file)
			if err != nil {
				return err
			}
			l := &lasting{ctx: ctx, m: m, r: r, wait: time.Second}
			defer l.Close()
			return m.install(ctx, l, f.Bytes)
		}())
	}()
	return nil
}

// Back starts the other copy at the next restart, and Stay the present one.
func (m *Manager) Back(ctx context.Context) error { return m.do(ctx, "rollback") }
func (m *Manager) Stay(ctx context.Context) error { return m.do(ctx, "forget") }

func (m *Manager) do(ctx context.Context, what string) error {
	if err := m.begin("checking the other copy"); err != nil {
		return err
	}
	if what == "rollback" {
		m.keep(ctx)
	} else if m.Book != "" {
		m.Plan(ctx, time.Time{})
	}
	_, err := m.Run(ctx, nil, "update", what)
	return m.end(err)
}

// Said makes an error from what the program wrote.
func Said(out []byte, err error) error {
	if err == nil {
		return nil
	}
	ls := strings.Split(strings.TrimSpace(string(bytes.TrimSpace(out))), "\n")
	if s := strings.TrimPrefix(ls[len(ls)-1], "arknas-system: "); s != "" {
		return errors.New(s)
	}
	return err
}
