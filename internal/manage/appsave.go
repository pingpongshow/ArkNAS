package manage

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"arrayinspect/internal/access"
	"arrayinspect/internal/appsave"
	"arrayinspect/internal/notify"
	"arrayinspect/internal/rest"
	"arrayinspect/internal/task"
)

// The tasks about backups of containers. All are about the same, so never two run at once.
const (
	SaveApps  = "docker backup"
	BringApps = "docker restore"
	saves     = "backup of containers"
)

type saving struct {
	Plan bool `json:"plan,omitempty"`
}

func appsaveRoutes() []Route {
	r := func(method, path, about string, right Right, in, out any, do func(*Server, http.ResponseWriter, *http.Request, access.Who) (any, error)) Route {
		return Route{rest.Route{Method: method, Path: path, Says: about, In: in, Out: out}, right, do}
	}
	read, change := Right{Group: "docker"}, Right{Group: "docker", Change: true}
	look := func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
		return s.Saves.Look(q.Context()), nil
	}
	return []Route{
		r("GET", "/docker/backup", "Backups of what containers have stored: the plan, what is part of it, and those that are there.", read, nil, appsave.View{}, look),
		r("PUT", "/docker/backup", "Changes the plan. What isn't given stays as it was.", change, appsave.Settings{}, appsave.View{}, func(s *Server, w http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
			x := s.Saves.Settings()
			x.Leave, x.Also, x.Skip, x.Run = nil, nil, nil, nil // lists are given whole
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			if err := s.Saves.Set(x); err != nil {
				return nil, refuse(err)
			}
			return look(s, w, q, who)
		}),
		r("POST", "/docker/backup", "Makes a backup now.", change, nil, Accepted{}, func(s *Server, _ http.ResponseWriter, _ *http.Request, who access.Who) (any, error) {
			return accept(s.Tasks.Add(SaveApps, saves, who.Name, saving{}))
		}),
		r("POST", "/docker/backup/restore", "Puts the folders of one container or group back as they were in a backup. What is there now is put aside next to it. If the container itself is gone, it's made again.", change, appsave.Wish{}, Accepted{}, func(s *Server, _ http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
			var x appsave.Wish
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			x.By = who.Name
			return accept(s.Tasks.Add(BringApps, saves, who.Name, x))
		}),
		r("DELETE", "/docker/backup/{id}", "Deletes a backup.", change, nil, appsave.View{}, func(s *Server, w http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
			if err := s.Saves.Remove(q.PathValue("id")); err != nil {
				return nil, refuse(err)
			}
			return look(s, w, q, who)
		}),
	}
}

// SaveTask does what a task about these backups says.
func (s *Server) SaveTask(ctx context.Context, t task.Task, step task.Step) error {
	if t.Kind == BringApps {
		var x appsave.Wish
		if err := json.Unmarshal(t.Args, &x); err != nil {
			return err
		}
		return s.Saves.Restore(ctx, x, step)
	}
	var x saving
	if err := json.Unmarshal(t.Args, &x); err != nil {
		return err
	}
	return s.Saves.Make(ctx, x.Plan, step)
}

// Planned begins what is due for containers.
func (s *Server) Planned(now time.Time) {
	if s.Saves.Due() {
		s.Tasks.Add(SaveApps, saves, "schedule", saving{Plan: true})
	}
	if s.Docker.RenewNow(now) {
		s.Tasks.Add("docker renew", "updates", "schedule", nil)
	}
}

// Saved tells how a backup went that nobody was waiting for.
func (s *Server) Saved(r appsave.Last) {
	if !r.Plan {
		return
	}
	f := notify.Fact{Key: "docker backup " + r.Began.UTC().Format(time.RFC3339), Page: "/docker/backup"}
	switch {
	case r.Error != "":
		f.Level, f.Title, f.Text, f.Do = notify.Warning, "The containers weren't backed up", capital(r.Error), "The backups from before are still there"
	case len(r.Notes) > 0:
		f.Level, f.Title, f.Text = notify.Note, "The containers were backed up, with notes", capital(strings.Join(r.Notes, ". "))
	default:
		f.Level, f.Title = notify.Note, "The containers were backed up"
	}
	s.Notices.Once(f)
}

// Renew updates containers by the plan, and tells what happened.
func (s *Server) Renew(ctx context.Context, step task.Step) error {
	done, bad, err := s.Docker.RenewAll(ctx, step)
	at := time.Now().UTC().Format(time.RFC3339)
	if len(done) > 0 {
		s.Notices.Once(notify.Fact{Key: "docker renewed " + at, Level: notify.Note, Title: "Containers were updated", Text: strings.Join(done, ", "), Page: "/docker"})
	}
	if len(bad) > 0 {
		s.Notices.Once(notify.Fact{Key: "docker not renewed " + at, Level: notify.Warning, Title: "Some containers weren't updated", Text: capital(strings.Join(bad, ". ")), Do: "They go on with their old version. After three tries, only you can update them to this version", Page: "/docker"})
	}
	return err
}

// Packed is a file with the server's settings. without names machines whose firmware isn't in it.
func (s *Server) Packed(passphrase string) (name string, b []byte, without []string, err error) {
	if b, without, err = s.plainConfig(); err != nil {
		return "", nil, nil, err
	}
	a := About{Server: s.Host.Name(), Version: s.Version, Made: time.Now().UTC().Truncate(time.Second)}
	if b, err = seal(passphrase, a, b); err != nil {
		return "", nil, nil, err
	}
	return fmt.Sprintf("%s-%s.arknas", a.Server, a.Made.Format("2006-01-02")), b, without, nil
}
