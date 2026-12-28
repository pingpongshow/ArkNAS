package api

import (
	"net/http"
	"path/filepath"
	"strings"

	"arrayinspect/internal/array"
	"arrayinspect/internal/guest"
	"arrayinspect/internal/mnt"
	"arrayinspect/internal/pool"
)

func (s *Server) poolJournal(http.ResponseWriter, *http.Request) (any, error) {
	if s.Pools == nil {
		return []pool.Event{}, nil
	}
	return append([]pool.Event{}, s.Pools.Past.All()...), nil
}

func (s *Server) pools(http.ResponseWriter, *http.Request) (any, error) {
	out := []Pool{}
	if s.Pools == nil {
		return out, nil
	}
	ps, err := s.Pools.List()
	if err != nil {
		return nil, err
	}
	none := func(x []string) []string { return append([]string{}, x...) }
	for _, p := range ps {
		x := Pool{Name: p.Name, Known: p.Listed, State: "closed", Busy: p.Busy, Filesystem: p.FS, Profile: p.Profile, UUID: p.UUID, Encrypted: p.Vault,
			Degraded: p.Degraded, Mounted: p.Where, Start: p.Start, Drives: []PoolDrive{}, Missing: none(p.Missing), Problems: none(p.Problems), Notes: none(p.Notes), Why: p.Why}
		switch {
		case p.Where != "":
			x.State = "open"
		case len(p.Problems) > 0:
			x.State = "unusable"
		case p.Locked:
			x.State = "locked"
		}
		x.Health, x.Trouble, x.Do = string(p.Grade), p.Text, p.Condition.Do
		if x.Scrub = p.Scrub; p.Scrub != nil && p.Scrub.Outcome == "" {
			x.ScrubDone = p.Pass.Percent
		}
		if p.Change != nil {
			x.Work, x.Percent, x.Moving = p.Change.String(), p.Progress.Percent, p.Moving()
		}
		if p.Use != nil {
			x.Bytes, x.Used = p.Use.Bytes, p.Use.Used
			if p.Use.Profile != "" {
				x.Profile = p.Use.Profile
			}
		}
		for _, d := range p.Devices {
			x.Drives = append(x.Drives, PoolDrive{d.ID, d.Node, d.Role, d.Bytes, p.Condition.Errors[d.ID]})
		}
		out = append(out, x)
	}
	return out, nil
}

// place says whether programs may use a path.
func (s *Server) place(_ http.ResponseWriter, q *http.Request) (any, error) {
	p := Place{Path: q.URL.Query().Get("path")}
	rest, ok := strings.CutPrefix(filepath.Clean(p.Path), s.Mnt+"/")
	if s.Mnt == "" || !ok {
		return nil, invalid("the path has to be below %s", s.Mnt)
	}
	on, real := mnt.Holder(s.Mnt, p.Path)
	p.On, p.Real = on, real
	if r, ok := strings.CutPrefix(real, s.Mnt+"/"); ok { // after following links
		rest = r
	} else if real != "" && real != s.Mnt {
		p.Why = "a part of this path is a link that leads out of the server's storage"
		return p, nil
	}
	name, _, _ := strings.Cut(rest, "/")
	if s.Shares != nil && name == "user" && on != "" {
		_, deep, _ := strings.Cut(rest, "/")
		share, _, _ := strings.Cut(deep, "/")
		if known, why := s.Shares.Standing(share); known {
			p.Ready, p.Why = why == "", why
			return p, nil
		}
	}
	if s.Guests != nil && name == guest.Drives {
		_, deep, _ := strings.Cut(rest, "/")
		one, _, _ := strings.Cut(deep, "/")
		p.Why = s.Guests.Standing(one)
		p.Ready = p.Why == ""
		return p, nil
	}
	if s.Pools != nil {
		if x, ok := s.Pools.Standing(name); ok {
			p.Pool = name
			p.Ready, p.Health, p.Why = x.Why == "" && x.Open, string(x.Grade), x.Why
			if p.Ready && on == "" { // it was just closed
				p.Ready, p.Why = false, "the pool isn't open"
			}
			return p, nil
		}
	}
	if p.Ready = on != ""; !p.Ready {
		p.Why = "nothing is mounted there"
	}
	return p, nil
}

// forPool reports whether a command is about a pool, and not about the array.
func forPool(command string) bool { return strings.HasPrefix(command, "pool ") }

func (s *Server) planPool(a Ask) (*pool.Plan, error) {
	if s.Pools == nil {
		return nil, invalid("there are no pools here")
	}
	return s.Pools.Plan(pool.Command(a.Command), pool.Args{Name: a.Pool, From: a.From, Degraded: a.Degraded, Force: a.Force,
		FS: a.FS, Profile: a.Profile, Disks: a.Drives, Erase: a.Lost, Old: a.Old,
		Key: append(array.Secret(a.Key), a.KeyFile...), NewKey: append(array.Secret(a.NewKey), a.NewKeyFile...)})
}
