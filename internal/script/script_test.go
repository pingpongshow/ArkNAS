package script

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestCron(t *testing.T) {
	at := func(s string) time.Time {
		x, err := time.ParseInLocation("2006-01-02 15:04:05", s, time.UTC)
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	for _, x := range [][3]string{
		{"30 4 * * 1", "2026-12-13 10:00:00", "2026-12-14 04:30:00"},
		{"*/15 * * * *", "2026-12-13 10:15:20", "2026-12-13 10:30:00"},
		{"5/20 * * * *", "2026-12-13 10:26:00", "2026-12-13 10:45:00"},
		{"0 0 29 2 *", "2026-12-13 10:00:00", "2028-02-29 00:00:00"},
		{"0 3 1 * 0", "2026-12-13 10:00:00", "2026-12-20 03:00:00"},    // the 1st, or a Sunday
		{"0 3 */10 * 0", "2026-12-14 10:00:00", "2027-01-31 03:00:00"}, // both
		{"0 8-10,22 * * mon-fri", "2026-12-11 22:00:00", "2026-12-14 08:00:00"},
		{"@weekly", "2026-12-13 10:00:00", "2026-12-20 00:00:00"},
		{"0 0 * * 7", "2026-12-13 10:00:00", "2026-12-20 00:00:00"},
		{"59 23 31 12 *", "2026-12-31 23:59:00", "2027-12-31 23:59:00"},
	} {
		c, err := parse(x[0])
		if err != nil {
			t.Error(x[0], err)
		} else if got := c.next(at(x[1])); !got.Equal(at(x[2])) {
			t.Errorf("%s after %s: %s, not %s", x[0], x[1], got, x[2])
		}
	}
	for _, s := range []string{"", "* * * *", "60 * * * *", "* 24 * * *", "* * 0 * *", "* * * 13 *", "* * * * 8", "5-1 * * * *", "*/0 * * * *", "x * * * *", "0 0 31 2 *", "-1 * * * *", "*/99999999999999999999 * * * *"} {
		if _, err := parse(s); err == nil {
			t.Errorf("%q was taken", s)
		}
	}
	// Each time is found, and no other. On the days on which the clocks change, a plan for certain
	// hours runs once (TestClocks), and one for every hour at each of them.
	oslo, err := time.LoadLocation("Europe/Oslo")
	if err != nil {
		t.Skip(err)
	}
	for _, s := range []string{"30 4 * * *", "17 * * * *", "*/20 * * 3,10 *"} {
		c, _ := parse(s)
		for _, day := range []time.Time{time.Date(2026, 3, 28, 12, 0, 0, 0, oslo), time.Date(2026, 10, 24, 12, 0, 0, 0, oslo)} {
			want, got := []string{}, []string{}
			for x := day.Add(time.Minute); x.Before(day.Add(48 * time.Hour)); x = x.Add(time.Minute) {
				if c.on(x) {
					want = append(want, x.Format(time.RFC3339))
				}
			}
			for x := c.next(day); x.Before(day.Add(48 * time.Hour)); x = c.next(x) {
				got = append(got, x.Format(time.RFC3339))
			}
			if strings.Join(want, " ") != strings.Join(got, " ") {
				t.Errorf("%s from %s: %v, not %v", s, day, got, want)
			}
		}
	}
}

type toy struct {
	on   map[string]string // the result's place
	fail bool
}

func (h *toy) Start(id, _, result string) error {
	if h.fail {
		return errors.New("no")
	}
	h.on[id] = result
	return nil
}
func (h *toy) Running(id string) bool                      { return h.on[id] != "" }
func (h *toy) Log(id, _ string, _ time.Time, _ int) []byte { return []byte("said by " + id) }
func (h *toy) Stop(id string) error                        { delete(h.on, id); return nil }
func (h *toy) end(id, code string) {
	os.WriteFile(h.on[id], []byte(code+"\n"), 0o600)
	delete(h.on, id)
}

func TestManager(t *testing.T) {
	h := &toy{on: map[string]string{}}
	now, open := time.Date(2026, 12, 13, 10, 0, 5, 0, time.Local), false
	dir, mem := filepath.Join(t.TempDir(), "s"), t.TempDir()
	load := func() *Manager {
		m := &Manager{Dir: dir, Run: mem, Persist: func() error { return nil }, Host: h, Now: func() time.Time { return now }, Open: func() bool { return open }}
		if err := m.Load(); err != nil {
			t.Fatal(err)
		}
		return m
	}
	m := load()
	add := func(s Script) string {
		x, err := m.Set("", s)
		if err != nil {
			t.Fatal(err)
		}
		return x.ID
	}
	hourly := add(Script{Name: "Each hour", When: "0 * * * *", Text: "echo a\r\n"})
	boot := add(Script{Name: "boot", When: "boot", Text: "x"})
	disk := add(Script{Name: "with disks", When: "storage", Storage: true, Text: "x"})
	off := add(Script{Name: "off", When: "* * * * *", Off: true, Text: "x"})
	runs := func(want ...string) {
		t.Helper()
		if len(h.on) != len(want) {
			t.Error("running:", h.on)
		}
		for _, w := range want {
			if h.on[w] == "" {
				t.Error("not running:", w, h.on)
			}
		}
	}
	m.Tick()
	runs(boot)
	h.end(boot, "3")
	m.Tick()
	runs()
	if x, _ := m.Get(boot); x.Running || x.Last.Code != 3 || x.Last.Cut || x.Last.By != "plan" {
		t.Errorf("%+v %+v", x, x.Last)
	}
	if err := m.Start(disk, "anna"); err == nil {
		t.Error("it runs without storage")
	}
	open = true
	m.Tick()
	runs(disk)
	m = load() // the service was restarted
	m.Tick()
	runs(disk)
	if err := m.Remove(disk); err == nil {
		t.Error("it was removed while it runs")
	}
	done, err := m.Leave()
	m.Tick()
	runs()
	if err != nil || m.Start(disk, "anna") == nil {
		t.Error(err, "it started although storage is being closed")
	}
	done()
	if x, _ := m.Get(disk); !x.Last.Cut {
		t.Errorf("%+v", x.Last)
	}
	m.Tick() // closed and open again in a moment
	runs(disk)
	h.end(disk, "0")
	now = now.Add(59*time.Minute + 50*time.Second)
	m.Tick()
	runs()
	for range 12 {
		now = now.Add(10 * time.Second)
		m.Tick()
	}
	runs(hourly)
	began := m.last(hourly).Began
	now = now.Add(time.Hour)
	m.Tick()
	if x, _ := m.Get(hourly); !strings.Contains(x.Why, "still running") || !x.Last.Began.Equal(began) {
		t.Errorf("%+v", x)
	}
	h.end(hourly, "0")
	if err := m.Start(off, "anna"); err != nil { // by hand it may
		t.Error(err)
	}
	if b, _ := os.ReadFile(filepath.Join(mem, off)); string(b) != "#!/bin/bash\nx" {
		t.Errorf("%q", b)
	}

	if _, err := m.Set("", Script{Name: "boot", Text: "y"}); err == nil {
		t.Error("two with one name")
	}
	x, err := m.Set(boot, Script{Name: "later", Text: "y"})
	if err != nil || x.When != "hand" || x.Last == nil {
		t.Error(x, err)
	}
	if _, err := m.Get(boot); err == nil || len(m.List()) != 4 || m.List()[0].Text != "" {
		t.Error("the old name is still there")
	}
	for _, s := range []Script{{Name: "../x", Text: "y"}, {Name: "a"}, {Name: "a", Text: "y", When: "never"}, {Name: "a\nb", Text: "y"}, {Name: "a", Text: "y\x00"}} {
		if _, err := m.Set("", s); err == nil {
			t.Errorf("%+v was taken", s)
		}
	}
	os.WriteFile(filepath.Join(dir, "odd.toml"), []byte("name = 'x'\nwhen='hand'\nstorage=false\ntext='x'\n"), 0o600)
	m = load()
	if len(m.List()) != 4 || len(m.Broken()) != 1 {
		t.Error(m.List(), m.Broken())
	}
}

type libs map[string]string

func (l libs) Ready(_ string, s Script) (string, error) {
	if l[s.Set] == "" {
		return "", errors.New("not ready")
	}
	return l[s.Set], nil
}

func TestRuns(t *testing.T) {
	h := &toy{on: map[string]string{}}
	now, open := time.Date(2026, 12, 13, 10, 0, 5, 0, time.Local), true
	m := &Manager{Dir: filepath.Join(t.TempDir(), "s"), Run: t.TempDir(), Persist: func() error { return nil }, Host: h, Now: func() time.Time { return now }, Open: func() bool { return open }, Libs: libs{"shared": "/x/bin/python3"}}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(m.Load())
	x, err := m.Set("", Script{Name: "a", Text: "1"})
	must(err)
	a := x.ID
	for i := range 13 {
		must(m.Start(a, "anna"))
		if b, err := m.Log(a, 0); err != nil || string(b) != "said by "+a {
			t.Error(string(b), err)
		}
		h.end(a, strconv.Itoa(i%2))
	}
	x, _ = m.Get(a)
	if len(x.Runs) != 10 || x.Runs[0].Number != 13 || x.Runs[9].Number != 4 || x.Failed || m.List()[0].Runs != nil {
		t.Errorf("%+v", x)
	}
	if b, err := m.Log(a, 5); err != nil || string(b) != "said by "+a {
		t.Error(string(b), err)
	}
	must(m.Forget(a, 5))
	if _, err := m.Log(a, 5); err == nil {
		t.Error("the log is still there")
	}
	if fs, _ := filepath.Glob(m.Run + "/*.log"); len(fs) != 9 {
		t.Error(fs)
	}
	must(m.Start(a, "anna"))
	h.end(a, "7")
	if x, _ = m.Get(a); !x.Failed {
		t.Error("it has failed")
	}
	must(m.Start(a, "anna"))
	if x, _ = m.Get(a); !x.Failed || !x.Running {
		t.Error("it's forgotten that it failed")
	}
	h.end(a, "0")
	must(m.Forget(a, 0))
	if x, _ = m.Get(a); len(x.Runs) != 0 || x.Last != nil {
		t.Error(x.Runs)
	}

	// Earlier texts, also under another name.
	for i := range 12 {
		_, err = m.Set(a, Script{Name: "a", Text: "text " + strconv.Itoa(i)})
		must(err)
	}
	x, err = m.Set(a, Script{Name: "b", Text: strings.Repeat("x", 200<<10)})
	must(err)
	if l, err := m.Copies(x.ID); err != nil || len(l) != 10 || l[0].Text != "text 11" {
		t.Error(len(l), err)
	}
	_, err = m.Set(x.ID, Script{Name: "b", Text: "y"})
	must(err)
	if l, _ := m.Copies(x.ID); len(l) != 1 || len(l[0].Text) != 200<<10 {
		t.Error("too much is kept", len(l))
	}
	if y, err := m.SetPlan(x.ID, Plan{When: "0 4 * * *"}); err != nil || y.When != "0 4 * * *" || y.Text != "y" || y.Next.IsZero() {
		t.Error(y, err)
	}
	if _, err := m.SetPlan(x.ID, Plan{When: "x"}); err == nil {
		t.Error("a wrong plan was taken")
	}

	// Once after the start, and at the closing.
	first, _ := m.Set("", Script{Name: "first", When: "first", Text: "x"})
	last, _ := m.Set("", Script{Name: "last", When: "close", Storage: true, Limit: 1, Text: "x"})
	slow, _ := m.Set("", Script{Name: "slow", When: "close", Limit: 1, Text: "x"})
	m.Tick()
	if h.on[first.ID] == "" || h.on[last.ID] != "" {
		t.Error(h.on)
	}
	h.end(first.ID, "0")
	go func() {
		for {
			m.mu.Lock()
			if h.on[last.ID] != "" {
				h.end(last.ID, "0")
				m.mu.Unlock()
				return
			}
			m.mu.Unlock()
			time.Sleep(time.Millisecond)
		}
	}()
	closed := false
	m.Closing = func() { closed = true }
	open = false // the storage service knows already that it's going
	done, err := m.Leave()
	must(err)
	done()
	if x, _ = m.Get(last.ID); x.Last == nil || x.Last.Cut || !closed {
		t.Errorf("%+v", x)
	}
	if x, _ = m.Get(slow.ID); x.Last == nil || !x.Last.Cut || !strings.Contains(x.Why, "too long") {
		t.Errorf("%+v", x)
	}
	done, _ = m.Leave() // the next pool
	done()
	if x, _ = m.Get(last.ID); x.Last.Number != 1 {
		t.Error("it ran for each pool")
	}
	m.Tick()
	open = true
	if m.Tick(); h.on[first.ID] != "" {
		t.Error("it ran again")
	}

	// Python's libraries.
	p := Script{Name: "py", Text: "#!/usr/bin/env python3\nimport x", Set: "shared", When: "storage"}
	x, err = m.Set("", p)
	must(err)
	must(m.Start(x.ID, "anna"))
	if b, _ := os.ReadFile(filepath.Join(m.Run, x.ID)); string(b) != "#!/x/bin/python3\nimport x" || !x.Storage || x.Kind != "python" {
		t.Errorf("%q", b)
	}
	p.Name, p.Set, p.Libraries = "py 2", "", []string{" requests >= 2 # for the web", "", "rich[jupyter]==13.*"}
	x, err = m.Set("", p)
	must(err)
	if len(x.Libraries) != 2 || x.Libraries[0] != "requests >= 2" || m.Start(x.ID, "anna") == nil {
		t.Error(x.Libraries)
	}
	for i, l := range [][]string{{"--index-url=http://x"}, {"git+https://x"}, {"a; b"}, {"../x"}, {"a @ http://x"}} {
		if p.Libraries = l; p.Valid() == nil {
			t.Error(i, "was taken")
		}
	}
	if p.Libraries, p.When = []string{"a"}, "boot"; p.Valid() == nil {
		t.Error("its libraries can't be there at the start")
	}
}

func TestKind(t *testing.T) {
	for text, want := range map[string]string{"echo": "shell", "#!/bin/sh -e\n": "shell", "#!/usr/bin/env -S python3 -u\n": "python", "#!/usr/bin/python3.13": "python", "#!/usr/bin/perl": "other", "#!/usr/bin/env bash": "shell", "": "shell"} {
		if k := Kind(text); k != want {
			t.Error(text, k)
		}
	}
	l := shellFaults("bash: line 3: syntax error near unexpected token `fi'\nbash: line 3: `fi'\n")
	if len(l) != 1 || l[0].Line != 3 || !strings.Contains(l[0].Text, "unexpected token") {
		t.Error(l)
	}
	for text, want := range map[string]int{"if true; then echo a; fi": 0, "if true\nfi": 1, "#!/usr/bin/python3\nprint(1)\n": 0, "#!/usr/bin/python3\nimport x\nprint((1)\n": 1, "#!/usr/bin/perl\n((": 0} {
		c, err := Check(context.Background(), text)
		if err != nil {
			t.Skip(err)
		}
		if len(c.Faults) != want {
			t.Errorf("%q: %+v", text, c)
		}
	}
	if k := Known("docker image prune -af\nzfs snapshot a@b"); len(k) != 2 {
		t.Error(k)
	}
	if k := Known("echo hello"); len(k) != 0 {
		t.Error(k)
	}
}
