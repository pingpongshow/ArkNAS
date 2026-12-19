package manage

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"arrayinspect/internal/access"
	"arrayinspect/internal/programs"
	"arrayinspect/internal/rest"
)

// ProgramEnd ends a program.
type ProgramEnd struct {
	Since time.Time `json:"since"` // when it began, because numbers are used again
	Force bool      `json:"force,omitempty"`
}

// moreRoutes are those of the pages under "Tools" that have a file of their own.
func moreRoutes() []Route {
	var out []Route
	for _, l := range [][]Route{termRoutes(), programRoutes(), deviceRoutes(), graphicRoutes(), problemRoutes(), moreFileRoutes()} {
		out = append(out, l...)
	}
	return out
}

// Often does what these pages need every ten seconds.
func (s *Server) Often(ctx context.Context) {
	if s.Past != nil {
		s.Past.Fresh(8 * time.Second)
	}
	if s.Cards != nil {
		s.Cards.tick(ctx)
	}
	if s.Update != nil {
		s.Update.Note(ctx)
		s.plannedRestart(ctx, time.Now())
	}
	if s.Starter != nil {
		s.Starter.Same(ctx, time.Now())
	}
	s.weekly(ctx, time.Now())
	s.historyTick(time.Now())
	s.remember()
}

func programRoutes() []Route {
	r := func(method, path, says string, right Right, in, out any, do func(*Server, *http.Request) (any, error)) Route {
		return Route{rest.Route{Method: method, Path: path, Says: says, In: in, Out: out}, right, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			return do(s, q)
		}}
	}
	// What a program was started with can have passwords in it.
	see := Right{Group: "system", Person: true, Admin: true}
	pid := func(q *http.Request) (int, error) {
		n, err := strconv.Atoi(q.PathValue("pid"))
		if err != nil || n <= 0 {
			return 0, rest.Invalid("a program has a number")
		}
		return n, nil
	}
	return []Route{
		r("GET", "/system/programs", "What runs on the server, with the busiest first, and how much each container, machine and service needs.", see, nil, programs.View{}, func(s *Server, q *http.Request) (any, error) {
			return s.Programs.Look(q.Context()), nil
		}),
		r("GET", "/system/programs/{pid}", "One of them, with the files on storage that it has open. No drive is woken for that.", see, nil, programs.More{}, func(s *Server, q *http.Request) (any, error) {
			n, err := pid(q)
			if err != nil {
				return nil, err
			}
			x, err := s.Programs.One(n)
			return x, refuse(err)
		}),
		r("POST", "/system/programs/{pid}/end", "Asks a program to end, or ends it by force. What the server itself and storage need can't be ended.", commander, ProgramEnd{}, Accepted{}, func(s *Server, q *http.Request) (any, error) {
			n, err := pid(q)
			if err != nil {
				return nil, err
			}
			var x ProgramEnd
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			return Accepted{}, refuse(s.Programs.End(n, x.Since, x.Force))
		}),
		r("GET", "/system/past", "How busy the server was in the last minutes, newest last.", Right{Group: "system"}, nil, []programs.Sample{}, func(s *Server, _ *http.Request) (any, error) {
			if s.Past != nil {
				s.Past.Fresh(2 * time.Second)
			}
			return s.Past.List(), nil
		}),
	}
}
