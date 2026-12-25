package api

import (
	"errors"
	"net/http"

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
}

// NewWay sets up a way.
type NewWay struct {
	Name        string `json:"name"`
	Stick       string `json:"stick,omitempty"`       // serial number of a USB stick, or the number of its filesystem
	URL         string `json:"url,omitempty"`         // of another device that runs Tang
	Fingerprint string `json:"fingerprint,omitempty"` // of that. Without it, the answer says what it is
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
	for _, w := range ws {
		u.Ways = append(u.Ways, Way{Name: w.Name, USB: w.USB, Helper: w.Helper, PIN: len(w.Salt) > 0, Error: why[w.Name]})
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
	notes, err := s.Unlock.Add(unlock.Want{Name: w.Name, Stick: w.Stick, URL: w.URL, Print: w.Fingerprint, PIN: w.PIN, Key: array.Secret(w.Key), Again: array.Secret(w.Again)})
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
