package array

import (
	"errors"
	"time"
)

// Job is long work on a disk that goes on in the background: first writing, then
// reading everything back. It survives restarts.
type Job struct {
	Began  time.Time `json:"began"`
	Ended  time.Time `json:"ended,omitzero"`
	SizeKB uint64    `json:"size_kb"`
	PosKB  uint64    `json:"pos"`
	Check  bool      `json:"check,omitempty"` // everything is written, and now it's read back
	Done   bool      `json:"done,omitempty"`
	Why    string    `json:"why,omitempty"` // why it ended early
}

func (j *Job) going() bool { return j != nil && !j.Done && j.Why == "" }

func (j *Job) percent() int {
	if j.SizeKB == 0 {
		return 0
	}
	n := int(j.PosKB * 50 / j.SizeKB)
	if j.Check {
		n += 50
	}
	return n
}

// errPause ends the work for now. It goes on later from the place it reached.
var errPause = errors.New("it waits")

// background begins or continues a job. find returns it from the notes, or nil. One
// name runs only once. part does the work from a place on, and calls step after
// every part that has safely reached the disk.
func (e *Engine) background(name string, find func(*memo) *Job, part func(fromKB uint64, check bool, step func(uint64) error) error) {
	m, err := e.notes()
	if err != nil {
		return
	}
	j := find(&m)
	e.mu.Lock()
	if e.active[name] || !j.going() {
		e.mu.Unlock()
		return
	}
	if e.active == nil {
		e.active = map[string]bool{}
	}
	e.active[name] = true
	e.mu.Unlock()
	same := func(x *Job) bool { return x.going() && x.Began.Equal(j.Began) }
	save := func(f func(*Job)) error {
		return e.keep(func(m *memo) {
			if x := find(m); same(x) {
				f(x)
			}
		})
	}
	e.jobs.Add(1)
	e.spawn(func() {
		defer e.jobs.Done()
		defer func() { e.mu.Lock(); delete(e.active, name); e.mu.Unlock() }()
		pos, saved, check := j.PosKB, j.PosKB, j.Check
		step := func(done uint64) error {
			pos = done
			m, err := e.notes()
			if err != nil {
				return err
			}
			if !same(find(&m)) {
				return errAsked
			}
			if e.quiet.Load() {
				return errPause
			}
			if pos-saved < j.SizeKB/100 {
				return nil
			}
			saved = pos
			return save(func(x *Job) { x.PosKB = pos })
		}
		var err error
		if !check {
			if err = part(pos, false, step); err == nil {
				pos, saved, check = 0, 0, true
				err = save(func(x *Job) { x.PosKB, x.Check = 0, true })
			}
		}
		if err == nil {
			err = part(pos, true, step)
		}
		switch {
		case errors.Is(err, errPause):
			save(func(x *Job) { x.PosKB = pos })
		case errors.Is(err, errAsked), errors.Is(err, errGone):
		case err != nil:
			save(func(x *Job) { x.PosKB, x.Ended, x.Why = pos, e.Now().UTC(), shorten(err.Error()) })
		default:
			save(func(x *Job) { x.PosKB, x.Ended, x.Done = pos, e.Now().UTC(), true })
		}
	})
}

// hush makes background work on the array's own disks wait, and returns once
// nothing of it runs. The result lets it go on.
func (e *Engine) hush(name string) (goOn func()) {
	e.quiet.Store(true)
	for {
		e.mu.Lock()
		on := e.active[name]
		e.mu.Unlock()
		if !on {
			return func() { e.quiet.Store(false) }
		}
		time.Sleep(5 * time.Millisecond)
	}
}
