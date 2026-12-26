package api

import (
	"errors"
	"net/http"
	"time"

	"arrayinspect/internal/array"
	"arrayinspect/internal/unlock"
)

// Unlocking is how encrypted storage is opened.
type Unlocking struct {
	// Waiting is the storage that is locked although it should be in use.
	Waiting []string `json:"waiting"`
	Ways    []Way    `json:"ways"`
	Notes   []string `json:"notes,omitempty"` // after a change, what to do or to know
}

// Way is one way to open storage without its passphrase, which always works as well.
// All its parts are needed. Of several ways, one is enough.
type Way struct {
	Name   string         `json:"name"`
	USB    *unlock.USB    `json:"usb,omitempty"`
	Helper *unlock.Helper `json:"helper,omitempty"`
	PIN    bool           `json:"pin"`
	Error  string         `json:"error,omitempty"` // why it didn't work the last time
	// CheckIn is there if the other device wants to hear from this server regularly, as TangE
	// does.
	CheckIn *CheckIn `json:"check_in,omitempty"`
}

// CheckIn is how the regular messages to TangE go.
type CheckIn struct {
	// State is "open" if it answered, "closed" if it answered but waits for its owner's
	// approval, "silent", "starting", "sealed" until it helped once since the storage was
	// opened, or "resting" while no encrypted storage is open.
	State  string     `json:"state"`
	Heard  *time.Time `json:"heard,omitempty"`
	Error  string     `json:"error,omitempty"`   // why it's silent
	Lock   int        `json:"lock"`              // minutes without an answer until the server restarts and the storage is locked. 0 is never
	Anyway bool       `json:"anyway"`            // also during a parity check or rebuild
	LockAt *time.Time `json:"lock_at,omitempty"` // when that happens if nothing is heard until then
	Holds  string     `json:"holds,omitempty"`   // what it waits for
}

// WayLock says what happens when TangE is silent.
type WayLock struct {
	Minutes int  `json:"minutes"` // 10 to 10080, or 0 for never
	Anyway  bool `json:"anyway"`  // also during a parity check or rebuild
}

// NewWay sets up a way.
type NewWay struct {
	Name        string `json:"name"`
	Stick       string `json:"stick,omitempty"`       // serial number of a USB stick, or the number of its filesystem
	URL         string `json:"url,omitempty"`         // of another device that runs Tang
	Fingerprint string `json:"fingerprint,omitempty"` // of that. Without it, the answer says what it is
	Secret      string `json:"secret,omitempty"`      // the heartbeat secret from TangE, if the address has /s/
	PIN         string `json:"pin,omitempty"`
	Key         string `json:"key"`   // the passphrase of the storage
	Again       string `json:"again"` // typed once more
}

// Opening unlocks with the passphrase, or else with the ways that have been set up.
type Opening struct {
	Key string `json:"key,omitempty"`
	PIN string `json:"pin,omitempty"`
}

func (s *Server) unlocking(notes []string) (any, error) {
	if s.Unlock == nil {
		return Unlocking{Waiting: []string{}, Ways: []Way{}}, nil
	}
	ws, why, err := s.Unlock.Ways()
	if err != nil {
		return nil, err
	}
	u := Unlocking{Waiting: append([]string{}, s.Unlock.Waiting()...), Ways: []Way{}, Notes: notes}
	cs, when := s.Unlock.CheckIns(), func(t time.Time) *time.Time {
		if t.IsZero() {
			return nil
		}
		return &t
	}
	for _, w := range ws {
		x := Way{Name: w.Name, USB: w.USB, Helper: w.Helper, PIN: len(w.Salt) > 0, Error: why[w.Name]}
		if c, ok := cs[w.Name]; ok {
			x.CheckIn = &CheckIn{State: c.State, Heard: when(c.Heard), Error: c.Why, Lock: w.Helper.Lock, Anyway: w.Helper.Anyway, LockAt: when(c.LockAt), Holds: c.Holds}
		}
		u.Ways = append(u.Ways, x)
	}
	return u, nil
}

func (s *Server) ways(http.ResponseWriter, *http.Request) (any, error) { return s.unlocking(nil) }

var errNoWays = errors.New("storage can't be unlocked here")

func (s *Server) addWay(_ http.ResponseWriter, q *http.Request) (any, error) {
	var w NewWay
	if err := read(q, &w); err != nil {
		return nil, err
	}
	if s.Unlock == nil {
		return nil, errNoWays
	}
	notes, err := s.Unlock.Add(unlock.Want{Name: w.Name, Stick: w.Stick, URL: w.URL, Print: w.Fingerprint, PIN: w.PIN, Secret: w.Secret, Key: array.Secret(w.Key), Again: array.Secret(w.Again)})
	if err != nil {
		return nil, err
	}
	return s.unlocking(notes)
}

// AskHelper names another device that runs Tang.
type AskHelper struct {
	URL string `json:"url"`
}

// HelperSeen is what it answered.
type HelperSeen struct {
	URL         string `json:"url"`
	Fingerprint string `json:"fingerprint"` // the same that "tang-show-keys" shows there
}

func (s *Server) askHelper(_ http.ResponseWriter, q *http.Request) (any, error) {
	var a AskHelper
	if err := read(q, &a); err != nil {
		return nil, err
	}
	if s.Unlock == nil {
		return nil, errNoWays
	}
	at, print, err := s.Unlock.Helper(a.URL)
	if err != nil {
		return nil, err
	}
	return HelperSeen{at, print}, nil
}

func (s *Server) lockWay(_ http.ResponseWriter, q *http.Request) (any, error) {
	var x WayLock
	if err := read(q, &x); err != nil {
		return nil, err
	}
	if s.Unlock == nil {
		return nil, errNoWays
	}
	if err := s.Unlock.SetLock(q.PathValue("name"), x.Minutes, x.Anyway); err != nil {
		return nil, err
	}
	return s.unlocking(nil)
}

func (s *Server) removeWay(_ http.ResponseWriter, q *http.Request) (any, error) {
	if s.Unlock == nil {
		return nil, errNoWays
	}
	notes, err := s.Unlock.Remove(q.PathValue("name"))
	if err != nil {
		return nil, err
	}
	return s.unlocking(notes)
}

func (s *Server) open(_ http.ResponseWriter, q *http.Request) (any, error) {
	var o Opening
	if err := read(q, &o); err != nil {
		return nil, err
	}
	if s.Unlock == nil {
		return nil, errNoWays
	}
	if err := s.Unlock.Open(array.Secret(o.Key), o.PIN); err != nil {
		return nil, err
	}
	return s.unlocking(nil)
}

// Tried says what a passphrase opens.
type Tried struct {
	Opens []string `json:"opens"`
	Other []string `json:"other"`
}

func (s *Server) tryKey(_ http.ResponseWriter, q *http.Request) (any, error) {
	var o Opening
	if err := read(q, &o); err != nil {
		return nil, err
	}
	if s.Unlock == nil {
		return Tried{[]string{}, []string{}}, nil
	}
	a, b, err := s.Unlock.Proves(array.Secret(o.Key))
	return Tried{append([]string{}, a...), append([]string{}, b...)}, err
}

func (s *Server) sticks(http.ResponseWriter, *http.Request) (any, error) {
	if s.Unlock == nil {
		return []unlock.Stick{}, nil
	}
	ss, err := s.Unlock.Sticks()
	return append([]unlock.Stick{}, ss...), err
}

func (s *Server) poolHeader(w http.ResponseWriter, q *http.Request) (any, error) {
	if s.Pools == nil {
		return nil, invalid("there are no pools here")
	}
	b, err := s.Pools.Header(q.PathValue("drive"))
	if err != nil {
		return nil, err
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Write(b)
	return nil, nil
}
