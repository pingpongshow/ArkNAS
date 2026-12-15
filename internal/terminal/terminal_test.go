package terminal

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

type line struct {
	*io.PipeReader
	w    *io.PipeWriter
	once sync.Once
	gone chan bool
}

func fresh() *line { r, w := io.Pipe(); return &line{PipeReader: r, w: w, gone: make(chan bool)} }

func (l *line) Write(b []byte) (int, error) { return len(b), nil }
func (l *line) Size(int, int) error         { return nil }
func (l *line) Close() error                { l.once.Do(func() { l.w.Close(); close(l.gone) }); return nil }
func (l *line) Why() string                 { return "done" }

type screen struct {
	mu   sync.Mutex
	got  map[byte]string
	fail bool
	end  bool
}

func (s *screen) Send(k byte, b []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail {
		return errors.New("gone")
	}
	if s.got == nil {
		s.got = map[byte]string{}
	}
	s.got[k] += "|" + string(b)
	return nil
}
func (s *screen) Close() error { s.mu.Lock(); defer s.mu.Unlock(); s.end = true; return nil }
func (s *screen) has(k byte) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.got[k]
}

func until(t *testing.T, what string, f func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !f(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal(what)
		}
	}
}

func TestSession(t *testing.T) {
	h, l, yes := &Hub{Grace: time.Hour}, fresh(), true
	s, err := h.Open("box", "anna", func(string) (Line, error) { return l, nil }, func() bool { return yes })
	if err != nil {
		t.Fatal(err)
	}
	if h.Find(s.ID, "bert") != nil || h.Find(s.ID, "anna") != s {
		t.Error("whose it is")
	}
	l.w.Write([]byte("before "))
	until(t, "what was before", func() bool { s.mu.Lock(); defer s.mu.Unlock(); return len(s.old) == 7 })
	a, b := &screen{}, &screen{}
	s.Show(a)
	l.w.Write([]byte("now"))
	until(t, "output", func() bool { return a.has(Again)+a.has(Output) == "|before |now" })
	s.Show(b) // another window takes it over
	until(t, "moved", func() bool { return a.has(Moved) == "|" && a.end && b.has(Again) == "|before now" })
	s.Leave(a) // means nothing any more
	l.w.Write([]byte("!"))
	until(t, "the new one", func() bool { return b.has(Output) == "|!" })
	h.Tidy()
	if h.Find(s.ID, "anna") == nil {
		t.Error("ended while somebody looks")
	}
	yes = false
	h.Tidy()
	<-l.gone
	until(t, "the end", func() bool { return b.has(Ended) == "|done" && h.Find(s.ID, "anna") == nil })
	if s.Show(a) == nil {
		t.Error("it has ended")
	}
}

// A program that writes very much waits for the browser, and goes on without one.
func TestSlow(t *testing.T) {
	h, l := &Hub{}, fresh()
	s, _ := h.Open("", "", func(string) (Line, error) { return l, nil }, func() bool { return true })
	a := &screen{}
	s.Show(a)
	var mu sync.Mutex
	n, piece := 0, bytes.Repeat([]byte("a line of text\n"), 1000)
	go func() {
		for range 200 {
			l.w.Write(piece)
			mu.Lock()
			n++
			mu.Unlock()
		}
		l.w.Close()
	}()
	count := func() int { mu.Lock(); defer mu.Unlock(); return n }
	until(t, "a start", func() bool { return count()*len(piece) > ahead/2 })
	time.Sleep(50 * time.Millisecond)
	if x := count() * len(piece); x > ahead+4*len(piece) {
		t.Errorf("%d bytes are waiting", x)
	}
	k := count()
	s.Seen(a, ahead)
	until(t, "more", func() bool { return count() > k })
	s.Leave(a)
	until(t, "all", func() bool { return count() == 200 })
	until(t, "its end", func() bool { s.mu.Lock(); defer s.mu.Unlock(); return s.ended })
	if len(s.old) > 2*keep || !strings.HasPrefix(string(s.old), "a line") {
		t.Errorf("%d bytes are kept", len(s.old))
	}
	// Nobody came back.
	z := fresh()
	h.Open("", "", func(string) (Line, error) { return z, nil }, func() bool { return true })
	time.Sleep(time.Millisecond)
	h.Tidy()
	<-z.gone
	for range most {
		h.Open("", "", func(string) (Line, error) { return fresh(), nil }, func() bool { return true })
	}
	if _, err := h.Open("", "", func(string) (Line, error) { return fresh(), nil }, nil); err != ErrMany {
		t.Error(err)
	}
}

// What ends before the browser is there still says why, once.
func TestEarlyEnd(t *testing.T) {
	h, l := &Hub{Grace: time.Minute}, fresh()
	s, err := h.Open("x", "anna", func(string) (Line, error) { return l, nil }, func() bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	l.Close()
	for i := 0; i < 200; i++ {
		s.mu.Lock()
		e := s.ended
		s.mu.Unlock()
		if e {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	v := &screen{}
	if f := h.Find(s.ID, "anna"); f == nil || f.Show(v) != nil || v.has(Ended) != "|done" || !v.end {
		t.Error(f, v)
	}
	if h.Find(s.ID, "anna") != nil || h.Some() {
		t.Error("it's still there")
	}
}
