package docker

import (
	"context"
	"errors"
	"io"
	"sync"
	"time"
)

var errBusy = errors.New("it's being changed right now. Try again in a moment")

// RunSetup runs a setup step of a program at a command line, in a container like box, which
// belongs to unit: a container's name, or a group's with "stack:" before it. While it runs, the
// unit is set aside as during a backup: nothing here starts, changes or updates it, and the
// others of a group run on, as the step may need them. box starts again afterwards.
func (m *Manager) RunSetup(ctx context.Context, unit, box string, entry, argv []string, user string, cols, rows int, after func(code int, err error)) (*Once, error) {
	for {
		m.mu.Lock()
		if m.making[unit] == 0 && !m.aside[unit] {
			break
		}
		m.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, errBusy
		case <-time.After(time.Second):
		}
	}
	if m.aside == nil {
		m.aside = map[string]bool{}
	}
	if m.asideFor == nil {
		m.asideFor = map[string]string{}
	}
	if m.onces == nil {
		m.onces = map[string]bool{}
	}
	m.aside[unit], m.asideFor[unit], m.onces[box+"-setup"] = true, "its setup runs at a command line", true
	m.mu.Unlock()
	release := func() {
		m.mu.Lock()
		delete(m.aside, unit)
		delete(m.asideFor, unit)
		delete(m.onces, box+"-setup")
		m.mu.Unlock()
		m.Nudge()
	}
	o, err := m.Engine.RunOnce(ctx, box, entry, argv, user, cols, rows, func(code int, err error) {
		c, end := context.WithTimeout(context.Background(), time.Minute)
		defer end()
		if e := m.Engine.Start(c, box); e != nil {
			m.say(box + " doesn't start again after its setup: " + e.Error())
		}
		release()
		if after != nil {
			after(code, err)
		}
	})
	return o, err
}

// leftOnce removes containers of setup steps that nobody runs any more, such as after this
// service started anew while one ran. Their program would otherwise not start.
func (m *Manager) leftOnce(ctx context.Context, bs []Box) {
	for _, b := range bs {
		if b.Labels[SetupOf] == "" {
			continue
		}
		m.mu.Lock()
		mine := m.onces[b.Name()]
		m.mu.Unlock()
		if !mine {
			m.Engine.Remove(ctx, b.ID, true)
		}
	}
}

// asideWhy says why a unit is set aside.
func (m *Manager) asideWhy(unit string) string {
	if w := m.asideFor[unit]; w != "" {
		return w
	}
	return "it's being backed up or restored"
}

// StackUnit is the unit of a group.
func StackUnit(name string) string { return group + name }

// Later is the command line of a setup step that is still being made: the program is stopped
// first, which can take a while, so it is there at once and shows what happens.
type Later struct {
	ready  chan struct{}
	o      *Once
	err    error
	mu     sync.Mutex
	note   []byte // shown before the step
	size   [2]int
	closed bool
}

// StartSetup is RunSetup without waiting for it.
func (m *Manager) StartSetup(unit, box string, entry, argv []string, user string, cols, rows int, after func(code int, err error)) *Later {
	l := &Later{ready: make(chan struct{}), note: []byte("Stopping " + box + " for its setup …\r\n"), size: [2]int{cols, rows}}
	go func() {
		ctx, end := context.WithTimeout(context.Background(), 3*time.Minute)
		defer end()
		o, err := m.RunSetup(ctx, unit, box, entry, argv, user, cols, rows, after)
		l.mu.Lock()
		l.o, l.err = o, err
		close(l.ready)
		closed, size := l.closed, l.size
		l.mu.Unlock()
		if o != nil {
			if closed {
				o.Close()
			} else if size != [2]int{cols, rows} {
				o.Size(size[0], size[1])
			}
		}
	}()
	return l
}

func (l *Later) Read(p []byte) (int, error) {
	l.mu.Lock()
	if len(l.note) > 0 {
		n := copy(p, l.note)
		l.note = l.note[n:]
		l.mu.Unlock()
		return n, nil
	}
	l.mu.Unlock()
	<-l.ready
	if l.o == nil {
		return 0, io.EOF
	}
	return l.o.Read(p)
}

func (l *Later) Write(p []byte) (int, error) {
	<-l.ready
	if l.o == nil {
		return 0, io.ErrClosedPipe
	}
	return l.o.Write(p)
}

func (l *Later) Size(cols, rows int) error {
	l.mu.Lock()
	l.size = [2]int{cols, rows}
	l.mu.Unlock()
	select {
	case <-l.ready:
		if l.o != nil {
			return l.o.Size(cols, rows)
		}
	default:
	}
	return nil
}

func (l *Later) Close() error {
	l.mu.Lock()
	l.closed = true
	var o *Once
	select {
	case <-l.ready:
		o = l.o
	default: // it's closed when it's there
	}
	l.mu.Unlock()
	if o != nil {
		return o.Close()
	}
	return nil
}

func (l *Later) Why() string {
	select {
	case <-l.ready:
	case <-time.After(5 * time.Second):
		return ""
	}
	if l.err != nil {
		return l.err.Error()
	}
	return l.o.Why()
}
