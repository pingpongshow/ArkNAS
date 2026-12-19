package names

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/BurntSushi/toml"

	"arrayinspect/internal/docker"
)

// PiHole is the name server at home that gets to know the names. Those that end in .local
// aren't entered, because devices find them without one.
type PiHole struct {
	On       bool   `toml:"on" json:"on"`
	App      string `toml:"app,omitempty" json:"app,omitempty"`           // a container here, or
	To       string `toml:"to,omitempty" json:"to,omitempty"`             // such as "http://192.168.1.20"
	Password string `toml:"password,omitempty" json:"password,omitempty"` // empty: as it was, or the one in the container's settings
}

// PiHoleSeen is what is shown of it.
type PiHoleSeen struct {
	On       bool     `json:"on"`
	App      string   `json:"app,omitempty"`
	To       string   `json:"to,omitempty"`
	Password bool     `json:"password"` // there is one of its own
	Entered  []string `json:"entered"`  // names that were entered there from here
	Taken    []string `json:"taken"`    // names that somebody else entered there, with another address
	Why      string   `json:"why,omitempty"`
}

// entries are what the file says: the link, and what was entered. Nothing else is ever
// changed or removed there.
type entries struct {
	PiHole
	Entered []string `toml:"entered,omitempty"` // "192.168.1.20 media.home.arpa"
}

const webPassword = "FTLCONF_webserver_api_password"

var errNotFound = errors.New("it isn't there")

func (p *PiHole) clean() error {
	p.App, p.To = strings.TrimSpace(p.App), strings.TrimSpace(p.To)
	if !p.On && p.App == "" && p.To == "" {
		return nil
	}
	if (p.App == "") == (p.To == "") {
		return errors.New("choose the container of Pi-hole, or enter its address")
	}
	if p.To != "" {
		u, err := url.Parse(p.To)
		if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" && u.Path != "/" && u.Path != "/admin" && !strings.HasPrefix(u.Path, "/admin/") {
			return errors.New("the address of Pi-hole looks like http://192.168.1.20")
		}
		p.To = u.Scheme + "://" + u.Host
	}
	if len(p.Password) > 500 {
		return errors.New("the password is too long")
	}
	return nil
}

// speaker talks to one Pi-hole, from version 6 on.
type speaker struct {
	at, sid string
	c       *http.Client
}

func (s *speaker) ask(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, _ := json.Marshal(in)
		body = bytes.NewReader(b)
	}
	q, err := http.NewRequestWithContext(ctx, method, s.at+"/api"+path, body)
	if err != nil {
		return err
	}
	if in != nil {
		q.Header.Set("Content-Type", "application/json")
	}
	if s.sid != "" {
		q.Header.Set("X-FTL-SID", s.sid)
	}
	r, err := s.c.Do(q)
	if err != nil {
		return fmt.Errorf("Pi-hole doesn't answer at %s", s.at)
	}
	defer r.Body.Close()
	b, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err != nil {
		return fmt.Errorf("Pi-hole stopped answering at %s", s.at)
	}
	var bad struct {
		Error struct{ Key, Message string }
	}
	json.Unmarshal(b, &bad)
	switch {
	case r.StatusCode >= 300 && r.StatusCode < 400:
		return fmt.Errorf("%s leads to another address. Enter that one", s.at)
	case r.StatusCode == http.StatusUnauthorized:
		return errors.New("Pi-hole doesn't accept the password. If it asks for a second code at the sign-in, make an app password there and use that")
	case r.StatusCode == http.StatusForbidden:
		return errors.New("this app password may not change Pi-hole's settings. Allow it there with webserver.api.app_sudo")
	case r.StatusCode == http.StatusTooManyRequests:
		return errors.New("Pi-hole has too many sign-ins at the moment")
	case r.StatusCode == http.StatusNotFound:
		return errNotFound
	case r.StatusCode >= 300:
		return fmt.Errorf("Pi-hole refused it: %s", cmp.Or(bad.Error.Message, r.Status))
	}
	if out != nil && json.Unmarshal(b, out) != nil {
		return fmt.Errorf("what answers at %s isn't Pi-hole", s.at)
	}
	return nil
}

// dial signs in. Whoever calls it has to call leave.
func dial(ctx context.Context, at, password string) (*speaker, error) {
	s := &speaker{at: at, c: &http.Client{Timeout: 8 * time.Second, // straight there: it's at home
		Transport:     &http.Transport{DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	var x struct {
		Session *struct {
			Valid bool
			SID   string
		}
	}
	err := s.ask(ctx, "POST", "/auth", map[string]string{"password": password}, &x)
	if err == errNotFound {
		return nil, fmt.Errorf("what answers at %s isn't Pi-hole 6 or newer", at)
	}
	if err != nil {
		return nil, err
	}
	if x.Session == nil {
		return nil, fmt.Errorf("what answers at %s isn't Pi-hole", at)
	}
	if !x.Session.Valid {
		return nil, errors.New("Pi-hole doesn't accept the password")
	}
	s.sid = x.Session.SID
	return s, nil
}

// leave signs out, because Pi-hole has only a few places.
func (s *speaker) leave() {
	if s.sid != "" {
		ctx, done := context.WithTimeout(context.Background(), 3*time.Second)
		defer done()
		s.ask(ctx, "DELETE", "/auth", nil, nil)
	}
}

func (s *speaker) list(ctx context.Context) ([]string, error) {
	var x struct {
		Config *struct{ DNS struct{ Hosts []string } }
	}
	if err := s.ask(ctx, "GET", "/config/dns/hosts", nil, &x); err != nil {
		return nil, err
	}
	if x.Config == nil {
		return nil, fmt.Errorf("what answers at %s isn't Pi-hole", s.at)
	}
	return x.Config.DNS.Hosts, nil
}

func (s *speaker) put(ctx context.Context, e string) error {
	return s.ask(ctx, "PUT", "/config/dns/hosts/"+url.PathEscape(e), nil, nil)
}

func (s *speaker) drop(ctx context.Context, e string) error {
	if err := s.ask(ctx, "DELETE", "/config/dns/hosts/"+url.PathEscape(e), nil, nil); err != errNotFound {
		return err
	}
	return nil
}

// where finds the address of Pi-hole, and the password.
func (m *Manager) where(p PiHole) (string, string, error) {
	if p.To != "" {
		return p.To, p.Password, nil
	}
	var as []docker.Seen
	if m.Apps != nil {
		as = m.Apps()
	}
	w := Settings{Names: []Name{{Host: "pihole", App: p.App}}}.Ways(as)[0]
	if w.To == "" {
		return "", "", errors.New(w.Why)
	}
	if p.Password == "" && m.Secret != nil {
		p.Password = m.Secret(p.App, webPassword)
	}
	return w.To, p.Password, nil
}

// wanted are the entries that Pi-hole should have.
func (m *Manager) wanted(p PiHole) []string {
	out := []string{}
	s := m.active()
	if !p.On || !s.On {
		return out
	}
	for _, n := range s.Names {
		if !strings.HasSuffix(n.Host, ".local") {
			for _, a := range m.Host.Addresses() {
				out = append(out, a.Unmap().String()+" "+n.Host)
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// plan says what has to be entered and removed. there is what Pi-hole has, mine what came
// from here. Names that somebody else entered with another address are left alone.
func plan(want, mine, there []string) (add, drop, taken []string) {
	has := map[string]string{} // as it's written there
	others := map[string][]string{}
	for _, e := range there {
		e, _, _ := strings.Cut(e, "#")
		f := strings.Fields(strings.ToLower(e))
		if len(f) < 2 {
			continue
		}
		if len(f) == 2 {
			has[f[0]+" "+f[1]] = e
		}
		for _, h := range f[1:] {
			if k := f[0] + " " + h; !slices.Contains(mine, k) {
				others[h] = append(others[h], k)
			}
		}
	}
	for _, e := range mine {
		if _, ok := has[e]; ok && !slices.Contains(want, e) {
			drop = append(drop, has[e])
		}
	}
	for _, e := range want {
		_, h, _ := strings.Cut(e, " ")
		o := others[h]
		switch {
		case slices.Contains(o, e): // it's right already
		case slices.ContainsFunc(o, func(x string) bool { return !slices.Contains(want, x) }):
			if !slices.Contains(taken, h) {
				taken = append(taken, h)
			}
			if x, ok := has[e]; ok { // ours would make it lead to both
				drop = append(drop, x)
			}
		case has[e] == "":
			add = append(add, e)
		}
	}
	return add, drop, taken
}

// enter makes Pi-hole know the names. It's called with the lock of the link held.
func (m *Manager) enter(ctx context.Context) error {
	p := m.link()
	m.mu.Lock()
	unread := m.why != ""
	m.mu.Unlock()
	if p.On && (unread || len(m.Host.Addresses()) == 0) { // nothing is removed because of that
		return errors.New("the server has no names or no address in the network at the moment")
	}
	want := m.wanted(p.PiHole)
	if len(want) == 0 && len(p.Entered) == 0 {
		m.tell(nil, nil)
		return nil
	}
	at, password, err := m.where(p.PiHole)
	if err != nil {
		return err
	}
	s, err := dial(ctx, at, password)
	if err != nil {
		return err
	}
	defer s.leave()
	there, err := s.list(ctx)
	if err != nil {
		return err
	}
	add, drop, taken := plan(want, p.Entered, there)
	// What will be entered is noted before, so that it's removed again whatever happens.
	var mine []string
	for _, e := range append(slices.Clone(p.Entered), add...) {
		if !slices.Contains(mine, e) && (slices.Contains(add, e) || slices.Contains(drop, e) || slices.ContainsFunc(there, func(x string) bool { return strings.EqualFold(strings.Join(strings.Fields(x), " "), e) })) {
			mine = append(mine, e)
		}
	}
	if err := m.note(mine); err != nil {
		return err
	}
	for _, e := range drop {
		if err := s.drop(ctx, e); err != nil {
			return err
		}
		mine = slices.DeleteFunc(mine, func(x string) bool { return strings.EqualFold(strings.Join(strings.Fields(e), " "), x) })
	}
	for _, e := range add {
		if err := s.put(ctx, e); err != nil {
			return errors.Join(err, m.note(mine))
		}
	}
	m.tell(taken, nil)
	return m.note(mine)
}

func (m *Manager) link() entries {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.pi
	p.Entered = slices.Clone(p.Entered)
	return p
}

func (m *Manager) tell(taken []string, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.taken, m.piWhy = taken, ""
	if err != nil {
		m.piWhy = err.Error()
	}
	clear(m.asked)
}

// note saves what was entered, if that's new.
func (m *Manager) note(mine []string) error {
	p := m.link()
	slices.Sort(mine)
	if slices.Equal(p.Entered, mine) {
		return nil
	}
	p.Entered = mine
	return m.keepLink(p)
}

func (m *Manager) keepLink(p entries) error {
	b, err := toml.Marshal(p)
	if err != nil {
		return err
	}
	if err := os.WriteFile(m.Link+".new", b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(m.Link+".new", m.Link); err != nil {
		return err
	}
	m.mu.Lock()
	m.pi = p
	m.mu.Unlock()
	return m.Persist()
}

// SetPiHole changes the link. It's tried at once, so that a wrong password is told.
func (m *Manager) SetPiHole(ctx context.Context, p PiHole) error {
	if m.Link == "" {
		return errors.New("this server has no link to Pi-hole")
	}
	if err := p.clean(); err != nil {
		return err
	}
	m.entering.Lock()
	defer m.entering.Unlock()
	ctx, done := context.WithTimeout(context.WithoutCancel(ctx), time.Minute) // also if nobody waits for it any more
	defer done()
	old := m.link()
	same := p.App == old.App && p.To == old.To
	if !p.On { // the rest stays, for removing the names there
		old.On = false
		if err := m.keepLink(old); err != nil {
			return err
		}
		m.again(m.enter(ctx))
		return nil
	}
	if same && p.Password == "" {
		p.Password = old.Password
	}
	at, password, err := m.where(p)
	if err != nil {
		return err
	}
	s, err := dial(ctx, at, password)
	if err != nil {
		return err
	}
	_, err = s.list(ctx)
	s.leave()
	if err != nil {
		return err
	}
	if !same && len(old.Entered) > 0 { // the former one forgets them
		old.On = false
		if err := m.keepLink(old); err != nil {
			return err
		}
		if err := m.enter(ctx); err != nil {
			m.again(err)
			return fmt.Errorf("the names can't be removed from the former Pi-hole: %w. Start it, or forget it first", err)
		}
	}
	if err := m.keepLink(entries{PiHole: p, Entered: m.link().Entered}); err != nil {
		return err
	}
	m.again(m.enter(ctx))
	return nil
}

// ForgetPiHole ends the link, also if Pi-hole can't be reached any more.
func (m *Manager) ForgetPiHole() error {
	m.entering.Lock()
	defer m.entering.Unlock()
	m.tell(nil, nil)
	return m.keepLink(entries{})
}

// again notes how it went, and when to try it the next time.
func (m *Manager) again(err error) {
	want := strings.Join(m.wanted(m.link().PiHole), "\n")
	m.mu.Lock()
	m.done, m.next = want, time.Now().Add(10*time.Minute)
	taken := m.taken
	m.mu.Unlock()
	m.tell(taken, err)
}

// refresh looks after Pi-hole: at once if something changed here, and else now and then,
// because Pi-hole may have been set up anew. It doesn't wait.
func (m *Manager) refresh() {
	if m.Link == "" || !m.entering.TryLock() {
		return
	}
	p := m.link()
	want := strings.Join(m.wanted(p.PiHole), "\n")
	m.mu.Lock()
	due := p.On || len(p.Entered) > 0
	due = due && (want != m.done || time.Now().After(m.next) || m.piWhy != "" && time.Now().After(m.next.Add(-9*time.Minute)))
	m.mu.Unlock()
	if !due {
		m.entering.Unlock()
		return
	}
	go func() {
		defer m.entering.Unlock()
		ctx, done := context.WithTimeout(context.Background(), time.Minute)
		defer done()
		m.again(m.enter(ctx))
	}()
}

// loadLink reads the link. One that can't be read is off.
func (m *Manager) loadLink() error {
	if m.Link == "" {
		return nil
	}
	var p entries
	if _, err := toml.DecodeFile(m.Link, &p); err != nil && !os.IsNotExist(err) {
		m.piWhy = "the settings can't be read: " + err.Error()
		return errors.New("Pi-hole: " + m.piWhy)
	}
	if err := p.clean(); err != nil {
		return err
	}
	p.Entered = slices.DeleteFunc(p.Entered, func(e string) bool {
		a, h, ok := strings.Cut(e, " ")
		_, err := netip.ParseAddr(a)
		return !ok || err != nil || h == ""
	})
	m.pi = p
	return nil
}

// seenLink is called with the lock held.
func (m *Manager) seenLink() PiHoleSeen {
	p := m.pi
	v := PiHoleSeen{On: p.On, App: p.App, To: p.To, Password: p.Password != "", Entered: []string{}, Taken: append([]string{}, m.taken...), Why: m.piWhy}
	for _, e := range p.Entered {
		if _, h, _ := strings.Cut(e, " "); !slices.Contains(v.Entered, h) {
			v.Entered = append(v.Entered, h)
		}
	}
	return v
}

// PiHoleToday is what Pi-hole counted in the last 24 hours.
type PiHoleToday struct {
	Queries int64   `json:"queries"`
	Blocked int64   `json:"blocked"`
	Percent float64 `json:"percent"`
}

// Today asks the linked Pi-hole for its counts. It signs in and out each time, so it
// shouldn't be asked often.
func (m *Manager) Today(ctx context.Context) (PiHoleToday, error) {
	p := m.link().PiHole
	if !p.On {
		return PiHoleToday{}, errors.New("Pi-hole isn't linked under Local names")
	}
	at, password, err := m.where(p)
	if err != nil {
		return PiHoleToday{}, err
	}
	s, err := dial(ctx, at, password)
	if err != nil {
		return PiHoleToday{}, err
	}
	defer s.leave()
	var x struct {
		Queries struct {
			Total   int64   `json:"total"`
			Blocked int64   `json:"blocked"`
			Percent float64 `json:"percent_blocked"`
		} `json:"queries"`
	}
	if err := s.ask(ctx, "GET", "/stats/summary", nil, &x); err != nil {
		return PiHoleToday{}, err
	}
	return PiHoleToday{x.Queries.Total, x.Queries.Blocked, x.Queries.Percent}, nil
}
