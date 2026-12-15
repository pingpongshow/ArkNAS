package manage

import (
	"net/http"
	"time"

	"arrayinspect/internal/access"
	"arrayinspect/internal/clock"
	"arrayinspect/internal/rest"
)

// ClockSet is a time that somebody gives.
type ClockSet struct {
	Time time.Time `json:"time"`
}

// ClockTry names a time server.
type ClockTry struct {
	Server string `json:"server"`
}

func (s *Server) clock(_ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
	x, _ := s.Book.Load()
	return s.Host.Clock(q.Context(), x), nil
}

func (s *Server) setClock(w http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
	var x ClockSet
	if err := rest.Read(q, &x); err != nil {
		return nil, err
	}
	if now, _ := s.Book.Load(); !now.Hand {
		return nil, rest.Fail(http.StatusConflict, "refused", "time servers set this clock. Choose to set it by hand first")
	}
	if err := clock.Plausible(x.Time); err != nil {
		return nil, rest.Invalid("%v", err)
	}
	if err := s.Host.SetClock(x.Time); err != nil {
		return nil, refuse(err)
	}
	return s.clock(w, q, who)
}

func (s *Server) tryClock(_ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
	var x ClockTry
	if err := rest.Read(q, &x); err != nil {
		return nil, err
	}
	if !server.MatchString(x.Server) {
		return nil, rest.Invalid("%q isn't the address of a time server", x.Server)
	}
	return clock.Ask(q.Context(), x.Server), nil
}
