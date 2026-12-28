package manage

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"slices"
	"time"

	"arrayinspect/internal/access"
	"arrayinspect/internal/docker"
	"arrayinspect/internal/journal"
	"arrayinspect/internal/logview"
	"arrayinspect/internal/names"
	"arrayinspect/internal/notify"
	"arrayinspect/internal/rest"
	"arrayinspect/internal/settings"
	"arrayinspect/internal/update"
)

// UpdateBack is how to go back.
type UpdateBack struct {
	Settings bool `json:"settings"` // also as they were before the present version came. The server restarts at once
}

// UpdateRestart is when the server restarts by itself, so that the other version starts.
type UpdateRestart struct {
	At time.Time `json:"at"` // the zero time is never
}

// updates adds how long a restart takes here.
func (s *Server) updates(ctx context.Context) (update.View, error) {
	v, err := s.Update.View(ctx)
	if err == nil {
		v.Away = away(boots(asked(ctx, "--list-boots", "-o", "json")))
	}
	return v, err
}

// away is how long the server was gone at its last restart, in seconds, with a minute for
// what starts last. 0 is when it isn't known, or when the server was switched off.
func away(bs []logview.Boot) int {
	for i := 0; i+1 < len(bs); i++ {
		if d := bs[i].From.Sub(bs[i+1].To); d > 0 && d < 20*time.Minute {
			return int(d.Seconds()) + 60
		}
	}
	return 0
}

// formerSettings takes the settings that were kept before the present version came.
func (s *Server) formerSettings(ctx context.Context) error {
	b, err := s.Update.Kept(ctx)
	if err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "former-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if err := settings.Unpack(b, tmp); err != nil {
		return fmt.Errorf("the settings from before the update can't be used: %w", err)
	}
	if _, err := power(tmp); err != nil {
		return err
	}
	if err := settings.Stage(s.Config, b, append(slices.Clone(layout), "updates.json")); err != nil {
		return err
	}
	if err := s.Persist(); err != nil {
		return errors.Join(err, settings.Unstage(s.Config))
	}
	return nil
}

// planned restarts the server when somebody chose a time for it.
func (s *Server) plannedRestart(ctx context.Context, now time.Time) {
	if s.Update == nil {
		return
	}
	what := s.Update.Ripe(now)
	if what == "" || what == "now" && s.busy() != nil { // it waits until storage is ready
		return
	}
	if err := s.Update.Plan(ctx, time.Time{}); err != nil {
		log.Printf("the planned restart can't be taken out of the list, so it doesn't happen: %v", err)
		return
	}
	if what == "now" {
		log.Print("restarting for the new version, as planned")
		if err := s.Host.Power("reboot"); err == nil {
			return
		}
	}
	s.Notices.Once(notify.Fact{Key: "server:update restart " + now.UTC().Format(time.RFC3339), Level: notify.Warning, Title: "The planned restart didn't happen", Text: "Storage was busy, or the server was off at that time.", Do: "Restart it when it suits you, or choose another time", Page: "/tools/update"})
}

func updateRoutes() []Route {
	r := func(method, path, says string, right Right, in, out any, do func(*Server, http.ResponseWriter, *http.Request, access.Who) (any, error)) Route {
		return Route{rest.Route{Method: method, Path: path, Says: says, In: in, Out: out}, right, do}
	}
	then := func(do func(*Server, *http.Request) error) func(*Server, http.ResponseWriter, *http.Request, access.Who) (any, error) {
		return func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			if err := do(s, q); err != nil {
				log.Printf("%s %s: %v", q.Method, q.URL.Path, err) // the log keeps it after the page is closed
				return nil, refuse(err)
			}
			return s.updates(q.Context())
		}
	}
	return []Route{
		r("GET", "/system/update", "Both versions of the system on the boot stick, and a newer one if it was found.", Right{Group: "system"}, nil, update.View{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			return s.updates(q.Context())
		}),
		r("POST", "/system/update/look", "Looks for a newer version at the address for updates. Nothing about this server is sent there.", commander, nil, update.View{}, then(func(s *Server, q *http.Request) error { return s.Update.Look(q.Context()) })),
		r("GET", "/system/update/log", "What is new in the last versions, newest first, as ArkNAS's releases on GitHub say it. With an address of your own it's empty.", Right{Group: "system"}, nil, []update.Release{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			l, err := s.Update.Log(q.Context())
			return l, refuse(err)
		}),
		r("POST", "/system/update/install", "Loads the version that was found and writes it over the older copy on the stick. It's tried at the next restart.", commander, nil, update.View{},
			// It goes on when the page is closed.
			then(func(s *Server, q *http.Request) error { return s.Update.Fetch(context.WithoutCancel(q.Context())) })),
		r("POST", "/system/update/file", "Installs the update file that is sent as the body of the request.", commander, nil, update.View{}, then(func(s *Server, q *http.Request) error {
			return s.Update.File(context.WithoutCancel(q.Context()), q.Body, q.ContentLength)
		})),
		r("POST", "/system/update/back", "Uses the other version from the next restart on. With \"settings\", also the settings as they were before the present version came; then the server restarts at once.", commander, UpdateBack{}, update.View{}, then(func(s *Server, q *http.Request) error {
			var x UpdateBack
			if q.ContentLength != 0 {
				if err := rest.Read(q, &x); err != nil {
					return err
				}
			}
			ctx := context.WithoutCancel(q.Context())
			if !x.Settings {
				return s.Update.Back(ctx)
			}
			if err := s.trying("Taking former settings"); err != nil {
				return err
			}
			if err := s.busy(); err != nil {
				return err
			}
			if err := s.Update.Back(ctx); err != nil {
				return err
			}
			if err := s.formerSettings(ctx); err != nil {
				return errors.Join(err, s.Update.Stay(ctx))
			}
			if err := s.Host.Power("reboot"); err != nil {
				return errors.Join(err, settings.Unstage(s.Config), s.Persist(), s.Update.Stay(ctx))
			}
			return nil
		})),
		r("PUT", "/system/update/restart", "Restarts the server at a time, so that the version that waits starts. Without a time it doesn't restart by itself.", commander, UpdateRestart{}, update.View{}, then(func(s *Server, q *http.Request) error {
			var x UpdateRestart
			if err := rest.Read(q, &x); err != nil {
				return err
			}
			return s.Update.Plan(q.Context(), x.At)
		})),
		r("POST", "/system/update/stay", "Stays with the present version, if the other one was to be used.", commander, nil, update.View{}, then(func(s *Server, q *http.Request) error { return s.Update.Stay(context.WithoutCancel(q.Context())) })),
	}
}

func (s *Server) updateFacts(ctx context.Context, add func(key string, l notify.Level, title, text, do, page string)) {
	v, err := s.Update.View(ctx)
	if err != nil || v.Busy != "" {
		return
	}
	if v.Failed && v.Other != nil {
		add(fmt.Sprintf("server:update failed %d", v.Other.Build), notify.Warning, "The update to ArkNAS "+v.Other.Version+" didn't work", cmp.Or(capital(v.Reason), "It was started, but something didn't run")+". The former version is used again.", "Wait for another version. The server's log of that start says what was wrong", "/tools/update")
	}
	if f := s.Update.New(v.Running.Build); f != nil && v.Found != nil && !(v.Failed && v.Other != nil && v.Other.Build == f.Build) {
		add(fmt.Sprintf("server:update %d", f.Build), notify.Note, "ArkNAS "+f.Version+" is available", "", "Read what is new, and install it when it suits you", "/tools/update")
	}
}

// boxes asks Docker for its containers, as they are reached from the server itself.
func (s *Server) boxes(ctx context.Context) func() []docker.Seen {
	return func() []docker.Seen {
		v, _ := s.Docker.Look(ctx, "127.0.0.1")
		return v.Apps
	}
}

func nameRoutes() []Route {
	r := func(method, path, says string, right Right, in, out any, do func(*Server, http.ResponseWriter, *http.Request, access.Who) (any, error)) Route {
		return Route{rest.Route{Method: method, Path: path, Says: says, In: in, Out: out}, right, do}
	}
	return []Route{
		r("GET", "/logs/settings", "Where the server's log is sent and kept, and the logs of other devices.", Right{Group: "settings"}, nil, journal.View{}, func(s *Server, _ http.ResponseWriter, _ *http.Request, _ access.Who) (any, error) {
			return s.Journal.View(), nil
		}),
		r("PUT", "/logs/settings", "Changes that. What isn't given stays as it was.", Right{Group: "settings", Change: true, Admin: true}, journal.Settings{}, journal.View{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			x := s.Journal.View().Settings
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			if err := s.Journal.Set(x); err != nil {
				return nil, refuse(err)
			}
			return s.Journal.View(), nil
		}),
		r("GET", "/names", "Names such as media.local that lead to programs, and whether each works.", Right{Group: "network"}, nil, names.View{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			return s.Names.View(s.boxes(q.Context())), nil
		}),
		r("PUT", "/names", "Changes these names. The whole list is given.", Right{Group: "network", Change: true, Admin: true}, names.Settings{}, names.View{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x names.Settings
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			if err := s.Names.Set(x); err != nil {
				return nil, refuse(err)
			}
			return s.Names.View(s.boxes(q.Context())), nil
		}),
		r("PUT", "/names/pihole", "Lets this server enter its names in Pi-hole, or ends that. They are removed there when it ends. Only entries that were made from here are ever changed.", Right{Group: "network", Change: true, Admin: true}, names.PiHole{}, names.View{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x names.PiHole
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			if err := s.Names.SetPiHole(q.Context(), x); err != nil {
				return nil, refuse(err)
			}
			return s.Names.View(s.boxes(q.Context())), nil
		}),
		r("DELETE", "/names/pihole", "Forgets Pi-hole, also if it can't be reached any more. What was entered there stays there.", Right{Group: "network", Change: true, Admin: true}, nil, names.View{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			if err := s.Names.ForgetPiHole(); err != nil {
				return nil, refuse(err)
			}
			return s.Names.View(s.boxes(q.Context())), nil
		}),
	}
}
