package main

import "arrayinspect/internal/lan"

// realm is the Active Directory domain of the server.
type realm struct {
	s       *lan.Services
	config  string
	want    func() lan.Want
	persist func() error
}

func (r realm) Standing() lan.DomainView          { return r.s.Standing(lan.Of(r.config)) }
func (r realm) Members() (lan.DomainNames, error) { return r.s.Members(lan.Of(r.config)) }
func (r realm) Join(j lan.Joining) error          { return r.s.Join(r.want(), j, r.persist) }
func (r realm) Quit(j lan.Joining) error          { return r.s.Quit(r.want(), j, r.persist) }
