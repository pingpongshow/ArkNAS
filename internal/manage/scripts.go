package manage

import (
	"fmt"
	"net/http"
	"strconv"

	"arrayinspect/internal/access"
	"arrayinspect/internal/notify"
	"arrayinspect/internal/rest"
	"arrayinspect/internal/script"
)

// Scripts are the owner's own ones.
type Scripts struct {
	Scripts  []script.Seen `json:"scripts"`
	Problems []string      `json:"problems"` // files that can't be used
}

// OwnScript makes or changes a script. Because it can do everything, a password is needed.
type OwnScript struct {
	Was    string        `json:"was,omitempty"` // the number of the one that is changed
	Script script.Script `json:"script"`
	Own    string        `json:"own_password"`
}

func scriptRoutes() []Route {
	r := func(method, path, says string, in, out any, do func(*Server, http.ResponseWriter, *http.Request, access.Who) (any, error)) Route {
		return Route{rest.Route{Method: method, Path: path, Says: says, In: in, Out: out}, Right{Group: "system", Change: true, Person: true, Admin: true}, do}
	}
	return []Route{
		r("GET", "/scripts", "The owner's own scripts, when they run, and how it went.", nil, Scripts{}, func(s *Server, _ http.ResponseWriter, _ *http.Request, _ access.Who) (any, error) {
			return Scripts{s.Scripts.List(), append([]string{}, s.Scripts.Broken()...)}, nil
		}),
		r("GET", "/scripts/{id}", "One of them, with its text.", nil, script.Seen{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			x, err := s.Scripts.Get(q.PathValue("id"))
			return x, refuse(err)
		}),
		r("PUT", "/scripts", "Makes a script, or changes one. It may do everything with the server, so one's own password is needed.", OwnScript{}, script.Seen{}, func(s *Server, _ http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
			var x OwnScript
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			if err := s.again(who, x.Own, q); err != nil {
				return nil, err
			}
			y, err := s.Scripts.Set(x.Was, x.Script)
			return y, refuse(err)
		}),
		r("DELETE", "/scripts/{id}", "Removes one.", nil, Accepted{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			return Accepted{}, refuse(s.Scripts.Remove(q.PathValue("id")))
		}),
		r("POST", "/scripts/{id}/start", "Runs one now.", nil, Accepted{}, func(s *Server, _ http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
			return Accepted{}, refuse(s.Scripts.Start(q.PathValue("id"), who.Name))
		}),
		r("POST", "/scripts/{id}/stop", "Ends one, with everything that it has started.", nil, Accepted{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			return Accepted{}, refuse(s.Scripts.Stop(q.PathValue("id")))
		}),
		r("PUT", "/scripts/{id}/plan", "Changes only when a script runs. What it does stays the same.", script.Plan{}, script.Seen{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x script.Plan
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			y, err := s.Scripts.SetPlan(q.PathValue("id"), x)
			return y, refuse(err)
		}),
		r("POST", "/scripts/check", "Looks for mistakes in a text. Nothing of it is run.", ScriptText{}, script.Checked{}, func(_ *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x ScriptText
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			y, err := script.Check(q.Context(), x.Text)
			return y, refuse(err)
		}),
		r("GET", "/scripts/{id}/copies", "The texts that were saved before the present one, the newest first.", nil, []script.Copy{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			x, err := s.Scripts.Copies(q.PathValue("id"))
			return x, refuse(err)
		}),
		r("GET", "/scripts/{id}/runs/{number}/log", "What one run has said, at most its last 128 KB. Number 0 is the last run. With ?download, a browser saves it.", nil, "text/plain; charset=utf-8", (*Server).scriptLog),
		r("DELETE", "/scripts/{id}/runs/{number}", "Forgets a run that has ended, with its log. Number 0 means all of them.", nil, Accepted{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			n, err := strconv.Atoi(q.PathValue("number"))
			if err != nil || n < 0 {
				return nil, rest.Fail(http.StatusNotFound, "unknown", "there is no such run")
			}
			return Accepted{}, refuse(s.Scripts.Forget(q.PathValue("id"), n))
		}),
	}
}

// ScriptText is a script that isn't saved yet.
type ScriptText struct {
	Text string `json:"text"`
}

func (s *Server) scriptLog(w http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
	n, err := strconv.Atoi(q.PathValue("number"))
	if err != nil || n < 0 {
		return nil, rest.Fail(http.StatusNotFound, "unknown", "there is no such run")
	}
	b, err := s.Scripts.Log(q.PathValue("id"), n)
	if err != nil {
		return nil, refuse(err)
	}
	if q.URL.Query().Has("download") {
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="script-%s-%d.txt"`, q.PathValue("id")[:8], n))
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Write(b)
	return nil, nil
}

// scriptFacts tell about scripts whose owner wants to know when they fail.
func (s *Server) scriptFacts(add func(key string, l notify.Level, title, text, do, page string)) {
	for _, x := range s.Scripts.List() {
		if !x.Tell {
			continue
		}
		page := "/tools/scripts/" + x.ID
		if x.Failed && x.Last != nil {
			n := x.Last.Number
			if x.Running {
				n--
			}
			add(fmt.Sprintf("script:%s %d", x.ID, n), notify.Warning, "The script "+x.Name+" has failed", "", "Its log says what went wrong", page)
		}
		if x.Why != "" {
			add("script:"+x.ID+" why", notify.Warning, "The script "+x.Name+" didn't run as planned", x.Why, "", page)
		}
	}
	if s.Python != nil {
		for _, x := range s.Python.Broken() {
			add("python:"+x.ID, notify.Warning, "Libraries for "+x.Name+" couldn't be installed", x.Why, "", "/settings/python")
		}
	}
}

// again asks for somebody's own password. A page asks without one first, which isn't a wrong guess.
func (s *Server) again(who access.Who, own string, q *http.Request) error {
	if own == "" && !who.Local {
		return rest.Fail(http.StatusForbidden, "password", "give your own password too")
	}
	return s.Keeper.Again(who, own, client(q))
}
