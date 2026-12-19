package manage

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"arrayinspect/internal/access"
	"arrayinspect/internal/api"
	"arrayinspect/internal/array"
	"arrayinspect/internal/notify"
	"arrayinspect/internal/rest"
	"arrayinspect/internal/spare"
	"arrayinspect/internal/update"
)

// StartDrive is the drive from which the server was started, and the making of another one.
type StartDrive struct {
	Device string `json:"device"`
	Inside bool   `json:"inside"` // an internal drive, and no stick
	Bytes  int64  `json:"bytes"`
	Copied bool   `json:"copied"` // another one was made since the start
	UEFI   bool   `json:"uefi"`   // the computer has a list of drives that can be changed from here
	Name   string `json:"name,omitempty"`
	Moved  bool   `json:"moved,omitempty"` // it's the first start from a new drive

	Spare *spare.State `json:"spare,omitempty"` // the drive that stays the same as this one

	Work *StartWork `json:"work,omitempty"` // the last one since the start
}

// StartWork is the writing of a drive.
type StartWork struct {
	Drive   string    `json:"drive"`
	Percent int       `json:"percent"`
	Ended   time.Time `json:"ended,omitzero"`
	Error   string    `json:"error,omitempty"`
	Spare   bool      `json:"spare,omitempty"` // it becomes the spare
	Note    string    `json:"note,omitempty"`
}

// StartPlace is a drive that can take the system.
type StartPlace struct {
	Serial string   `json:"serial"`
	Model  string   `json:"model"`
	Device string   `json:"device"`
	Bytes  int64    `json:"bytes"`
	Holds  []string `json:"holds"`           // what would be lost
	Other  string   `json:"other,omitempty"` // another system starts from it; it's erased first
}

// StartAsk begins it.
type StartAsk struct {
	Drive string `json:"drive"` // a serial number
	Erase string `json:"erase"` // the same once more, because everything on it is lost
	First bool   `json:"first"` // the computer starts from it from now on
	Spare bool   `json:"spare"` // it stays the same as the present one, for when that one fails
}

// Starter does the work. Call runs arknas-system, and gives its lines to say.
type Starter struct {
	Call func(ctx context.Context, say func(string), args ...string) error
	Log  func(string)

	mu   sync.Mutex
	work *StartWork
	seen *StartDrive
	sync time.Time  // when the spare was compared the last time
	told StartDrive // for notices, which ask often
	at   time.Time

	listed   []spare.Listed // the drives with ArkNAS, for a minute
	listedAt time.Time
}

// list gives the drives with ArkNAS on them. They're read at most once a minute, and not
// while one is written.
func (s *Starter) list(ctx context.Context) ([]spare.Listed, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.work != nil && s.work.Ended.IsZero() || time.Since(s.listedAt) < time.Minute && s.listed != nil {
		if s.listed == nil {
			return []spare.Listed{}, nil
		}
		return s.listed, nil
	}
	var b strings.Builder
	if err := s.Call(ctx, func(l string) { b.WriteString(l) }, "start", "list"); err != nil {
		return nil, err
	}
	var v []spare.Listed
	if err := json.Unmarshal([]byte(b.String()), &v); err != nil {
		return nil, err
	}
	s.listed, s.listedAt = v, time.Now()
	return v, nil
}

// SyncNow makes the spare the same as the boot drive now. It returns at once.
func (s *Starter) SyncNow() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.work != nil && s.work.Ended.IsZero() {
		return errors.New("a drive is being written")
	}
	s.sync, s.seen, s.listed = time.Now(), nil, nil
	go func() {
		ctx, stop := context.WithTimeout(context.Background(), 50*time.Minute)
		defer stop()
		if err := s.Call(ctx, func(string) {}, "start", "sync"); err != nil {
			s.Log("the spare start drive can't be compared: " + err.Error())
		}
		s.mu.Lock()
		s.seen, s.listed, s.at = nil, nil, time.Time{}
		s.mu.Unlock()
	}()
	return nil
}

// Streamed is for Starter.Call: a program whose lines are read while it runs.
func Streamed(start func(ctx context.Context, out, bad io.Writer, args ...string) error) func(context.Context, func(string), ...string) error {
	return func(ctx context.Context, say func(string), args ...string) error {
		r, w := io.Pipe()
		var bad bytes.Buffer
		var err error
		go func() {
			err = start(ctx, w, &bad, args...)
			w.Close()
		}()
		s := bufio.NewScanner(r)
		for s.Scan() {
			say(s.Text())
		}
		io.Copy(io.Discard, r)
		return update.Said(bad.Bytes(), err)
	}
}

func (s *Starter) look(ctx context.Context) (StartDrive, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.work == nil || s.work.Ended.IsZero() == false || s.seen == nil { // while it's written, nothing is asked
		var b strings.Builder
		if err := s.Call(ctx, func(l string) { b.WriteString(l) }, "start", "status"); err != nil {
			return StartDrive{}, err
		}
		var v StartDrive
		if err := json.Unmarshal([]byte(b.String()), &v); err != nil {
			return v, err
		}
		s.seen = &v
	}
	v := *s.seen
	if s.work != nil {
		w := *s.work
		v.Work = &w
	}
	return v, nil
}

// Same makes the spare the same as the boot drive, once an hour. It returns at once.
func (s *Starter) Same(ctx context.Context, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.work != nil && s.work.Ended.IsZero() {
		return
	}
	if s.sync.IsZero() { // two minutes after the start, when other things are quiet again
		s.sync = now.Add(2*time.Minute - time.Hour)
	}
	if now.Sub(s.sync) < time.Hour {
		return
	}
	s.sync = now
	go func() {
		ctx, stop := context.WithTimeout(ctx, 50*time.Minute)
		defer stop()
		if err := s.Call(ctx, func(string) {}, "start", "sync"); err != nil {
			s.Log("the spare start drive can't be compared: " + err.Error())
		}
	}()
}

// alone ends the pair of boot drive and spare.
func (s *Starter) alone(ctx context.Context, how string) error {
	s.mu.Lock()
	busy := s.work != nil && s.work.Ended.IsZero()
	s.mu.Unlock()
	if busy {
		return errors.New("a drive is being written")
	}
	defer func() { s.mu.Lock(); s.listed = nil; s.mu.Unlock() }()
	return s.Call(ctx, func(string) {}, "start", how)
}

// recent is at most five minutes old.
func (s *Starter) recent(ctx context.Context) (StartDrive, error) {
	s.mu.Lock()
	v, at := s.told, s.at
	s.mu.Unlock()
	if time.Since(at) < 5*time.Minute {
		return v, nil
	}
	v, err := s.look(ctx)
	if err == nil {
		s.mu.Lock()
		s.told, s.at = v, time.Now()
		s.mu.Unlock()
	}
	return v, err
}

// startFacts are notices about the spare.
func startFacts(v StartDrive, now time.Time, add func(key string, l notify.Level, title, text, do, page string)) {
	s := v.Spare
	if s == nil {
		return
	}
	switch {
	case s.Takes:
		add("server:start spare", notify.Warning, "The server runs from the spare boot drive", "The computer didn't start from "+s.Name+".", "Look whether that drive is still there. Then either replace it, or let the spare be the boot drive from now on", "/tools/drive")
	case s.State == "newer":
		add("server:start older", notify.Warning, "The server started with older settings", "It ran from the spare boot drive before, and that one has newer settings.", "Restart the server, so that they're used", "/tools/drive")
	case s.State == "failed":
		add("server:start failed", notify.Warning, "The spare boot drive can't be kept the same", s.Name+": "+s.Why, "Replace it if this stays", "/tools/drive")
	case !s.Seen.IsZero() && now.Sub(s.Seen) > 30*24*time.Hour:
		add("server:start absent", notify.Warning, "The spare boot drive wasn't there for a month", "It has old settings and perhaps an old version: "+s.Name+".", "Plug it in, so that it gets the present ones", "/tools/drive")
	}
}

func (s *Starter) begin(d StartPlace, how string, by string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.work != nil && s.work.Ended.IsZero() {
		return errors.New("a drive is being written already")
	}
	w := &StartWork{Drive: strings.TrimSpace(d.Model + " " + d.Serial), Spare: how == "spare"}
	s.work = w
	s.Log("making " + w.Drive + " a drive to start from, for " + by)
	go func() {
		ctx, stop := context.WithTimeout(context.Background(), 3*time.Hour)
		defer stop()
		err := s.Call(ctx, func(l string) {
			var x StartWork
			if json.Unmarshal([]byte(l), &x) != nil {
				return
			}
			s.mu.Lock()
			w.Percent = max(w.Percent, x.Percent)
			if x.Note != "" {
				w.Note = x.Note
			}
			s.mu.Unlock()
		}, "start", "copy", d.Device, how)
		s.mu.Lock()
		defer s.mu.Unlock()
		s.listed = nil
		if w.Ended = time.Now(); err != nil {
			w.Error = err.Error()
			s.Log("that didn't work: " + w.Error)
		} else {
			w.Percent = 100
		}
	}()
	return nil
}

// places are the drives that belong to nothing. A drive that was made to start from before
// can be made anew, except the one that is used now.
func (s *Server) places(ctx context.Context, now string) ([]StartPlace, error) {
	var ds []api.Disk
	if err := api.Dial(s.Storage).Do("GET", "/disks", nil, &ds); err != nil {
		return nil, err
	}
	out := []StartPlace{}
	for _, d := range ds {
		if len(d.Refuse) > 0 && !onlyOther(d) || d.Device == now || d.Serial == "" {
			continue
		}
		out = append(out, StartPlace{d.Serial, d.Model, d.Device, d.Bytes, append([]string{}, d.Holds...), d.Other})
	}
	// The storage daemon leaves out those with ArkNAS on them.
	var b strings.Builder
	var more []StartPlace
	if err := s.Starter.Call(ctx, func(l string) { b.WriteString(l) }, "start", "others"); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(b.String()), &more); err != nil {
		return nil, err
	}
	return append(out, more...), nil
}

// onlyOther reports whether all that keeps a drive from being used is that another system
// starts from it. Such a drive is offered, and erased once its serial number is repeated.
func onlyOther(d api.Disk) bool {
	return d.Other != "" && !slices.ContainsFunc(d.Refuse, func(r string) bool { return r != array.OtherStick && r != array.OtherBoots })
}

func startRoutes() []Route {
	r := func(method, path, says string, right Right, in, out any, do func(*Server, *http.Request, access.Who) (any, error)) Route {
		return Route{rest.Route{Method: method, Path: path, Says: says, In: in, Out: out}, right, func(s *Server, _ http.ResponseWriter, q *http.Request, w access.Who) (any, error) {
			v, err := do(s, q, w)
			if _, ok := err.(*rest.Failure); err != nil && !ok {
				err = refuse(err)
			}
			return v, err
		}}
	}
	look := func(s *Server, q *http.Request) (any, error) { return s.Starter.look(q.Context()) }
	return []Route{
		r("GET", "/system/start", "The drive from which the server was started.", Right{Group: "system", Person: true, Admin: true}, nil, StartDrive{}, func(s *Server, q *http.Request, _ access.Who) (any, error) { return look(s, q) }),
		r("GET", "/system/start/drives", "The drives that could take the system. It reads them, so sleeping ones wake up.", Right{Group: "system", Person: true, Admin: true}, nil, []StartPlace{}, func(s *Server, q *http.Request, _ access.Who) (any, error) {
			v, err := s.Starter.look(q.Context())
			if err != nil {
				return nil, err
			}
			return s.places(q.Context(), v.Device)
		}),
		r("POST", "/system/start/copy", "Copies the system and all settings to another drive, so that the server can start from it. Everything on that drive is lost. The present one stays as it is.", commander, StartAsk{}, StartDrive{}, func(s *Server, q *http.Request, w access.Who) (any, error) {
			var x StartAsk
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			if err := s.trying("Writing the system to another drive"); err != nil {
				return nil, err
			}
			if x.Drive == "" || x.Erase != x.Drive {
				return nil, rest.Invalid("repeat the serial number in \"erase\", because everything on the drive is lost")
			}
			v, err := s.Starter.look(q.Context())
			if err != nil {
				return nil, err
			}
			ps, err := s.places(q.Context(), v.Device)
			if err != nil {
				return nil, err
			}
			i := slices.IndexFunc(ps, func(p StartPlace) bool { return p.Serial == x.Drive })
			if i < 0 {
				return nil, errors.New("this drive isn't there, or something uses it")
			}
			how := "later"
			if x.Spare {
				how = "spare"
			} else if x.First {
				how = "first"
			}
			if ps[i].Other != "" { // the storage daemon looks once more whether nothing uses it
				if err := api.Dial(s.Storage).Do("POST", "/disks/"+url.PathEscape(ps[i].Serial)+"/erase", api.Erase{Erase: x.Erase}, nil); err != nil {
					return nil, err
				}
				s.Starter.Log(w.Name + " erased " + ps[i].Other + " " + ps[i].Serial + ", to make it a drive to start from")
			}
			if err := s.Starter.begin(ps[i], how, w.Name); err != nil {
				return nil, err
			}
			return look(s, q)
		}),
		r("GET", "/system/start/list", "Every drive with ArkNAS on it: the one the server runs from, the spare and others, with the versions on them. Nothing is written, and no hard disk wakes up.", Right{Group: "system", Person: true, Admin: true}, nil, []spare.Listed{}, func(s *Server, q *http.Request, _ access.Who) (any, error) {
			return s.Starter.list(q.Context())
		}),
		r("POST", "/system/start/spare/sync", "Makes the spare the same as the boot drive now, instead of within the hour.", commander, nil, StartDrive{}, func(s *Server, q *http.Request, _ access.Who) (any, error) {
			if err := s.Starter.SyncNow(); err != nil {
				return nil, err
			}
			return look(s, q)
		}),
		r("DELETE", "/system/start/spare", "The spare isn't kept the same any more. What is on it stays.", commander, nil, StartDrive{}, func(s *Server, q *http.Request, w access.Who) (any, error) {
			if err := s.Starter.alone(q.Context(), "alone"); err != nil {
				return nil, err
			}
			return look(s, q)
		}),
		r("POST", "/system/start/spare/stay", "The spare, from which the server runs, is the boot drive from now on.", commander, nil, StartDrive{}, func(s *Server, q *http.Request, w access.Who) (any, error) {
			if err := s.Starter.alone(q.Context(), "stay"); err != nil {
				return nil, err
			}
			return look(s, q)
		}),
	}
}
