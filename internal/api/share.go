package api

import (
	"errors"
	"net/http"
	"slices"

	"arrayinspect/internal/rest"
	"arrayinspect/internal/share"
)

// Shares is what is known about the shares.
type Shares struct {
	At       string       `json:"at"` // the folder that shows all of them
	Shares   []share.Seen `json:"shares"`
	Problems []string     `json:"problems"` // settings that can't be used, and disks that can't be read
}

// NewName is a share's new name.
type NewName struct {
	To string `json:"to"`
}

// Takeover asks for the shares of an Unraid system.
type Takeover struct {
	From string `json:"from"` // a copy of its config folder
	Take bool   `json:"take"` // save them, and don't only show them
}

// follow shows at once what a change of the storage means for the shares.
func (s *Server) follow() {
	if s.Shares != nil {
		s.Shares.Sync() // the daemon's regular look says what went wrong
	}
	s.offer()
}

var noShares = rest.With(http.StatusNotFound, "unknown", errors.New("there are no shares here"))

func (s *Server) shares(http.ResponseWriter, *http.Request) (any, error) {
	if s.Shares == nil {
		return nil, noShares
	}
	all, bad, err := s.Shares.List()
	bad = append([]string{}, bad...)
	if s.Unoffered != nil {
		bad = append(bad, s.Unoffered()...)
	}
	return Shares{s.Shares.Host.Where(), all, bad}, err
}

func (s *Server) setShare(w http.ResponseWriter, q *http.Request) (any, error) {
	if s.Shares == nil {
		return nil, noShares
	}
	x := share.Usual(q.PathValue("name"))
	if err := read(q, &x); err != nil {
		return nil, err
	}
	if x.Name != q.PathValue("name") {
		return nil, invalid("the name in the settings is another one. To change a name, rename the share")
	}
	var old share.Share
	for _, o := range s.Shares.Settings() {
		if o.Name == x.Name {
			old = o
		}
	}
	if err := s.strangers(append(slices.Clone(old.SMB.Write), old.SMB.Read...), append(slices.Clone(x.SMB.Write), x.SMB.Read...)); err != nil {
		return nil, err
	}
	if err := s.Shares.Set(x); err != nil {
		return nil, err
	}
	s.offer()
	return s.shares(w, q)
}

// Several is the whole settings of some shares.
type Several struct {
	Shares []share.Share `json:"shares"`
}

func (s *Server) setShares(w http.ResponseWriter, q *http.Request) (any, error) {
	if s.Shares == nil {
		return nil, noShares
	}
	var x Several
	if err := read(q, &x); err != nil {
		return nil, err
	}
	old := map[string][]string{}
	for _, o := range s.Shares.Settings() {
		old[o.Name] = append(slices.Clone(o.SMB.Write), o.SMB.Read...)
	}
	for _, n := range x.Shares {
		if err := s.strangers(old[n.Name], append(slices.Clone(n.SMB.Write), n.SMB.Read...)); err != nil {
			return nil, err
		}
	}
	if err := s.Shares.SetAll(x.Shares); err != nil {
		return nil, err
	}
	s.offer()
	return s.shares(w, q)
}

// Allowed is what somebody may do in shares, by their names.
type Allowed struct {
	Shares map[string]string `json:"shares"`
}

func (s *Server) allow(w http.ResponseWriter, q *http.Request) (any, error) {
	if s.Shares == nil {
		return nil, noShares
	}
	var x Allowed
	if err := read(q, &x); err != nil {
		return nil, err
	}
	if err := s.strangers(nil, []string{q.PathValue("user")}); err != nil {
		return nil, err
	}
	if err := s.Shares.Allow(q.PathValue("user"), x.Shares); err != nil {
		return nil, err
	}
	s.offer()
	return s.shares(w, q)
}

// Hollow says whether something is in a share.
type Hollow struct {
	Empty bool `json:"empty"`
}

func (s *Server) hollow(_ http.ResponseWriter, q *http.Request) (any, error) {
	if s.Shares == nil {
		return nil, noShares
	}
	e, err := s.Shares.Empty(q.PathValue("name"))
	return Hollow{e}, err
}

// Measuring names shares. None means all.
type Measuring struct {
	Shares []string `json:"shares"`
}

func (s *Server) measure(w http.ResponseWriter, q *http.Request) (any, error) {
	if s.Shares == nil {
		return nil, noShares
	}
	var x Measuring
	if err := read(q, &x); err != nil {
		return nil, err
	}
	if err := s.Shares.Measure(x.Shares); err != nil {
		return nil, err
	}
	return s.shares(w, q)
}

func (s *Server) endMeasure(w http.ResponseWriter, q *http.Request) (any, error) {
	if s.Shares == nil {
		return nil, noShares
	}
	s.Shares.EndMeasure()
	return s.shares(w, q)
}

func (s *Server) renameShare(w http.ResponseWriter, q *http.Request) (any, error) {
	if s.Shares == nil {
		return nil, noShares
	}
	var x NewName
	if err := read(q, &x); err != nil {
		return nil, err
	}
	if err := s.Shares.Rename(q.PathValue("name"), x.To); err != nil {
		return nil, err
	}
	s.offer()
	return s.shares(w, q)
}

func (s *Server) removeShare(w http.ResponseWriter, q *http.Request) (any, error) {
	if s.Shares == nil {
		return nil, noShares
	}
	if err := s.Shares.Remove(q.PathValue("name")); err != nil {
		return nil, err
	}
	s.offer()
	return s.shares(w, q)
}

func (s *Server) importShares(_ http.ResponseWriter, q *http.Request) (any, error) {
	if s.Shares == nil {
		return nil, noShares
	}
	var x Takeover
	if err := read(q, &x); err != nil {
		return nil, err
	}
	o, err := share.FromUnraid(x.From)
	if err != nil {
		return nil, invalid("%v", err)
	}
	if !x.Take {
		return o, nil
	}
	more, err := s.Shares.Import(o)
	if err != nil {
		return nil, err
	}
	o.Notes = append(o.Notes, more...)
	for _, x := range o.Shares {
		if s.Users != nil {
			for _, n := range append(slices.Clone(x.SMB.Write), x.SMB.Read...) {
				if !s.Users.Has(n) {
					o.Notes = append(o.Notes, x.Name+": "+n+" may use it, but there is no such user yet. \"user import\" takes them over too")
				}
			}
		}
	}
	defer s.offer()
	if c := s.Settings(); len(o.Include)+len(o.Exclude) > 0 && len(c.Shares.Include)+len(c.Shares.Exclude) == 0 {
		c.Shares = share.Care{Include: o.Include, Exclude: o.Exclude}
		if err := c.Shares.Valid(); err != nil {
			o.Notes = append(o.Notes, "the disks for all shares stay as they are: "+err.Error())
		} else if err := s.SetSettings(c); err != nil {
			return nil, err
		}
	}
	return o, nil
}
