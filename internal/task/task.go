// Package task carries out what takes a while, such as loading a program. Each task can be
// done again from the beginning at any time, so if the service is restarted in the middle
// of one, it simply begins again.
package task

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"sync"
	"time"
)

// State of a task.
type State string

const (
	Waiting   State = "waiting"
	Running   State = "running"
	Done      State = "done"
	Failed    State = "failed"
	Cancelled State = "cancelled"
)

// Task is one of them.
type Task struct {
	ID    string          `json:"id"`
	Kind  string          `json:"kind"`  // what is done, such as "docker app"
	About string          `json:"about"` // with what. Two about the same never run at once
	Args  json.RawMessage `json:"args,omitempty"`
	By    string          `json:"by,omitempty"`
	State State           `json:"state"`
	Text  string          `json:"text,omitempty"` // what is being done now
	Bytes int64           `json:"done_bytes,omitempty"`
	Of    int64           `json:"total_bytes,omitempty"`
	Error string          `json:"error,omitempty"`
	Began time.Time       `json:"began"`
	Ended time.Time       `json:"ended,omitzero"`
	Tries int             `json:"tries,omitempty"` // how often a restart interrupted it

	end context.CancelCauseFunc
}

// Step reports how far a task is.
type Step func(text string, done, total int64)

// Work does one kind of task.
type Work func(ctx context.Context, t Task, step Step) error

// Runner does them, a few at the same time.
type Runner struct {
	File string // in memory: after a restart of the whole server nothing goes on
	Most int    // at the same time
	Now  func() time.Time

	mu    sync.Mutex
	kinds map[string]Work
	all   []*Task
	last  int
	ctx   context.Context
	runs  sync.WaitGroup
}

const kept = 60

var (
	errCancel = errors.New("it was cancelled")
)

// Handle says who does a kind of task.
func (r *Runner) Handle(kind string, w Work) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.kinds == nil {
		r.kinds = map[string]Work{}
	}
	r.kinds[kind] = w
}

// Start goes on with what was interrupted. It ends when ctx does.
func (r *Runner) Start(ctx context.Context) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ctx = ctx
	if r.Most == 0 {
		r.Most = 3
	}
	if b, err := os.ReadFile(r.File); err == nil {
		var old []*Task
		if json.Unmarshal(b, &old) == nil {
			r.all = append(old, r.all...)
		}
	}
	for _, t := range r.all {
		if n, _ := strconv.Atoi(t.ID); n > r.last {
			r.last = n
		}
		if t.State == Running {
			t.State, t.Text = Waiting, ""
			if t.Tries++; t.Tries > 3 { // perhaps the task itself ends the service
				t.State, t.Error, t.Ended = Failed, "it was interrupted several times", r.now()
			}
		}
	}
	r.next()
}

// Wait returns when all that still run have ended, after ctx of Start has.
func (r *Runner) Wait() { r.runs.Wait() }

func (r *Runner) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

// keep saves the list. Nothing depends on it but what goes on after a restart.
func (r *Runner) keep() {
	if n := len(r.all) - kept; n > 0 {
		r.all = slices.DeleteFunc(r.all, func(t *Task) bool {
			old := n > 0 && !t.Ended.IsZero()
			if old {
				n--
			}
			return old
		})
	}
	if b, err := json.Marshal(r.all); err == nil && r.File != "" {
		if os.WriteFile(r.File+".new", b, 0o600) == nil {
			os.Rename(r.File+".new", r.File)
		}
	}
}

// Add puts a task at the end. If the same one waits already, that's enough.
func (r *Runner) Add(kind, about, by string, args any) (Task, error) {
	b, err := json.Marshal(args)
	if err != nil {
		return Task{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.kinds[kind] == nil {
		return Task{}, fmt.Errorf("nobody does %q", kind)
	}
	for _, t := range r.all {
		if t.State == Waiting && t.Kind == kind && t.About == about && string(t.Args) == string(b) {
			return *t, nil
		}
	}
	r.last++
	t := &Task{ID: strconv.Itoa(r.last), Kind: kind, About: about, By: by, Args: b, State: Waiting, Began: r.now()}
	r.all = append(r.all, t)
	r.next()
	return *t, nil
}

// next starts what can be started.
func (r *Runner) next() {
	defer r.keep()
	if r.ctx == nil || r.ctx.Err() != nil {
		return
	}
	busy, n := map[string]bool{}, 0
	for _, t := range r.all {
		if t.State == Running {
			busy[t.About] = true
			n++
		}
	}
	for _, t := range r.all {
		if t.State != Waiting || busy[t.About] {
			if t.State == Waiting {
				busy[t.About] = true // they keep their order
			}
			continue
		}
		if n >= r.Most {
			return
		}
		n++
		busy[t.About] = true
		t.State = Running
		ctx, end := context.WithCancelCause(r.ctx)
		t.end = end
		r.runs.Add(1)
		go r.run(ctx, t, *t, r.kinds[t.Kind])
	}
}

func (r *Runner) run(ctx context.Context, t *Task, seen Task, w Work) {
	defer r.runs.Done()
	err := fmt.Errorf("nobody does %q any more", seen.Kind)
	if w != nil {
		err = w(ctx, seen, func(text string, done, total int64) {
			r.mu.Lock()
			defer r.mu.Unlock()
			t.Text, t.Bytes, t.Of = text, done, total
		})
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	t.end(nil)
	t.end = nil
	if r.ctx.Err() != nil && err != nil {
		return // it stays "running" in the list, and begins again
	}
	t.State, t.Ended, t.Text, t.Bytes, t.Of = Done, r.now(), "", 0, 0
	if err != nil {
		t.State, t.Error = Failed, err.Error()
		if context.Cause(ctx) == errCancel {
			t.State, t.Error = Cancelled, ""
		}
	}
	r.next()
}

// List returns the newest last, without what they were asked to do, which may be secret.
func (r *Runner) List() []Task {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Task, 0, len(r.all))
	for _, t := range r.all {
		x := *t
		x.Args, x.end = nil, nil
		out = append(out, x)
	}
	return out
}

// Get finds one.
func (r *Runner) Get(id string) (Task, bool) {
	l := r.List()
	i := slices.IndexFunc(l, func(t Task) bool { return t.ID == id })
	if i < 0 {
		return Task{}, false
	}
	return l[i], true
}

// Cancel ends one that waits or runs.
func (r *Runner) Cancel(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, t := range r.all {
		if t.ID != id {
			continue
		}
		switch t.State {
		case Waiting:
			t.State, t.Ended = Cancelled, r.now()
			r.keep()
		case Running:
			t.end(errCancel)
		default:
			return errors.New("it has ended already")
		}
		return nil
	}
	return errors.New("there is no such task")
}

// Busy reports whether something about a thing waits or runs.
func (r *Runner) Busy(about string) (Task, bool) {
	for _, t := range r.List() {
		if t.About == about && (t.State == Waiting || t.State == Running) {
			return t, true
		}
	}
	return Task{}, false
}
