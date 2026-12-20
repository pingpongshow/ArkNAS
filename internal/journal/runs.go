package journal

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"syscall"
	"time"
)

// The log of the last runs is kept in a file of the system folder (before, of the boot stick)
// that has a fixed size, so writing it never changes anything else there, whenever the power
// fails. It has a
// part for each run. In a part are pieces, each with a head that is written after its content.
// When a part is full, its oldest pieces are written over.
const (
	RunsPath = "config/logs.bin"
	runs     = 5
	part     = 4 << 20
	page     = 4096
	piece    = 1 << 20 // of text, before it's packed
)

var magic = []byte("ArkNAS log 1\n")

// Region is the file.
type Region interface {
	io.ReaderAt
	io.WriterAt
	Sync() error
	Size() int64
}

// ErrNoRoom is what old sticks give.
var ErrNoRoom = errors.New("this boot stick was made by an older version and has no place for logs. A newly made one has it")

// Kept is one line.
type Kept struct {
	At    int64  `json:"t"` // in microseconds
	Level int    `json:"l"`
	From  string `json:"f,omitempty"`
	Unit  string `json:"u,omitempty"` // the service that wrote it, or "kernel"
	Text  string `json:"x"`
}

type head struct {
	Run    string `json:"run"`
	Start  int64  `json:"start"` // of the run, in seconds
	Nr     int    `json:"nr"`
	Size   int    `json:"size"`
	Sum    string `json:"sum"`
	Cursor string `json:"cursor"` // of the last line
	First  int64  `json:"first"`
	Last   int64  `json:"last"`
	Lines  int    `json:"lines"`
	at     int
}

// Stored is the log of one run that is on the stick.
type Stored struct {
	Run   string    `json:"run"`
	Start time.Time `json:"start"`
	First time.Time `json:"first"`
	Last  time.Time `json:"last"` // the last line
	Lines int       `json:"lines"`
	Bytes int       `json:"bytes"`
}

// Runs keeps them.
type Runs struct {
	Open   func(write bool) (r Region, done func(), err error)
	State  string // a file in memory that remembers where the next piece goes
	Run    string // the number of this run
	Booted time.Time
	// Lines reads the server's log after a mark. It's replaced in tests.
	Lines func(ctx context.Context, after string, each func([]byte)) error
}

type place struct {
	Run    string `json:"run"`
	Part   int    `json:"part"`
	Next   int    `json:"next"`
	Nr     int    `json:"nr"`
	Cursor string `json:"cursor"`
}

func round(n int) int { return (n + page - 1) / page * page }

// pieces finds what is whole in a part, in the order in which it was written. Only those of
// the newest run count. Others are what is left of one that was there before.
func pieces(b []byte) (out []head) {
	for at := 0; at+page <= len(b); {
		h, ok := headOf(b[at : at+page])
		if end := at + page + h.Size; ok && h.Size > 0 && end <= len(b) {
			if s := sha256.Sum256(b[at+page : end]); hex.EncodeToString(s[:]) == h.Sum {
				h.at = at
				out = append(out, h)
				at = round(end)
				continue
			}
		}
		at += page
	}
	var newest head
	for _, h := range out {
		if h.Start > newest.Start {
			newest = h
		}
	}
	out = slices.DeleteFunc(out, func(h head) bool { return h.Run != newest.Run })
	slices.SortFunc(out, func(a, b head) int { return a.Nr - b.Nr })
	return out
}

func headOf(b []byte) (h head, ok bool) {
	b, ok = bytes.CutPrefix(b, magic)
	if !ok {
		return h, false
	}
	b, _, ok = bytes.Cut(b, []byte("\n"))
	return h, ok && json.Unmarshal(b, &h) == nil && h.Run != ""
}

func content(r io.ReaderAt, i int) ([]byte, error) {
	b := make([]byte, part)
	_, err := r.ReadAt(b, int64(i)*part)
	return b, err
}

// locked lets only one program write at a time.
func (s *Runs) locked() (func(), error) {
	l, err := os.OpenFile(s.State+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(l.Fd()), syscall.LOCK_EX); err != nil {
		l.Close()
		return nil, err
	}
	return func() { l.Close() }, nil
}

// where says where the next piece of this run goes.
func (s *Runs) where(r Region) (p place, err error) {
	if b, err := os.ReadFile(s.State); err == nil && json.Unmarshal(b, &p) == nil && p.Run == s.Run {
		return p, nil
	}
	oldest := int64(-1)
	for i := range runs {
		b, err := content(r, i)
		if err != nil {
			return p, err
		}
		hs := pieces(b)
		if len(hs) == 0 {
			if oldest != 0 {
				p, oldest = place{Run: s.Run, Part: i}, 0
			}
			continue
		}
		l := hs[len(hs)-1]
		if l.Run == s.Run {
			return place{s.Run, i, round(l.at + page + l.Size), l.Nr + 1, l.Cursor}, nil
		}
		if oldest < 0 || l.Start < oldest {
			p, oldest = place{Run: s.Run, Part: i}, l.Start
		}
	}
	return p, nil
}

// Save writes the lines that aren't on the stick yet.
func (s *Runs) Save(ctx context.Context) error {
	free, err := s.locked()
	if err != nil {
		return err
	}
	defer free()
	r, done, err := s.Open(true)
	if err != nil {
		return err
	}
	defer done()
	if r.Size() < runs*part {
		return ErrNoRoom
	}
	p, err := s.where(r)
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	var h head
	var bad error
	flush := func() {
		if h.Lines == 0 || bad != nil {
			return
		}
		h.Run, h.Start, h.Nr = s.Run, s.Booted.Unix(), p.Nr
		if bad = put(r, &p, h, buf.Bytes()); bad == nil {
			p.Cursor = h.Cursor
			if b, err := json.Marshal(p); err == nil {
				os.WriteFile(s.State, b, 0o600)
			}
		}
		buf.Reset()
		h = head{}
	}
	err = s.Lines(ctx, p.Cursor, func(b []byte) {
		e, ok := parse(b)
		if !ok || bad != nil {
			return
		}
		at := e.At.UnixMicro()
		l, _ := json.Marshal(Kept{at, e.Level, e.From, e.unit, e.Text})
		buf.Write(append(l, '\n'))
		if h.Lines++; h.Lines == 1 {
			h.First = at
		}
		if h.Last, h.Cursor = at, e.cursor; buf.Len() >= piece {
			flush()
		}
	})
	flush()
	return errors.Join(err, bad)
}

func put(r Region, p *place, h head, text []byte) error {
	var z bytes.Buffer
	w, _ := gzip.NewWriterLevel(&z, gzip.BestSpeed)
	w.Write(text)
	w.Close()
	h.Size = z.Len()
	s := sha256.Sum256(z.Bytes())
	h.Sum = hex.EncodeToString(s[:])
	if page+round(h.Size) > part {
		return errors.New("a piece of the log is too large")
	}
	if p.Next+page+round(h.Size) > part {
		p.Next = 0
	}
	b := make([]byte, round(h.Size))
	copy(b, z.Bytes())
	base := int64(p.Part)*part + int64(p.Next)
	if _, err := r.WriteAt(b, base+page); err != nil {
		return err
	}
	if err := r.Sync(); err != nil {
		return err
	}
	j, err := json.Marshal(h)
	if err != nil {
		return err
	}
	b = make([]byte, page)
	if copy(b, slices.Concat(magic, j, []byte("\n"))) == page {
		return errors.New("the head of a piece is too long")
	}
	if _, err := r.WriteAt(b, base); err != nil {
		return err
	}
	p.Next, p.Nr = p.Next+page+round(h.Size), p.Nr+1
	return r.Sync()
}

// List says what is on the stick, the newest run first.
func (s *Runs) List() ([]Stored, error) {
	r, done, err := s.Open(false)
	if err != nil {
		return nil, err
	}
	defer done()
	out := []Stored{}
	for i := range runs {
		b, err := content(r, i)
		if err != nil {
			return nil, err
		}
		var x Stored
		for _, h := range pieces(b) {
			if x.Run == "" {
				x = Stored{Run: h.Run, Start: time.Unix(h.Start, 0).UTC(), First: time.UnixMicro(h.First).UTC()}
			}
			x.Last, x.Lines, x.Bytes = time.UnixMicro(h.Last).UTC(), x.Lines+h.Lines, x.Bytes+page+round(h.Size)
		}
		if x.Run != "" {
			out = append(out, x)
		}
	}
	slices.SortFunc(out, func(a, b Stored) int { return b.Start.Compare(a.Start) })
	return out, nil
}

// Read gives the lines of a run, the oldest first. It's nil if there is no log of it.
func (s *Runs) Read(run string) ([]Kept, error) {
	r, done, err := s.Open(false)
	if err != nil {
		return nil, err
	}
	defer done()
	for i := range runs {
		b, err := content(r, i)
		if err != nil {
			return nil, err
		}
		hs := pieces(b)
		if len(hs) == 0 || hs[0].Run != run {
			continue
		}
		out := []Kept{}
		for _, h := range hs {
			z, err := gzip.NewReader(bytes.NewReader(b[h.at+page : h.at+page+h.Size]))
			if err != nil {
				return nil, err
			}
			in := bufio.NewScanner(io.LimitReader(z, 64<<20))
			in.Buffer(nil, 1<<20)
			for in.Scan() {
				var k Kept
				if json.Unmarshal(in.Bytes(), &k) == nil {
					out = append(out, k)
				}
			}
		}
		return out, nil
	}
	return nil, nil
}

// Forget empties the file.
func (s *Runs) Forget() error {
	free, err := s.locked()
	if err != nil {
		return err
	}
	defer free()
	r, done, err := s.Open(true)
	if err != nil {
		return err
	}
	defer done()
	os.Remove(s.State)
	b := make([]byte, 1<<20)
	for at := int64(0); at+int64(len(b)) <= r.Size(); at += int64(len(b)) {
		if _, err := r.WriteAt(b, at); err != nil {
			return err
		}
	}
	return r.Sync()
}

// Now reads this run's lines with systemd's own program.
func Now(ctx context.Context, after string, each func([]byte)) error {
	args := []string{"-b", "-q", "--no-pager", "-o", "json", "--output-fields=MESSAGE,PRIORITY,SYSLOG_IDENTIFIER,_COMM,_SYSTEMD_UNIT,_TRANSPORT"}
	if after != "" {
		args = append(args, "--after-cursor="+after)
	}
	c := exec.CommandContext(ctx, "journalctl", args...)
	p, err := c.StdoutPipe()
	if err != nil {
		return err
	}
	if err := c.Start(); err != nil {
		return err
	}
	r := bufio.NewReaderSize(p, 64<<10)
	for {
		b, err := r.ReadBytes('\n')
		if len(b) > 1 {
			each(b)
		}
		if err != nil {
			break
		}
	}
	c.Wait() // it also says 1 if there is nothing new
	return nil
}

// trying is how long the log is written to the stick all the time. Whoever looks for the
// reason of a crash shouldn't have to remember to end it.
const trying = 7 * 24 * time.Hour

// live writes the log to the stick in short steps, so that the last lines before a crash are
// there.
func (m *Manager) live(ctx context.Context, until time.Time) {
	for pause(ctx, 5*time.Second) && time.Now().Before(until) {
		err := m.Runs.Save(ctx)
		if ctx.Err() != nil {
			return
		}
		m.mu.Lock()
		if m.view.StickWhy = ""; err != nil {
			m.view.StickWhy = err.Error()
		}
		m.mu.Unlock()
	}
}

// Shut is for the end of a run. It keeps the whole log if that's wanted.
func (m *Manager) Shut(ctx context.Context) error {
	if !m.s.Runs && !m.s.writes(time.Now()) {
		return nil
	}
	return m.Runs.Save(ctx)
}

// Test sends a line with these settings, so that people can look whether it arrives.
func (m *Manager) Test(ctx context.Context, s Settings) error {
	if s.Send == "" {
		return errors.New("choose first how it's sent")
	}
	if err := s.Valid(); err != nil {
		return err
	}
	e := Entry{At: time.Now(), Level: 5, Facility: 3, From: "arknas", Text: "This is a test of the log. It was sent because somebody pressed a button on the server's pages."}
	c, err := dial(ctx, s)
	if err != nil {
		return err
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	l := e.Wire(m.Server())
	if s.Send == "tcp" {
		l += "\n"
	}
	if _, err := c.Write([]byte(l)); err != nil {
		return err
	}
	if s.Send == "udp" { // a computer without such a service often says so at once
		c.SetReadDeadline(time.Now().Add(700 * time.Millisecond))
		if _, err := c.Read(make([]byte, 1)); errors.Is(err, syscall.ECONNREFUSED) {
			return fmt.Errorf("the other computer is there, but nothing listens at its port %s", strconv.Itoa(s.Port))
		}
	}
	return nil
}
