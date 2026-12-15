package api

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	"arrayinspect/internal/lan"
	"arrayinspect/internal/rest"
	"arrayinspect/internal/share"
	"arrayinspect/internal/users"
)

// People is who may use shares over the network.
type People struct {
	Users []users.User `json:"users"`
	Least int          `json:"least_password"` // characters of a password for the pages
}

// PeopleRules are for everybody together.
type PeopleRules struct {
	Least int `json:"least_password"` // between 4 and 64
}

// Person makes a user, or changes one. Without a password it stays the same.
type Person struct {
	Comment  *string `json:"comment,omitempty"`
	Password string  `json:"password,omitempty"`
	Role     string  `json:"role,omitempty"`   // admin, viewer or share
	Shares   *bool   `json:"shares,omitempty"` // whether the password is also good for shares
}

var noUsers = rest.With(http.StatusNotFound, "unknown", errors.New("there are no users here"))

// offer tells the network services at once what has changed.
func (s *Server) offer() {
	if s.Offer != nil {
		s.Offer() // the daemon's regular look says what went wrong
	}
}

func (s *Server) users(http.ResponseWriter, *http.Request) (any, error) {
	if s.Users == nil {
		return nil, noUsers
	}
	return People{s.Users.List(), s.Users.Least()}, nil
}

func (s *Server) setPeopleRules(w http.ResponseWriter, q *http.Request) (any, error) {
	if s.Users == nil {
		return nil, noUsers
	}
	var x PeopleRules
	if err := read(q, &x); err != nil {
		return nil, err
	}
	if err := s.Users.SetLeast(x.Least); err != nil {
		return nil, err
	}
	return s.users(w, q)
}

func (s *Server) setUser(w http.ResponseWriter, q *http.Request) (any, error) {
	if s.Users == nil {
		return nil, noUsers
	}
	name := q.PathValue("name")
	var x Person
	if err := read(q, &x); err != nil {
		return nil, err
	}
	if err := s.Users.Set(name, users.Change(x)); err != nil {
		return nil, err
	}
	s.offer()
	return s.users(w, q)
}

func (s *Server) removeUser(w http.ResponseWriter, q *http.Request) (any, error) {
	if s.Users == nil {
		return nil, noUsers
	}
	name := q.PathValue("name")
	if !s.Users.Has(name) {
		return nil, rest.With(http.StatusNotFound, "unknown", errors.New("there is no user "+name))
	}
	if s.Shares != nil { // first, or someone new with the same name would get into their shares
		if err := s.Shares.Forget(name); err != nil {
			return nil, err
		}
	}
	if err := s.undirect(name); err != nil {
		return nil, err
	}
	err := s.Users.Remove(name)
	s.offer()
	if err != nil {
		return nil, err
	}
	return s.users(w, q)
}

// undirect takes a person out of the list of whole disks that people see. What nobody is
// left for isn't offered any more.
func (s *Server) undirect(name string) error {
	if s.Settings == nil || s.SetSettings == nil {
		return nil
	}
	x, gone := s.Settings(), func(n string) bool { return n == name }
	out := []lan.Direct{}
	found := false
	for _, d := range x.Direct {
		found = found || slices.ContainsFunc(append(slices.Clone(d.Write), d.Read...), gone)
		d.Write, d.Read = slices.DeleteFunc(append([]string{}, d.Write...), gone), slices.DeleteFunc(append([]string{}, d.Read...), gone)
		if len(d.Write)+len(d.Read) > 0 {
			out = append(out, d)
		}
	}
	if !found {
		return nil
	}
	x.Direct = out
	return s.SetSettings(x)
}

func (s *Server) importUsers(_ http.ResponseWriter, q *http.Request) (any, error) {
	if s.Users == nil {
		return nil, noUsers
	}
	var x Takeover
	if err := read(q, &x); err != nil {
		return nil, err
	}
	o, err := users.FromUnraid(x.From)
	if err != nil {
		return nil, invalid("%v", err)
	}
	if x.Take {
		more, err := s.Users.Import(o)
		if err != nil {
			return nil, err
		}
		o.Notes = append(o.Notes, more...)
		s.offer()
	}
	return o, nil
}

// strangers names the users in a share's new settings that don't exist.
func (s *Server) strangers(was, now []string) error {
	var no []string
	for _, n := range now {
		if s.Users != nil && !slices.Contains(was, n) && !share.Domain.MatchString(n) && !s.Users.Has(n) {
			no = append(no, n)
		}
	}
	if len(no) > 0 {
		return invalid("there is no user %s. Make them first, with \"user add\"", strings.Join(no, ", "))
	}
	return nil
}
