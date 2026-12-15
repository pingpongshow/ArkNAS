package manage

import (
	"net/http"
	"slices"
	"strings"
	"time"

	"arrayinspect/internal/access"
	"arrayinspect/internal/api"
	"arrayinspect/internal/task"
	"arrayinspect/internal/users"
)

// schedules lists what the server does by a plan.
func (s *Server) schedules(_ http.ResponseWriter, _ *http.Request, who access.Who) (any, error) {
	out, now := []api.Planned{}, time.Now()
	c := api.Dial(s.Storage)
	c.HTTP.Timeout = 10 * time.Second
	if err := c.Do("GET", "/upkeep", nil, &out); err != nil {
		return nil, err
	}
	for _, p := range s.ZFS.Plans(now) {
		out = append(out, api.Planned{Kind: "snapshots", Of: p.Dataset, Name: p.Dataset, On: true, Every: p.Every, Next: p.Next, About: true, Needed: true, Why: p.Why})
	}
	if on, needed, next := s.Docker.Renewing(now); needed {
		out = append(out, api.Planned{Kind: "updates", On: on, Every: "day", Next: next, Needed: true, Now: s.busyWith("docker renew")})
	} else {
		out = append(out, api.Planned{Kind: "updates", Why: "there is no container"})
	}
	if on, last, next := s.Update.Looks(); on {
		x := api.Planned{Kind: "system", On: true, Every: "day", Next: next, About: true, Needed: true}
		if !last.IsZero() {
			x.Last = &api.LastRan{At: last, State: "done"}
		}
		out = append(out, x)
	}
	if who.Role != users.Admin {
		return out, nil
	}
	save := s.Saves.Settings()
	last, next := s.Saves.Times()
	x := api.Planned{Kind: "containers", On: save.On, Plan: save.When, Next: next, Now: s.busyWith("docker backup"), Needed: save.To != "" || save.On}
	if last != nil {
		x.Last = &api.LastRan{At: last.Began, Ended: last.Ended, State: "done", Text: last.Error}
		if last.Error != "" {
			x.Last.State = "failed"
		} else if len(last.Notes) > 0 {
			x.Last.State, x.Last.Text = "findings", strings.Join(last.Notes, ". ")
		}
	}
	if !x.Needed {
		x.Why = "containers aren't backed up"
	}
	out = append(out, x)
	if s.Backups != nil {
		for _, j := range s.Backups.View().Jobs {
			x := api.Planned{Kind: "backup", Of: j.ID, Name: j.Name, On: j.On && j.When != "", Plan: j.When, Next: j.Next, Now: j.Now != nil, Needed: true, Why: j.Kept.Waits}
			if j.Now != nil && j.Now.OfAll > 0 {
				x.Percent = min(100, float64(j.Now.Bytes)/float64(j.Now.OfAll)*100)
			}
			if l := j.Kept.Last; l != nil {
				state := map[string]string{"done": "done", "failed": "failed", "part": "findings", "asks": "findings"}[l.State]
				if state == "" {
					state = "stopped"
				}
				x.Last = &api.LastRan{At: l.Began, Ended: l.Ended, State: state, Text: l.Error}
			}
			out = append(out, x)
		}
	}
	for _, y := range s.Scripts.List() {
		if slices.Contains([]string{"", "hand", "boot", "storage"}, y.When) { // started by something else than the clock
			continue
		}
		x := api.Planned{Kind: "script", Of: y.ID, Name: y.Name, On: !y.Off, Plan: y.When, Next: y.Next, Now: y.Running, Needed: true, Why: y.Why}
		if l := y.Last; l != nil {
			x.Last = &api.LastRan{At: l.Began, Ended: l.Ended, State: "done"}
			if l.Code != 0 {
				x.Last.State, x.Last.Text = "failed", "it ended with a mistake"
			}
		}
		out = append(out, x)
	}
	return out, nil
}

// busyWith says whether a kind of work is being done now.
func (s *Server) busyWith(kind string) bool {
	for _, t := range s.Tasks.List() {
		if t.Kind == kind && t.State == task.Running {
			return true
		}
	}
	return false
}
