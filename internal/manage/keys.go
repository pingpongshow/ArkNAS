package manage

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"arrayinspect/internal/access"
	"arrayinspect/internal/rest"
	"arrayinspect/internal/users"
)

// Programs is how other programs use the server.
type Programs struct {
	On      bool      `json:"on"`
	Since   time.Time `json:"since"`   // when the counting began
	Today   int       `json:"today"`   // requests
	Refused int       `json:"refused"` // of these
	Last    time.Time `json:"last,omitzero"`
	// Tries are the latest that were refused, newest first. People only see those of their own keys.
	Tries []Try `json:"tries"`
}

// Try is a request of a program that was refused.
type Try struct {
	Time    time.Time `json:"time"`
	Key     string    `json:"key,omitempty"`  // its ID
	Name    string    `json:"name,omitempty"` // empty for an unknown one
	From    string    `json:"from"`
	Request string    `json:"request"`
	Problem string    `json:"problem"`
}

// ProgramsOn lets programs in, or no more.
type ProgramsOn struct {
	On bool `json:"on"`
}

// counter counts what programs ask. It's in memory only.
type counter struct {
	mu             sync.Mutex
	since          time.Time
	day            string
	today, refused int
	last           time.Time
	tries          []Try
}

func (c *counter) add(t Try, bad bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if d := t.Time.Format(time.DateOnly); d != c.day {
		c.day, c.today, c.refused = d, 0, 0
	}
	c.today++
	c.last = t.Time
	if bad {
		c.refused++
		for _, s := range []*string{&t.Request, &t.Problem, &t.Name} {
			*s = clean(*s)
		}
		c.tries = append([]Try{t}, c.tries[:min(len(c.tries), 49)]...)
	}
}

// marked notes who sent a request with a token.
type marked struct {
	tee
	who access.Who
}

const whoKey key = 100 // in a request's context

// count looks at requests that come with a token.
func (s *Server) count(h http.Handler) http.Handler {
	s.calls.since = time.Now()
	return http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if !strings.HasPrefix(q.Header.Get("Authorization"), "Bearer ") || q.Context().Value(pluginKey) != nil {
			h.ServeHTTP(w, q)
			return
		}
		m := &marked{tee: tee{ResponseWriter: w}}
		h.ServeHTTP(m, q.WithContext(context.WithValue(q.Context(), whoKey, &m.who)))
		t := Try{Time: time.Now(), Key: m.who.Token, From: client(q), Request: q.Method + " " + strings.TrimPrefix(q.URL.Path, rest.Base)}
		if m.code >= 400 {
			var p rest.Problem
			json.Unmarshal(m.text, &p)
			t.Problem = p.Error
		}
		s.calls.add(t, m.code == http.StatusUnauthorized || m.code == http.StatusForbidden)
	})
}

func (s *Server) seePrograms(_ http.ResponseWriter, _ *http.Request, who access.Who) (any, error) {
	ts, err := s.Keeper.Tokens(who)
	if err != nil {
		return nil, err
	}
	names := map[string]string{}
	for _, t := range ts {
		names[t.ID] = t.Name
	}
	c := &s.calls
	c.mu.Lock()
	defer c.mu.Unlock()
	p := Programs{On: s.Keeper.Programs(), Since: c.since, Last: c.last, Tries: []Try{}}
	if c.day == time.Now().Format(time.DateOnly) {
		p.Today, p.Refused = c.today, c.refused
	}
	for _, t := range c.tries {
		n, mine := names[t.Key]
		if !mine && who.Role != users.Admin {
			continue
		}
		t.Name = n
		p.Tries = append(p.Tries, t)
	}
	return p, nil
}

func (s *Server) setPrograms(w http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
	var x ProgramsOn
	if err := rest.Read(q, &x); err != nil {
		return nil, err
	}
	if err := s.Keeper.SetPrograms(x.On); err != nil {
		return nil, err
	}
	return s.seePrograms(w, q, who)
}

func (x TokenWish) wish() (access.Wish, error) {
	if x.Days < 1 || x.Days > 366 {
		return access.Wish{}, rest.Invalid("a token works for 1 to 366 days")
	}
	return access.Wish{Name: x.Name, Says: x.Says, Can: x.Can, Expires: time.Now().Add(time.Duration(x.Days) * 24 * time.Hour)}, nil
}

func (s *Server) newToken(_ http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
	var x TokenWish
	if err := rest.Read(q, &x); err != nil {
		return nil, err
	}
	if err := person(who); err != nil {
		return nil, err
	}
	if err := s.Keeper.Again(who, x.Password, client(q)); err != nil {
		return nil, err
	}
	w, err := x.wish()
	if err != nil {
		return nil, err
	}
	text, t, err := s.Keeper.NewToken(who, w)
	if err != nil {
		return nil, err
	}
	return NewToken{t, text}, nil
}

func (s *Server) changeToken(_ http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
	var x TokenWish
	if err := rest.Read(q, &x); err != nil {
		return nil, err
	}
	if err := person(who); err != nil {
		return nil, err
	}
	ts, err := s.Keeper.Tokens(who)
	if err != nil {
		return nil, err
	}
	id := q.PathValue("id")
	if x.Days == 0 { // it ends when it did before
		x.Days = 1
	} else if x.Days < 0 {
		return nil, rest.Invalid("a token works for 1 to 366 days")
	}
	w, err := x.wish()
	if err != nil {
		return nil, err
	}
	if i := slices.IndexFunc(ts, func(t access.Token) bool { return t.ID == id }); i >= 0 && x.Keep {
		w.Expires = ts[i].Expires
	}
	err = s.Keeper.ChangeToken(who, id, w, func() error {
		if x.Password == "" { // a page asks like this first, and it isn't a wrong guess
			return rest.Fail(http.StatusForbidden, "password", "give your own password too, because the key could do more than before")
		}
		return s.Keeper.Again(who, x.Password, client(q))
	})
	if err != nil {
		return nil, err
	}
	return s.Keeper.Tokens(who)
}

// ---- ports that are tried

// Before are ports that come back if nobody confirms the new ones.
type Before struct {
	Secure bool      `toml:"https"`
	HTTPS  int       `toml:"https_port"`
	HTTP   int       `toml:"http_port"`
	Key    string    `toml:"key"`
	Until  time.Time `toml:"until"`
}

// trying begins to wait for a confirmation that the pages can be reached at their new ports.
func (x *Machine) trying(old Machine, now time.Time) {
	// Where the pages are changes with the port that is used, or with the way.
	if x.Secure == old.Secure && (x.Secure && x.HTTPS == old.HTTPS || !x.Secure && x.HTTP == old.HTTP) {
		return
	}
	b := make([]byte, 16)
	rand.Read(b)
	x.Before = &Before{old.Secure, old.HTTPS, old.HTTP, hex.EncodeToString(b), now.UTC().Add(2 * time.Minute).Truncate(time.Second)}
	x.Trial = &Trying{x.Before.Key, x.Before.Until}
}

// keepPorts confirms new ports.
func (s *Server) keepPorts(key string) (is bool, err error) {
	s.setting.Lock()
	defer s.setting.Unlock()
	x, err := s.Book.Load()
	if err != nil || x.Before == nil || key == "" || key != x.Before.Key || time.Now().After(x.Before.Until) {
		return false, nil
	}
	x.Before = nil
	return true, s.Book.save(x)
}

// TickPorts brings the old ports back if nobody confirmed the new ones in time, also after
// the server was restarted meanwhile. It says whether it did.
func (s *Server) TickPorts(now time.Time) (bool, error) {
	s.setting.Lock()
	defer s.setting.Unlock()
	x, err := s.Book.Load()
	if err != nil || x.Before == nil || now.Before(x.Before.Until) {
		return false, nil
	}
	old := x
	x.Secure, x.HTTPS, x.HTTP, x.Before = old.Before.Secure, old.Before.HTTPS, old.Before.HTTP, nil
	if err := s.Book.save(x); err != nil {
		return false, err
	}
	return true, s.Host.Apply(old, x)
}
