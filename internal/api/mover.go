package api

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"time"

	"arrayinspect/internal/mover"
	"arrayinspect/internal/rest"
	"arrayinspect/internal/share"
)

// Mover is what the mover does and did.
type Mover struct {
	Now  *mover.Run `json:"now,omitempty"`
	Last *mover.Run `json:"last,omitempty"` // since the computer was started
}

// Moving asks for a run.
type Moving struct {
	Shares []string `json:"shares,omitempty"` // or all
}

var noMover = rest.With(http.StatusNotFound, "unknown", errors.New("there is no mover here"))

// mover answers at once, or with ?wait=SECONDS when the run has ended.
func (s *Server) mover(_ http.ResponseWriter, q *http.Request) (any, error) {
	if s.Mover == nil {
		return nil, noMover
	}
	wait, _ := strconv.Atoi(q.URL.Query().Get("wait"))
	end := time.Now().Add(time.Duration(min(max(wait, 0), 60)) * time.Second)
	for {
		now, last := s.Mover.State()
		if now == nil || !time.Now().Before(end) || q.Context().Err() != nil {
			return Mover{now, last}, nil
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func (s *Server) startMover(w http.ResponseWriter, q *http.Request) (any, error) {
	if s.Mover == nil || s.Shares == nil {
		return nil, noMover
	}
	var x Moving
	if err := read(q, &x); err != nil {
		return nil, err
	}
	if len(x.Shares) > 0 {
		all, _, err := s.Shares.List()
		if err != nil {
			return nil, err
		}
		for _, n := range x.Shares {
			i := slices.IndexFunc(all, func(y share.Seen) bool { return y.Name == n })
			if i < 0 {
				return nil, invalid("there is no share %q", n)
			} else if all[i].Place.Mover == "off" {
				return nil, &mover.Refused{Why: "the mover is off for the share " + n}
			}
		}
	}
	if err := s.Mover.Start("person", x.Shares); err != nil {
		return nil, err
	}
	return s.mover(w, q)
}

func (s *Server) stopMover(w http.ResponseWriter, q *http.Request) (any, error) {
	if s.Mover == nil {
		return nil, noMover
	}
	if err := s.Mover.Stop("someone stopped it"); err != nil {
		return nil, err
	}
	return s.mover(w, q)
}

// Shifting is what goes on between disks of the array.
type Shifting struct {
	Now   *mover.Run       `json:"now,omitempty"`
	Last  *mover.Run       `json:"last,omitempty"`
	Plan  *share.ShiftPlan `json:"plan,omitempty"`
	Error string           `json:"error,omitempty"` // why there is no plan
}

// ShiftStart names the plan that was looked at.
type ShiftStart struct {
	Plan string `json:"plan"`
}

func (s *Server) shifting(http.ResponseWriter, *http.Request) (any, error) {
	if s.Shift == nil {
		return nil, noMover
	}
	var x Shifting
	x.Now, x.Last = s.Mover.State()
	if x.Last != nil && x.Last.What == "" {
		x.Last = nil
	}
	x.Plan, x.Error = s.Shift.State()
	return x, nil
}

func (s *Server) planShift(w http.ResponseWriter, q *http.Request) (any, error) {
	var x share.Shift
	if s.Shift == nil {
		return nil, noMover
	} else if err := read(q, &x); err != nil {
		return nil, err
	} else if err := s.Shift.Plan(x); err != nil {
		return nil, err
	}
	return s.shifting(w, q)
}

func (s *Server) forgetShift(w http.ResponseWriter, q *http.Request) (any, error) {
	if s.Shift != nil {
		s.Shift.Forget()
	}
	return s.shifting(w, q)
}

func (s *Server) startShift(w http.ResponseWriter, q *http.Request) (any, error) {
	var x ShiftStart
	if s.Shift == nil {
		return nil, noMover
	} else if err := read(q, &x); err != nil {
		return nil, err
	} else if err := s.Shift.Start(x.Plan); err != nil {
		return nil, err
	}
	return s.shifting(w, q)
}
