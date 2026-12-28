package journal

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// flash is a place on a stick that loses power after some writes.
type flash struct {
	b    []byte
	left int // writes until then. Below 0 it never fails
}

func (f *flash) ReadAt(p []byte, at int64) (int, error) { return copy(p, f.b[at:]), nil }
func (f *flash) WriteAt(p []byte, at int64) (int, error) {
	if f.left == 0 {
		n := len(p) / 512 / 2 * 512 // only half of it arrives
		copy(f.b[at:], p[:n])
		return 0, errors.New("no power")
	}
	f.left--
	return copy(f.b[at:], p), nil
}
func (f *flash) Sync() error { return nil }
func (f *flash) Size() int64 { return int64(len(f.b)) }

// log is a server's log with numbered lines.
type log struct{ n, wide int }

func (l *log) read(_ context.Context, after string, each func([]byte)) error {
	from := 0
	fmt.Sscanf(after, "c%d", &from)
	r := rand.New(rand.NewSource(1))
	for i := from + 1; i <= l.n; i++ {
		noise := make([]byte, l.wide)
		r.Read(noise)
		each(fmt.Appendf(nil, `{"__CURSOR":"c%d","__REALTIME_TIMESTAMP":"%d","MESSAGE":"line %d %x","PRIORITY":"4","_COMM":"prog","_SYSTEMD_UNIT":"x.service"}`, i, 1_800_000_000_000_000+i, i, noise))
	}
	return nil
}

func keeper(t *testing.T, f *flash, run string, at int64, l *log) *Runs {
	return &Runs{Open: func(bool) (Region, func(), error) { return f, func() {}, nil }, State: filepath.Join(t.TempDir(), "s"), Run: run, Booted: time.Unix(at, 0), Lines: l.read}
}

func TestRuns(t *testing.T) {
	ctx, f := context.Background(), &flash{b: make([]byte, runs*part), left: -1}
	for i := range 7 {
		l := &log{n: 10 + i}
		s := keeper(t, f, fmt.Sprint("run", i), int64(1000+i), l)
		if err := s.Save(ctx); err != nil {
			t.Fatal(err)
		}
		l.n += 5 // more lines come, and are added
		if i == 3 {
			os.Remove(s.State) // the place is found again without it
		}
		if err := errors.Join(s.Save(ctx), s.Save(ctx)); err != nil {
			t.Fatal(err)
		}
	}
	s := keeper(t, f, "x", 1, &log{})
	all, err := s.List()
	if err != nil || len(all) != 5 || all[0].Run != "run6" || all[4].Run != "run2" || all[0].Lines != 21 {
		t.Fatalf("%v %+v", err, all)
	}
	k, err := s.Read("run3")
	if err != nil || len(k) != 18 || !strings.HasPrefix(k[0].Text, "line 1") || !strings.HasPrefix(k[17].Text, "line 18") || k[0].Unit != "x.service" || k[0].Level != 4 {
		t.Errorf("%v %+v", err, k)
	}
	if k, err := s.Read("run0"); k != nil || err != nil {
		t.Error("the oldest should be gone", err)
	}
	if err := s.Forget(); err != nil {
		t.Fatal(err)
	}
	if all, _ := s.List(); len(all) != 0 {
		t.Error(all)
	}
}

// A long log goes round in its part. The newest lines are always there.
// How many fit depends on how well Go packs these random letters; real logs pack far better.
func TestLongRun(t *testing.T) {
	ctx, f, l := context.Background(), &flash{b: make([]byte, runs*part), left: -1}, &log{n: 3, wide: 100}
	old := keeper(t, f, "old", 10, l)
	old.Save(ctx)
	l.n, l.wide = 12000, 1000
	s := keeper(t, f, "long", 20, l)
	for range 3 {
		if err := s.Save(ctx); err != nil {
			t.Fatal(err)
		}
		l.n += 4000
	}
	k, err := s.Read("long")
	if err != nil || len(k) < 2000 || !strings.HasPrefix(k[len(k)-1].Text, "line 20000 ") {
		t.Fatal(err, len(k))
	}
	for i := 1; i < len(k); i++ {
		if k[i].At != k[i-1].At+1 {
			t.Fatalf("a line is missing after %d", i)
		}
	}
	if k, _ := s.Read("old"); len(k) != 3 {
		t.Error("another run was touched")
	}
}

// Whenever the power fails, what was written before can be read.
func TestRunsPowerCut(t *testing.T) {
	ctx := context.Background()
	for cut := range 12 {
		f, l := &flash{b: make([]byte, runs*part), left: -1}, &log{n: 5}
		keeper(t, f, "before", 10, l).Save(ctx)
		f.left = cut
		s := keeper(t, f, "now", 20, l)
		saved := 0
		for range 5 {
			if s.Save(ctx) != nil {
				break
			}
			saved = l.n
			l.n += 3
		}
		k, err := s.Read("now")
		if err != nil || len(k) < saved || len(k) > l.n {
			t.Errorf("after %d writes: %v, %d lines, not %d", cut, err, len(k), saved)
		}
		if k, _ := s.Read("before"); len(k) != 5 {
			t.Errorf("after %d writes the run before is gone", cut)
		}
		// The next run gets a place of its own.
		f.left = -1
		n := keeper(t, f, "next", 30, l)
		if err := n.Save(ctx); err != nil {
			t.Fatal(err)
		}
		if k, _ := n.Read("next"); len(k) != l.n {
			t.Errorf("after %d writes the next run isn't whole", cut)
		}
	}
}

func TestOnStick(t *testing.T) {
	f, d := &flash{b: make([]byte, runs*part), left: -1}, t.TempDir()
	m := &Manager{File: d + "/log.toml", Runs: keeper(t, f, "a", 5, &log{n: 3})}
	if err := m.Load(); err != nil || !m.View().Settings.Runs {
		t.Fatal("it's on at first", err)
	}
	s := m.View().Settings
	s.OnStick, s.Until = true, time.Now().Add(1000*time.Hour) // nobody can choose the day
	if err := m.Set(s); err != nil {
		t.Fatal(err)
	}
	if v := m.View(); !v.OnStick || time.Until(v.Until) > trying {
		t.Errorf("%+v", v)
	}
	m.s.Until = time.Now().Add(-time.Minute)
	if v := m.View(); v.OnStick || !v.Until.IsZero() {
		t.Error("it should be over")
	}
	if err := m.Shut(context.Background()); err != nil {
		t.Fatal(err)
	}
	if l, _ := m.Runs.Read("a"); len(l) != 3 {
		t.Error(l)
	}
	f.b = f.b[:page]
	if err := m.Set(s); !errors.Is(err, ErrNoRoom) {
		t.Error(err)
	}
}

func TestSendTest(t *testing.T) {
	c, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	m, s := &Manager{Server: func() string { return "attic" }}, Usual()
	if m.Test(context.Background(), s) == nil {
		t.Error("there is no way yet")
	}
	s.Send, s.To, s.Port = "udp", "127.0.0.1", c.LocalAddr().(*net.UDPAddr).Port
	if err := m.Test(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 2000)
	n, _, _ := c.ReadFrom(b)
	if !strings.Contains(string(b[:n]), " attic arknas ") {
		t.Error(string(b[:n]))
	}
	c.Close()
	if err := m.Test(context.Background(), s); err == nil || !strings.Contains(err.Error(), "nothing listens") {
		t.Error(err)
	}
}
