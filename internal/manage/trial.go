package manage

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"arrayinspect/internal/access"
	"arrayinspect/internal/docker"
	"arrayinspect/internal/guard"
	"arrayinspect/internal/rest"
	"arrayinspect/internal/task"
	"arrayinspect/internal/trial"
)

// TrialView says whether the server is only being tried.
type TrialView struct {
	On     bool         `json:"on"`
	Trial  *trial.State `json:"trial,omitempty"`
	Images bool         `json:"images"`         // Docker works with the images that Unraid had
	Work   *task.Task   `json:"work,omitempty"` // the end of it, or staying, while that takes time
	Error  string       `json:"error,omitempty"`
	// Left: the drives of this computer are only read, as a file on the stick says. But are the
	// serial numbers of those that may be used nevertheless.
	Left bool     `json:"left"`
	But  []string `json:"but,omitempty"`
}

const (
	trialEnd  = "trial end"
	trialKeep = "trial keep"
)

func trialRoutes() []Route {
	r := func(method, path, says string, right Right, out any, do func(*Server, http.ResponseWriter, *http.Request, access.Who) (any, error)) Route {
		return Route{rest.Route{Method: method, Path: path, Says: says, Out: out}, right, do}
	}
	boss := Right{Group: "system", Change: true, Person: true, Admin: true}
	return []Route{
		r("GET", "/trial", "Whether the server is in trial mode. Everything works and writes as usual in it, but changes of the array, the pools, the drives' formats and encryption are refused, so that the server can be started with Unraid again at any time.", Right{Group: "system"}, TrialView{}, (*Server).trialNow),
		r("POST", "/trial", "Begins the trial mode. The settings of Unraid's stick have to be read before.", boss, TrialView{}, (*Server).trialBegin),
		r("POST", "/trial/end", "Cleans up what the trial has made beside the files of shares, so that the server can be started with Unraid again. Docker is switched off, and what containers kept in Docker's own volumes since the beginning is lost.", boss, Accepted{}, trialOver(trialEnd)),
		r("POST", "/trial/keep", "Ends the trial mode, and everything stays in use. Containers move from Unraid's images to own ones.", boss, Accepted{}, trialOver(trialKeep)),
	}
}

// trying refuses what would keep Unraid from working as before.
func (s *Server) trying(what string) error {
	if trial.Now(s.Config) != nil {
		return refuse(trial.Refuse(what))
	}
	return nil
}

// tried refuses to go on with a trial that was cleaned up already.
func (s *Server) tried() error {
	if t := trial.Now(s.Config); t != nil && !t.Ended.IsZero() {
		return rest.Fail(http.StatusConflict, "refused", "the trial has ended, and the server is ready for Unraid. Begin the trial again first")
	}
	return nil
}

func (s *Server) trialNow(http.ResponseWriter, *http.Request, access.Who) (any, error) {
	t := trial.Now(s.Config)
	v := TrialView{On: t != nil, Trial: t, Images: s.Docker.Settings().Copy != "", Left: guard.Left(), But: guard.LeftBut()}
	for _, k := range s.Tasks.List() {
		if k.Kind != trialEnd && k.Kind != trialKeep {
			continue
		}
		k.Args = nil
		if v.Work == nil || k.Began.After(v.Work.Began) {
			v.Work = &k
		}
	}
	if v.Work != nil && !v.Work.Ended.IsZero() {
		if v.On && t.Ended.IsZero() {
			v.Error = v.Work.Error
		}
		v.Work = nil
	}
	return v, nil
}

func (s *Server) setTrial(t *trial.State) error {
	was := trial.Now(s.Config)
	if err := trial.Set(s.Config, t); err != nil {
		return err
	}
	if err := s.Persist(); err != nil {
		return errors.Join(err, trial.Set(s.Config, was))
	}
	return nil
}

func (s *Server) trialBegin(w http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
	if t := trial.Now(s.Config); t != nil && t.Ended.IsZero() {
		return s.trialNow(w, q, who)
	}
	b, err := s.back()
	if err != nil {
		return nil, err
	}
	if b.Answer == "no" {
		return nil, rest.Fail(http.StatusConflict, "refused", "the disks aren't as Unraid knows them any more, so there is no way back that a trial could keep open: %s", strings.Join(b.Why, ". "))
	}
	if s.VMs.Settings().Enabled {
		return nil, rest.Fail(http.StatusConflict, "refused", "virtual machines aren't part of a trial. Switch them off first")
	}
	if err := s.setTrial(&trial.State{Since: time.Now().UTC().Truncate(time.Second)}); err != nil {
		return nil, err
	}
	return s.trialNow(w, q, who)
}

func trialOver(kind string) func(*Server, http.ResponseWriter, *http.Request, access.Who) (any, error) {
	return func(s *Server, _ http.ResponseWriter, _ *http.Request, who access.Who) (any, error) {
		if trial.Now(s.Config) == nil {
			return nil, rest.Fail(http.StatusConflict, "refused", "the server isn't in trial mode")
		}
		return accept(s.Tasks.Add(kind, "trial", who.Name, nil)) // with the same word, so that never both run
	}
}

// Trial carries out the end of a trial, in one way or the other. It can be cut short at any
// time, and done once more then.
func (s *Server) Trial(_ context.Context, kind string, step task.Step) error {
	t := trial.Now(s.Config)
	if t == nil {
		return nil
	}
	if kind == trialKeep {
		return s.trialStay(t, step)
	}
	step("Containers are being ended", 0, 0)
	d := s.Docker.Settings()
	if err := s.trialPool(d); err != nil {
		return err
	}
	d.Enabled = false
	if err := s.Docker.SetSettings(d); err != nil {
		return err
	}
	if d.Copy != "" || t.Docker {
		step("What the trial has made is being removed", 0, 0)
		if err := docker.Forget(d, t.Docker); err != nil {
			return err
		}
		d.Copy = ""
		if err := s.Docker.SetSettings(d); err != nil {
			return err
		}
	}
	t.Docker, t.Ended = false, time.Now().UTC().Truncate(time.Second)
	return s.setTrial(t)
}

// trialPool says why Docker's pool can't be used, if there is something on it.
func (s *Server) trialPool(d docker.Daemon) error {
	if d.Pool == "" || d.Copy == "" && !d.Enabled {
		return nil
	}
	for _, p := range []string{"/mnt/" + d.Pool, filepath.Dir(d.Copy)} {
		if p == "." {
			continue
		}
		if ok, why := s.Docker.Host.Ready(p); !ok {
			return errors.New(p + " is needed for this, and it isn't there: " + why)
		}
	}
	return nil
}

func (s *Server) trialStay(t *trial.State, step task.Step) error {
	d := s.Docker.Settings()
	if d.Copy != "" {
		if err := s.trialPool(d); err != nil {
			return err
		}
		if !t.Stay { // if this is cut short, it's known that Docker was on
			t.Stay = d.Enabled
			if err := s.setTrial(t); err != nil {
				return err
			}
		}
		step("Containers are being ended", 0, 0)
		d.Enabled = false
		if err := s.Docker.SetSettings(d); err != nil {
			return err
		}
		if err := docker.Stay(d, filepath.Join(s.Private, "unraid.layer"), func(v string) { step("Copying the files of the volume "+v, 0, 0) }); err != nil {
			return err
		}
		d.Copy, d.Enabled = "", t.Stay
		if err := s.Docker.SetSettings(d); err != nil {
			return err
		}
	}
	return s.setTrial(nil)
}

// oldImages tells whether Docker can work with Unraid's images as they are. old.mu must be held.
func (s *Server) oldImages(file string) bool {
	if s.Docker.Settings().Copy != "" {
		return true
	}
	if i, err := os.Stat(docker.Below(file)); err != nil || !i.Mode().IsRegular() {
		return false
	}
	fits := false
	err := s.look(file, func(dir string) error { fits = docker.Driver(dir) != ""; return nil })
	return err == nil && fits
}

// TrialTask is for the runner of tasks.
func (s *Server) TrialTask(kind string) func(context.Context, task.Task, task.Step) error {
	return func(ctx context.Context, _ task.Task, step task.Step) error { return s.Trial(ctx, kind, step) }
}

// TrialTasks are the kinds that it can do.
var TrialTasks = []string{trialEnd, trialKeep}
