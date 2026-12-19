// Package terminal keeps command lines open for people's browsers. A connection that breaks,
// as when a phone sleeps, doesn't end what runs: the same person can come back to it.
package terminal

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"sync"
	"time"

	"arrayinspect/internal/rest"
)

// Line is what runs: the server's own shell, or one in a container.
type Line interface {
	io.ReadWriter
	Size(cols, rows int) error
	// Close ends it.
	Close() error
	// Why says what went wrong if it never really ran. It's asked after the end.
	Why() string
}

// Screen shows a line to somebody. The kinds are those below.
type Screen interface {
	Send(kind byte, b []byte) error
	Close() error
}

// What a screen gets.
const (
	Output = iota
	Again  // what was shown before. Nothing in it may be answered
	Ended  // with the reason, or nothing
	Moved  // another screen shows it now
)

const (
	keep  = 256 << 10 // what is remembered of each
	ahead = 512 << 10 // a screen may be this far behind, before the program has to wait
	most  = 24        // at a time
)

// Hub has all of them.
type Hub struct {
	// Grace is how long one goes on that nobody looks at.
	Grace time.Duration

	mu   sync.Mutex
	all  map[string]*Session
	soon int // that are being opened
}

// Session is one line.
type Session struct {
	ID, Title string
	Owner     string // who may see it

	hub  *Hub
	line Line
	may  func() bool // whether its owner is still allowed to have it

	out sync.Mutex // held while something is sent, so that the order is right

	mu     sync.Mutex
	more   *sync.Cond
	old    []byte
	screen Screen
	behind int
	left   time.Time // when the last one stopped looking
	ended  bool
	looked bool // somebody has seen it
}

// ErrMany is for somebody who opens very many.
var ErrMany = rest.Fail(http.StatusConflict, "refused", "too many terminals are open. Close some of them first")

// Grace is how long a terminal goes on without a window that shows it, such as while the
// browser is closed or the computer sleeps. Before 0.3.7 it was 10 minutes.
const Grace = 2 * time.Hour

// Open opens one for somebody. may says whether they're still allowed to have it.
func (h *Hub) Open(title, owner string, open func(id string) (Line, error), may func() bool) (*Session, error) {
	b := make([]byte, 16)
	rand.Read(b)
	s := &Session{ID: hex.EncodeToString(b), Title: title, Owner: owner, hub: h, may: may, left: time.Now()}
	s.more = sync.NewCond(&s.mu)
	h.mu.Lock()
	if len(h.all)+h.soon >= most {
		h.mu.Unlock()
		return nil, ErrMany
	}
	h.soon++
	h.mu.Unlock()
	l, err := open(s.ID)
	h.mu.Lock()
	defer h.mu.Unlock()
	h.soon--
	if err != nil {
		return nil, err
	}
	s.line = l
	if h.all == nil {
		h.all = map[string]*Session{}
	}
	h.all[s.ID] = s
	go s.read()
	return s, nil
}

// Find returns nil if there is none, or if it's somebody else's.
func (h *Hub) Find(id, owner string) *Session {
	h.mu.Lock()
	defer h.mu.Unlock()
	if s := h.all[id]; s != nil && s.Owner == owner {
		return s
	}
	return nil
}

// Some says whether any is open.
func (h *Hub) Some() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.all) > 0
}

// Tidy ends those that nobody came back to, and those whose owner has signed out or lost the
// right. It's called every few seconds.
func (h *Hub) Tidy() {
	h.mu.Lock()
	var l []*Session
	for _, s := range h.all {
		l = append(l, s)
	}
	h.mu.Unlock()
	for _, s := range l {
		s.mu.Lock()
		gone := s.screen == nil && time.Since(s.left) > h.Grace
		s.mu.Unlock()
		if gone || !s.may() {
			s.End()
		}
	}
}

// Watch tidies up until the program ends.
func (h *Hub) Watch() {
	for range time.Tick(15 * time.Second) {
		h.Tidy()
	}
}

// End ends what runs.
func (s *Session) End() { s.line.Close() }

func (s *Session) read() {
	b := make([]byte, 32<<10)
	for {
		n, err := s.line.Read(b)
		if n > 0 {
			s.show(b[:n])
		}
		if err != nil {
			break
		}
	}
	s.line.Close()
	s.out.Lock()
	defer s.out.Unlock()
	s.mu.Lock()
	s.ended = true
	v := s.screen
	s.screen = nil
	early := !s.looked
	s.mu.Unlock()
	if early { // the browser that opened it isn't here yet, and gets to know why it ended
		time.AfterFunc(30*time.Second, s.forget)
		return
	}
	s.forget()
	if v != nil {
		v.Send(Ended, []byte(s.line.Why()))
		v.Close()
	}
}

func (s *Session) forget() {
	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()
	delete(s.hub.all, s.ID)
}

func (s *Session) show(b []byte) {
	// A program that writes faster than the browser can show has to wait, as at a real screen.
	s.mu.Lock()
	stuck := time.AfterFunc(time.Minute, func() { // the browser is gone without a word
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.behind > ahead {
			s.off(s.screen)
		}
	})
	for s.screen != nil && s.behind > ahead {
		s.more.Wait()
	}
	stuck.Stop()
	s.mu.Unlock()

	s.out.Lock()
	defer s.out.Unlock()
	s.mu.Lock()
	s.old = append(s.old, b...)
	if len(s.old) > 2*keep {
		s.old = append([]byte{}, cut(s.old[len(s.old)-keep:])...)
	}
	v := s.screen
	if v != nil {
		s.behind += len(b)
	}
	s.mu.Unlock()
	if v != nil && v.Send(Output, b) != nil {
		s.Leave(v)
	}
}

// cut begins after a line's end, so that no command to the screen is cut in two.
func cut(b []byte) []byte {
	if i := bytes.IndexByte(b, '\n'); i >= 0 && i < len(b)/2 {
		return b[i+1:]
	}
	return b
}

// off is called with mu held.
func (s *Session) off(v Screen, last ...byte) {
	if v == nil || s.screen != v {
		return
	}
	s.screen, s.behind, s.left = nil, 0, time.Now()
	s.more.Broadcast()
	go func() {
		for _, k := range last {
			v.Send(k, nil)
		}
		v.Close()
	}()
}

// Show sends everything to a screen from now on, and first what was there before. Another
// screen that had it loses it.
func (s *Session) Show(v Screen) error {
	s.mu.Lock()
	s.off(s.screen, Moved) // it may be what the output waits for
	s.mu.Unlock()
	s.out.Lock()
	defer s.out.Unlock()
	s.mu.Lock()
	early := s.ended && !s.looked
	s.looked = true
	if s.ended && !early {
		s.mu.Unlock()
		return errors.New("it has ended")
	}
	if early {
		old := s.old
		s.mu.Unlock()
		s.forget()
		err := errors.Join(v.Send(Again, old), v.Send(Ended, []byte(s.line.Why())))
		v.Close()
		return err
	}
	s.off(s.screen, Moved)
	s.screen, s.behind = v, 0
	old := append([]byte{}, s.old...)
	s.mu.Unlock()
	if err := v.Send(Again, old); err != nil {
		s.Leave(v)
		return err
	}
	return nil
}

// Leave means that a screen is gone.
func (s *Session) Leave(v Screen) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.off(v)
}

// Type is what somebody types.
func (s *Session) Type(b []byte) error {
	_, err := s.line.Write(b)
	return err
}

// Seen means that a screen has shown this many bytes more.
func (s *Session) Seen(v Screen, n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.screen == v && n > 0 {
		s.behind = max(0, s.behind-n)
		s.more.Broadcast()
	}
}

// Size tells the program how much fits on the screen.
func (s *Session) Size(cols, rows int) error {
	if cols < 2 || rows < 1 || cols > 1000 || rows > 500 {
		return errors.New("a screen can't have this size")
	}
	return s.line.Size(cols, rows)
}

// Allowed reports whether its owner may still use it.
func (s *Session) Allowed() bool { return s.may() }
