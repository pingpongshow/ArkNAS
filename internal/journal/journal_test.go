package journal

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTook(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	for in, want := range map[string]string{
		"<11>Dec 13 10:00:00 router dhcpd: no address left\n": "2026-12-13 10:00:00 error Dec 13 10:00:00 router dhcpd: no address left\n",
		"without any head":          "2026-12-13 10:00:00 notice without any head\n",
		"<999>odd":                  "2026-12-13 10:00:00 notice <999>odd\n",
		"<7>a\x1b[31mred\nline\x00": "2026-12-13 10:00:00 debug ared line\n",
		"<":                         "2026-12-13 10:00:00 notice <\n",
	} {
		if e, ok := Took([]byte(in), now); !ok || e.File() != want {
			t.Errorf("%q: %q", in, e.File())
		}
	}
	if _, ok := Took([]byte("<13> \n"), now); ok {
		t.Error("there is nothing in it")
	}
	if e, _ := Took([]byte("<13>"+strings.Repeat("é", 9000)), now); len(e.Text) > longest || !strings.HasSuffix(e.Text, "é") {
		t.Error("a long one", len(e.Text))
	}
}

func TestParse(t *testing.T) {
	e, ok := parse([]byte(`{"__CURSOR":"c1","__REALTIME_TIMESTAMP":"1797100000000000","MESSAGE":[104,105,10,33],"PRIORITY":"3","SYSLOG_FACILITY":"0","SYSLOG_IDENTIFIER":"my prog","_PID":"12"}`))
	if want := "<3>1 " + e.At.UTC().Format("2006-01-02T15:04:05.000000Z") + " attic myprog 12 - - hi !"; !ok || e.Wire("attic") != want || e.cursor != "c1" {
		t.Errorf("%q", e.Wire("attic"))
	}
}

func TestFrame(t *testing.T) {
	r := bufio.NewReaderSize(strings.NewReader("<13>one\n10 <13>two\nxy<13>three\n2026-12-13 four\n10 five\n"+strings.Repeat("x", 100)+"\n<1>six"), 64)
	var out []string
	for {
		b, err := frame(r)
		if len(b) > 0 {
			out = append(out, strings.TrimSpace(string(b)))
		}
		if err != nil {
			break
		}
	}
	if got := strings.Join(out, "|"); got != "<13>one|<13>two\nxy|<13>three|2026-12-13 four|10 five|"+strings.Repeat("x", 64)+"|<1>six" {
		t.Errorf("%q", got)
	}
}

func TestValid(t *testing.T) {
	for _, f := range []func(*Settings){func(s *Settings) { s.Send = "udp" }, func(s *Settings) { s.Send, s.To = "tcp", "a b" }, func(s *Settings) { s.Listen = 0 }, func(s *Settings) { s.Days = 0 }} {
		s := Usual()
		if s.Valid() != nil {
			t.Fatal("the usual ones are right")
		}
		if f(&s); s.Valid() == nil {
			t.Errorf("%+v", s)
		}
	}
}

func TestWrite(t *testing.T) {
	d, day := t.TempDir(), time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	os.Mkdir(d+"/s", 0o755)
	outside := filepath.Join(t.TempDir(), "x")
	os.WriteFile(outside, nil, 0o644)
	for range 2 {
		if err := write(d+"/s", "attic", day, []string{"a\n", "b\n"}); err != nil {
			t.Fatal(err)
		}
	}
	if b, _ := os.ReadFile(d + "/s/logs/attic/2026-12-13.log"); string(b) != "a\nb\na\nb\n" {
		t.Errorf("%q", b)
	}
	// Links in the way are never followed.
	os.Symlink(outside, d+"/s/logs/attic/2026-12-14.log")
	os.Symlink(filepath.Dir(outside), d+"/s/logs/evil")
	if write(d+"/s", "attic", day.AddDate(0, 0, 1), []string{"a\n"}) == nil || write(d+"/s", "evil", day, []string{"a\n"}) == nil {
		t.Error("it followed a link")
	}
	if b, _ := os.ReadFile(outside); len(b) != 0 {
		t.Error("it wrote to a file outside")
	}
	os.Remove(d + "/s/logs/attic/2026-12-14.log")
	// Old ones and large ones go.
	for i, n := range []string{"2026-11-01", "2026-12-10", "2026-12-11", "2026-12-12"} {
		os.WriteFile(d+"/s/logs/attic/"+n+".log", make([]byte, (i+1)*300<<10), 0o644)
	}
	os.WriteFile(d+"/s/logs/attic/mine.txt", nil, 0o644)
	if err := tidy(d+"/s", Settings{Days: 30, MB: 2}, day); err != nil {
		t.Fatal(err)
	}
	in, _ := os.ReadDir(d + "/s/logs/attic")
	var names []string
	for _, x := range in {
		names = append(names, x.Name())
	}
	if got := strings.Join(names, " "); got != "2026-12-12.log 2026-12-13.log mine.txt" && got != "2026-12-11.log 2026-12-12.log 2026-12-13.log mine.txt" {
		t.Error(got)
	}
}

func TestSendAndTake(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	top := filepath.Join(t.TempDir(), "system")
	m := &Manager{File: filepath.Join(t.TempDir(), "log.toml"), Place: func() (string, error) { return top, nil }, Server: func() string { return "attic" }, Log: func(s string) { t.Log(s) }}
	m.Follow = func(ctx context.Context, after string, each func([]byte)) error {
		if after == "" {
			for i, p := range []int{6, 3, 7} {
				each(fmt.Appendf(nil, `{"__CURSOR":"c%d","__REALTIME_TIMESTAMP":"1","MESSAGE":"line %d","PRIORITY":"%d"}`, i, i, p))
			}
		}
		<-ctx.Done()
		return nil
	}
	ctx, end := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { m.Work(ctx); close(done) }()
	time.Sleep(50 * time.Millisecond)
	x, _ := net.ListenPacket("udp", "127.0.0.1:0")
	free := x.LocalAddr().(*net.UDPAddr).Port
	x.Close()
	s := Usual()
	s.Send, s.To, s.Port, s.Receive, s.Listen = "tcp", "127.0.0.1", l.Addr().(*net.TCPAddr).Port, true, free
	os.Mkdir(top, 0o755)
	if err := m.Set(s); err != nil {
		t.Fatal(err)
	}
	c, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	r := bufio.NewReader(c)
	a, _ := r.ReadString('\n')
	b, _ := r.ReadString('\n')
	if !strings.HasSuffix(a, "line 0\n") || !strings.HasSuffix(b, "line 1\n") || m.Port() != free {
		t.Errorf("%q %q", a, b)
	}
	time.Sleep(100 * time.Millisecond)
	for _, n := range []string{"udp", "tcp"} {
		d, err := net.Dial(n, fmt.Sprintf("127.0.0.1:%d", free))
		if err != nil {
			t.Fatal(err)
		}
		io.WriteString(d, "<12>hello\n")
		d.Close()
	}
	for range 100 {
		if m.View().Got == 2 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	m.mu.Lock()
	got := m.lines["127.0.0.1"]
	m.mu.Unlock()
	if v := m.View(); v.Got != 2 || v.Sent != 2 || len(got) != 2 || !strings.Contains(got[0], " warning hello") {
		t.Errorf("%+v %q", v, got)
	}
	end()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Error("it doesn't end")
	}
	// What waited is written at the end, in the system folder.
	day := time.Now().Format("2006-01-02")
	if b, _ := os.ReadFile(filepath.Join(top, "logs", "127.0.0.1", day+".log")); strings.Count(string(b), "hello") != 2 {
		t.Errorf("%q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(top, "logs", "attic", day+".log")); !strings.Contains(string(b), "line 2") {
		t.Errorf("%q", b)
	}
}

func TestChatter(t *testing.T) {
	for text, want := range map[string]bool{
		"2026/12/21 03:12:44 netcheck: UDP is blocked, trying HTTPS":                                      true,
		"2026/12/21 03:12:44 derp-10: [v1] backoff: 5112 msec":                                            true,
		"2026/12/21 03:12:44 control: [v1] controlhttp: waited 0.5 seconds":                               true,
		"2026/12/21 03:12:44 magicsock: [0x1] derp.Recv(derp-10): connect to region 10: context deadline": true,
		"connection attempts aborted by context: context deadline exceeded":                               true,
		"2026/12/21 03:12:44 health(warnable=no-derp-connection): error: Tailscale could not connect":     false,
		"2026/12/21 03:12:44 health(warnable=no-derp-connection): ok":                                     false,
		"Received error: PollNetMap: connection attempts aborted":                                         false,
	} {
		if got := (Entry{From: "tailscaled", Level: 6, Text: text}).Chatter(); got != want {
			t.Errorf("%q: %v", text, got)
		}
	}
	if (Entry{From: "tailscaled", Level: 3, Text: "netcheck: broken"}).Chatter() || (Entry{From: "other", Level: 6, Text: "netcheck: x"}).Chatter() {
		t.Error("a warning, or another program's line, is left out")
	}
}
