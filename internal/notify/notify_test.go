package notify

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type sent struct {
	mu  sync.Mutex
	all []Message
	err error
}

func with(w ...Way) Settings { s := usual(); s.Ways = w; return s }

func make1(t *testing.T) (*Manager, *sent, *time.Time) {
	now, s := time.Unix(1e9, 0), &sent{}
	m := &Manager{File: filepath.Join(t.TempDir(), "notify.toml"), Run: filepath.Join(t.TempDir(), "notices"), Persist: func() error { return nil }, Server: func() string { return "box" }, Now: func() time.Time { return now },
		Post: func(_ context.Context, w Way, x Message) error {
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.err == nil {
				s.all = append(s.all, x)
			}
			return s.err
		}}
	if err := m.Load(); err != nil {
		t.Fatal(err)
	}
	if err := m.Set(with(Way{Name: "phone", Kind: "ntfy", On: true, Level: Warning, URL: "https://ntfy.example", To: []string{"home"}, Secret: "abc"})); err != nil {
		t.Fatal(err)
	}
	return m, s, &now
}

func (s *sent) list() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var l []string
	for _, x := range s.all {
		l = append(l, x.subject())
	}
	s.all = nil
	return strings.Join(l, "|")
}

func TestLook(t *testing.T) {
	m, s, now := make1(t)
	f := Fact{Key: "a", Level: Warning, Title: "hot"}
	look := func(after time.Duration, fs ...Fact) string {
		*now = now.Add(after)
		m.Look(fs, nil)
		m.Send(context.Background())
		m.Wait()
		return s.list()
	}
	for i, c := range []struct {
		after time.Duration
		fs    []Fact
		want  string
	}{
		{0, []Fact{f}, ""}, {30 * time.Second, nil, ""}, // short
		{0, []Fact{f}, ""}, {59 * time.Second, []Fact{f}, ""}, {time.Second, []Fact{f}, "Warning: hot"}, {time.Hour, []Fact{f}, ""},
		{time.Minute, nil, ""}, {time.Minute, []Fact{f}, ""}, // gone only for a moment
		{time.Hour, []Fact{{Key: "a", Level: Urgent, Title: "very hot"}}, "Urgent: very hot"},
		{23 * time.Hour, []Fact{{Key: "a", Level: Urgent, Title: "very hot"}}, ""}, {time.Hour, []Fact{{Key: "a", Level: Urgent, Title: "very hot"}}, "Urgent: very hot"},
		{time.Minute, []Fact{f}, ""}, {3 * time.Minute, nil, "Solved: hot"}, {time.Hour, nil, ""},
		{0, []Fact{{Key: "n", Level: Note, Title: "news"}}, ""}, {time.Hour, []Fact{{Key: "n", Level: Note, Title: "news"}}, ""}, // not bad enough for a message
	} {
		if got := look(c.after, c.fs...); got != c.want {
			t.Errorf("%d: %q, not %q", i, got, c.want)
		}
	}
	v := m.View()
	if len(v.Notices) != 4 || !v.Notices[0].Lasts || v.Notices[1].Lasts || v.Notices[1].Over.IsZero() {
		t.Errorf("%+v", v.Notices)
	}
	// A part that doesn't answer says nothing about what it said before.
	*now = now.Add(time.Hour)
	m.Look(nil, func(k string) bool { return k == "n" })
	if !m.View().Notices[0].Lasts {
		t.Error("unsure is over")
	}
	m.Once(Fact{Key: "x", Level: Warning, Title: "once"})
	m.Once(Fact{Key: "x", Level: Warning, Title: "once"})
	if len(m.View().Notices) != 5 {
		t.Error("twice")
	}
}

// What people put aside stays there, also after the server was off.
func TestArchive(t *testing.T) {
	m, s, now := make1(t)
	m.Stick = filepath.Join(t.TempDir(), "notices.json")
	saves := 0
	m.Persist = func() error { saves++; return nil }
	hot, full := Fact{Key: "a", Level: Urgent, Title: "hot"}, Fact{Key: "b", Level: Warning, Title: "full"}
	look := func(after time.Duration, fs ...Fact) {
		*now = now.Add(after)
		m.Look(fs, nil)
		if err := m.Save(false); err != nil {
			t.Fatal(err)
		}
	}
	unread := func(want string) {
		t.Helper()
		var l []string
		for _, n := range m.View().Notices {
			if !n.Away {
				l = append(l, n.Title)
			}
		}
		if got := strings.Join(l, "|"); got != want {
			t.Errorf("unread is %q, not %q", got, want)
		}
	}
	look(0, hot, full)
	look(time.Minute, hot, full)
	m.Once(Fact{Key: "x", Level: Note, Title: "once"})
	unread("once|full|hot")
	v := m.View().Notices
	m.Archive([]int{v[1].ID, v[2].ID, 99}, true)
	unread("once")
	m.Archive([]int{v[1].ID}, false)
	m.Archive([]int{v[1].ID}, true)
	if saves != 1 {
		t.Errorf("saved %d times at once", saves)
	}
	look(time.Minute, hot, full)
	if saves != 2 {
		t.Errorf("not saved in time: %d", saves)
	}
	for range 100 {
		look(15*time.Second, hot, full)
	}
	if saves != 2 {
		t.Errorf("saved %d times without news", saves)
	}
	look(25*time.Hour, hot, full) // it's urgent, so a message is sent again, but nothing is new
	unread("once")

	off := func() { // the server was off
		if err := m.Save(true); err != nil {
			t.Fatal(err)
		}
		m.Wait()
		n := &Manager{File: m.File, Run: m.Run + "2", Stick: m.Stick, Persist: m.Persist, Server: m.Server, Now: m.Now, Post: m.Post}
		if err := n.Load(); err != nil {
			t.Fatal(err)
		}
		*now = now.Add(time.Hour)
		m = n
		s.list()
	}
	off()
	unread("once")
	look(0) // the parts are still starting
	look(time.Minute, hot)
	look(time.Minute, hot)
	unread("once")
	m.Once(Fact{Key: "x", Level: Note, Title: "once"})
	unread("once")
	look(2*time.Minute, hot)
	if v := m.View().Notices; v[0].Title != "hot" || !v[0].Lasts || v[0].Away == false {
		t.Errorf("%+v", v)
	}
	look(0, hot, full) // and that one happens anew
	look(time.Minute, hot, full)
	unread("full|once")
	full.Level = Urgent // it got worse
	m.Archive([]int{m.View().Notices[0].ID}, true)
	look(time.Minute, hot, full)
	unread("full|once")

	os.WriteFile(m.Stick, []byte("{broken"), 0o600)
	n := &Manager{File: m.File, Run: m.Run + "3", Stick: m.Stick, Persist: m.Persist, Server: m.Server, Now: m.Now}
	if err := n.Load(); err != nil || len(n.View().Notices) != 0 {
		t.Error("a broken file", err)
	}
}

func TestSend(t *testing.T) {
	m, s, now := make1(t)
	s.err = errors.New("no way")
	m.Once(Fact{Key: "1", Level: Urgent, Title: "one"})
	m.Once(Fact{Key: "2", Level: Urgent, Title: "two"})
	go1 := func() { m.Send(context.Background()); m.Wait() }
	go1()
	go1()
	if v := m.View(); len(v.Faults) != 1 || v.Faults[0].Waiting != 2 || v.Faults[0].Problem != "no way" {
		t.Fatalf("%+v", v.Faults)
	}
	// The service is started again, and goes on.
	b, _ := os.ReadFile(m.Run)
	m2 := &Manager{File: m.File, Run: m.Run, Persist: m.Persist, Server: m.Server, Now: m.Now, Post: m.Post}
	if err := m2.Load(); err != nil || len(b) == 0 {
		t.Fatal(err)
	}
	m, s.err = m2, nil
	*now = now.Add(2 * time.Minute)
	go1()
	go1()
	if l := s.list(); l != "Urgent: one|Urgent: two" || len(m.View().Faults) != 0 {
		t.Error(l, m.View().Faults)
	}
	s.err = errors.New("no way")
	m.Once(Fact{Key: "3", Level: Urgent, Title: "three"})
	n := 0
	for ; len(m.st.Parcels) > 0 && n < 100; n++ {
		*now = now.Add(time.Hour)
		go1()
	}
	if n < 20 || n > 26 {
		t.Error("it was tried", n)
	}
}

func TestSecrets(t *testing.T) {
	m, _, _ := make1(t)
	s := m.Settings()
	if s.Ways[0].Secret != "" || !s.Ways[0].Has {
		t.Error(s)
	}
	if err := m.Set(s); err != nil || m.set.Ways[0].Secret != "abc" {
		t.Error(err)
	}
	s.Ways[0].URL = "https://elsewhere.example"
	if m.Set(s) == nil || m.Test(context.Background(), s.Ways[0]) == nil {
		t.Error("the token is sent to somebody else")
	}
	if err := m.Set(with(Way{Name: "chat", Kind: "discord", On: true, Level: Note, URL: "https://discord.example/api/webhooks/1/secret"})); err != nil {
		t.Fatal(err)
	}
	if s := m.Settings(); s.Ways[0].URL != "" || !s.Ways[0].Has || m.Set(s) != nil || !strings.Contains(m.set.Ways[0].URL, "secret") {
		t.Error(s)
	}
}

func TestServices(t *testing.T) {
	var got []string
	code := 200
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		b, _ := io.ReadAll(q.Body)
		m, pb := "", ""
		if q.Method == "GET" {
			m = "GET "
		}
		if q.Header.Get("Access-Token") != "" {
			pb = "pb:" + q.Header.Get("Access-Token")
		}
		got = append(got, m+q.URL.Path+" "+q.URL.RawQuery+pb+q.Header.Get("Authorization")+q.Header.Get("X-Gotify-Key")+" "+string(b))
		w.Header().Set("Location", "/elsewhere")
		w.WriteHeader(code)
	}))
	defer srv.Close()
	telegram, pushover, prowl, pushbullet, joins, pushplus = srv.URL, srv.URL, srv.URL, srv.URL, srv.URL, srv.URL
	serverchan, bark = func(n string) string { return srv.URL + "/n" + n }, srv.URL+"/usual"
	x := Message{Server: "box", Level: Urgent, Title: "disk 1 <is> bad", Do: "replace it", Time: time.Unix(1e9, 0)}
	for _, c := range []struct {
		w    Way
		want []string
	}{
		{Way{Kind: "ntfy", URL: srv.URL, To: []string{"home"}, Secret: "tok"}, []string{"/ Bearer tok", `"topic":"home"`, `"priority":5`, "replace it"}},
		{Way{Kind: "gotify", URL: srv.URL + "/", Secret: "tok"}, []string{"/message tok", `"priority":9`}},
		{Way{Kind: "discord", URL: srv.URL + "/api/x"}, []string{"/api/x", `"parse":[]`, "box: Urgent: disk 1"}},
		{Way{Kind: "slack", URL: srv.URL + "/s/x"}, []string{"/s/x", "lt;is"}},
		{Way{Kind: "telegram", Secret: "1:a", To: []string{"55"}}, []string{"/bot1:a/sendMessage", `"chat_id":"55"`}},
		{Way{Kind: "pushover", Secret: "app", To: []string{"me"}}, []string{"/1/messages.json", `"token":"app"`, `"user":"me"`}},
		{Way{Kind: "bark", URL: srv.URL + "/", Secret: "dev"}, []string{"/push", `"device_key":"dev"`, `"level":"timeSensitive"`, "replace it"}},
		{Way{Kind: "bark", Secret: "dev"}, []string{"/usual/push"}},
		{Way{Kind: "prowl", Secret: "k1"}, []string{"/2/add", `"apikeys":["k1"]`, `"priority":"high"`, `"application":"box"`}},
		{Way{Kind: "pushbullet", Secret: "k2"}, []string{"/v2/pushes", "pb:k2", `"type":"note"`}},
		{Way{Kind: "join", Secret: "k3"}, []string{"GET /_ah/api/messaging/v1/sendPush", "apikey=k3", "deviceId=group.all", "title=box%3A+Urgent"}},
		{Way{Kind: "join", Secret: "k3", To: []string{"group.phone"}}, []string{"deviceId=group.phone"}},
		{Way{Kind: "pushplus", Secret: "k4"}, []string{"/send", `"token":"k4"`, `"template":"txt"`}},
		{Way{Kind: "serverchan", Secret: "SCT12abc"}, []string{"/n/SCT12abc.send", `"desp":"box: Urgent`}},
		{Way{Kind: "serverchan", Secret: "sctp345tabc"}, []string{"/n345/sctp345tabc.send"}},
		{Way{Kind: "webhook", URL: srv.URL + "/hook"}, []string{"/hook", `"level":"urgent"`, `"server":"box"`}},
	} {
		got = nil
		if err := c.w.Send(context.Background(), x); err != nil || len(got) != 1 {
			t.Error(c.w.Kind, err, got)
			continue
		}
		for _, s := range c.want {
			if !strings.Contains(got[0], s) {
				t.Errorf("%s: no %s in %s", c.w.Kind, s, got[0])
			}
		}
	}
	var n never
	for _, c := range []struct {
		code  int
		never bool
	}{{500, false}, {429, false}, {401, true}, {302, true}} {
		code, got = c.code, nil
		err := Way{Kind: "telegram", Secret: "1:a", To: []string{"5"}}.Send(context.Background(), x)
		if err == nil || errors.As(err, &n) != c.never || len(got) != 1 || strings.Contains(err.Error(), "1:a") {
			t.Error(c.code, err, got)
		}
	}
	srv.Close()
	if err := (Way{Kind: "telegram", Secret: "1:secret", To: []string{"5"}}).Send(context.Background(), x); err == nil || strings.Contains(err.Error(), "secret") {
		t.Error(err)
	}
}

// post is a small mail server.
func post(t *testing.T, l net.Listener, conf *tls.Config, auth string, got chan<- string) {
	for {
		c, err := l.Accept()
		if err != nil {
			return
		}
		go func() {
			defer c.Close()
			r, all, secure := bufio.NewReader(c), "", false
			say := func(s string) { io.WriteString(c, s+"\r\n") }
			say("220 hello")
			for {
				s, err := r.ReadString('\n')
				if err != nil {
					return
				}
				s = strings.TrimSpace(s)
				switch {
				case strings.HasPrefix(s, "EHLO"):
					if !secure {
						say("250-hi\r\n250 STARTTLS")
					} else {
						say("250-hi\r\n250 AUTH " + auth)
					}
				case s == "STARTTLS":
					say("220 go")
					c = tls.Server(c, conf)
					r, secure = bufio.NewReader(c), true
				case strings.HasPrefix(s, "AUTH LOGIN"):
					say("334 VXNlcm5hbWU6")
					u, _ := r.ReadString('\n')
					say("334 UGFzc3dvcmQ6")
					p, _ := r.ReadString('\n')
					all += "LOGIN " + strings.TrimSpace(u) + " " + strings.TrimSpace(p) + "\n"
					say("235 ok")
				case strings.HasPrefix(s, "AUTH"):
					all += s + "\n"
					say("235 ok")
				case s == "DATA":
					say("354 go")
					for {
						s, err := r.ReadString('\n')
						if err != nil || s == ".\r\n" {
							break
						}
						all += s
					}
					say("250 ok")
					got <- all
				case s == "QUIT":
					say("221 bye")
					return
				default:
					all += s + "\n"
					say("250 ok")
				}
			}
		}()
	}
}

func TestMail(t *testing.T) {
	srv := httptest.NewUnstartedServer(nil) // for its certificate
	srv.StartTLS()
	defer srv.Close()
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	for _, auth := range []string{"PLAIN LOGIN", "LOGIN"} {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		got := make(chan string, 1)
		go post(t, l, &tls.Config{Certificates: srv.TLS.Certificates}, auth, got)
		w := Way{Name: "mail", Kind: "email", Takes: Sorts, Server: l.Addr().String(), User: "me", Secret: "pw", From: "Box <box@example.org>", To: []string{"you@example.org"}}
		if err := w.Valid(); err != nil {
			t.Fatal(err)
		}
		x := Message{Server: "box", Level: Warning, Title: "wärme\r\nBcc: evil@example.org", Text: "zu heiß", Time: time.Unix(1e9, 0)}
		if err := w.Send(context.Background(), x); err == nil {
			t.Fatal("an unknown certificate is accepted")
		}
		roots.RootCAs = pool
		if err := w.Send(context.Background(), x); err != nil {
			t.Fatal(err)
		}
		roots.RootCAs = nil
		s := <-got
		for _, want := range []string{"AUTH", "MAIL FROM:<box@example.org>", "RCPT TO:<you@example.org>", "Subject: =?utf-8?q?box:_Warning", "zu hei=C3=9F"} {
			if auth == "LOGIN" && want == "AUTH" {
				want = "LOGIN bWU= cHc="
			}
			if !strings.Contains(s, want) {
				t.Errorf("no %q in %s", want, s)
			}
		}
		if strings.Contains(s, "\nBcc") {
			t.Error("a title makes a header", s)
		}
	}
}

func TestValid(t *testing.T) {
	for i, w := range []Way{
		{Kind: "ntfy", Level: Note, URL: "https://a", To: []string{"x"}}, {Name: "a", Kind: "pigeon", Level: Note}, {Name: "a", Kind: "ntfy", Level: Note, URL: "file:///etc", To: []string{"x"}}, {Name: "a", Kind: "ntfy", Level: Note, URL: "https://a", To: []string{"x/y"}},
		{Name: "a", Kind: "gotify", Level: Note, URL: "https://a"}, {Name: "a", Kind: "slack", Level: Note, URL: "http://a/b"}, {Name: "a", Kind: "telegram", Level: Note, Secret: "x"}, {Name: "a", Kind: "ntfy", URL: "https://a", To: []string{"x"}},
		{Name: "a", Kind: "email", Level: Note, Server: "mail", From: "a@b", To: []string{"a@b"}}, {Name: "a", Kind: "email", Level: Note, Server: "mail:25", From: "a@b", To: []string{"nobody"}}, {Name: "a", Kind: "email", Level: Note, Server: "mail:25", From: "a@b", To: []string{"a@b"}, Plain: true, User: "u", Secret: "p"},
	} {
		if w.told().Valid() == nil {
			t.Error(i, "is accepted")
		}
	}
}

// Some services say "all right" and mean that nothing was taken.
func TestAnswers(t *testing.T) {
	said := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) { io.WriteString(w, said) }))
	defer srv.Close()
	prowl, joins, pushplus, serverchan = srv.URL, srv.URL, srv.URL, func(string) string { return srv.URL }
	for _, c := range []struct{ kind, good, bad string }{
		{"prowl", `{"notifications":[{"status":"sent","apikey":"k"}]}`, `{"notifications":[{"status":"error","error":"invalid_api_key","apikey":"k"}]}`},
		{"join", `{"success":true}`, `{"success":false,"errorMessage":"User not authenticated thekey"}`},
		{"pushplus", `{"code":200,"msg":"ok"}`, `{"code":903,"msg":"thekey is wrong"}`},
		{"serverchan", `{"code":0,"message":""}`, `{"code":40001,"message":"bad"}`},
	} {
		w := Way{Kind: c.kind, Secret: "thekey"}
		said = c.good
		if err := w.Send(context.Background(), Message{Title: "x"}); err != nil {
			t.Error(c.kind, err)
		}
		said = c.bad
		var n never
		if err := w.Send(context.Background(), Message{Title: "x"}); !errors.As(err, &n) || strings.Contains(err.Error(), "thekey") {
			t.Error(c.kind, err)
		}
	}
}

func TestChats(t *testing.T) {
	m, _, _ := make1(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if q.URL.Path != "/bot1:tok/getUpdates" {
			w.WriteHeader(401)
			return
		}
		io.WriteString(w, `{"ok":true,"result":[{"message":{"chat":{"id":7,"first_name":"Anna","last_name":"B"}}},{"channel_post":{"chat":{"id":-100123,"title":"Alarms"}}},{"message":{"chat":{"id":7,"first_name":"Anna"}}},{"poll":{}}]}`)
	}))
	defer srv.Close()
	telegram = srv.URL
	if l, err := m.Chats(context.Background(), Way{Name: "t", Kind: "telegram", Secret: "1:tok"}); err != nil || len(l) != 2 || l[0] != (Chat{"7", "Anna"}) || l[1] != (Chat{"-100123", "Alarms"}) {
		t.Error(l, err)
	}
	for _, w := range []Way{{Kind: "telegram"}, {Kind: "telegram", Secret: "2:wrong"}, {Name: "phone", Kind: "ntfy"}} {
		if _, err := m.Chats(context.Background(), w); err == nil || strings.Contains(err.Error(), "2:wrong") {
			t.Error(w, err)
		}
	}
}

// Each way only gets what it's for.
func TestTakes(t *testing.T) {
	m, s, _ := make1(t)
	x := with(Way{Name: "a", Kind: "ntfy", On: true, Takes: []string{"containers", "urgent"}, URL: "https://ntfy.example", To: []string{"x"}})
	x.Short = true
	if err := m.Set(x); err != nil {
		t.Fatal(err)
	}
	for i, f := range []Fact{{Level: Note, Title: "a"}, {Level: Note, Sort: "containers", Title: "b", Text: "long"}, {Level: Warning, Title: "c"}, {Level: Note, Sort: "system", Title: "d"}, {Level: Urgent, Title: "e"}} {
		f.Key = string(rune('a' + i))
		m.Once(f)
	}
	for range 5 {
		m.Send(context.Background())
		m.Wait()
	}
	if len(s.all) != 2 || s.all[0].Text != "" {
		t.Error(s.all)
	}
	if l := s.list(); l != "b|Urgent: e" {
		t.Error(l)
	}
	if v := m.View(); v.Sent["a"].IsZero() || v.Notices[3].Sort != "containers" {
		t.Error(v)
	}
	// No messages at all is another choice than none yet. It outlives a restart.
	x.Ways[0].Takes = []string{}
	m2 := &Manager{File: m.File, Run: m.Run, Persist: m.Persist, Server: m.Server, Now: m.Now, Post: m.Post}
	if err := errors.Join(m.Set(x), m2.Load()); err != nil || m2.Settings().Ways[0].Takes == nil || len(m2.Settings().Ways[0].Takes) != 0 || !m2.Settings().Short {
		t.Error(err, m2.Settings())
	}
	// Files of earlier versions have a level.
	os.WriteFile(m.File, []byte("tell_solved = true\n[[way]]\nname = \"old\"\nkind = \"ntfy\"\non = true\nlevel = \"warning\"\n"), 0o600)
	if err := m2.Load(); err != nil || strings.Join(m2.Settings().Ways[0].Takes, " ") != "urgent warning" || m2.Settings().PopUps.Seconds != 8 {
		t.Error(err, m2.Settings())
	}
	// A way keeps its token under another name.
	y := m.Settings()
	y.Ways[0].Name, y.Ways[0].Secret = "b", "tok"
	if err := m.Set(y); err != nil {
		t.Fatal(err)
	}
	y = m.Settings()
	y.Ways[0].Name, y.Ways[0].Was = "c", "b"
	if err := m.Set(y); err != nil || m.set.Ways[0].Secret != "tok" || m.set.Ways[0].Was != "" {
		t.Error(err, m.set.Ways)
	}
}

func TestQuiet(t *testing.T) {
	m, s, now := make1(t)
	x := m.Settings()
	x.Quiet = Quiet{On: true, From: "22:00", To: "07:00"}
	if err := m.Set(x); err != nil {
		t.Fatal(err)
	}
	go1 := func() string {
		m.Send(context.Background())
		m.Wait()
		m.Send(context.Background())
		m.Wait()
		return s.list()
	}
	*now = time.Date(2026, 5, 4, 23, 0, 0, 0, time.Local)
	m.Once(Fact{Key: "1", Level: Warning, Title: "one"})
	m.Once(Fact{Key: "2", Level: Urgent, Title: "two"})
	if l := go1(); l != "Urgent: two" {
		t.Error(l)
	}
	*now = now.Add(7*time.Hour + 59*time.Minute)
	if l := go1(); l != "" {
		t.Error(l)
	}
	*now = now.Add(time.Minute)
	if l := go1(); l != "Warning: one" {
		t.Error(l)
	}
	for _, bad := range []func(*Settings){func(s *Settings) { s.Quiet.To = "22:00" }, func(s *Settings) { s.Quiet.From = "25:00" }, func(s *Settings) { s.Report.Every = "hourly" }, func(s *Settings) { s.PopUps.Place = "x" }, func(s *Settings) { s.PopUps.Takes = []string{"x"} }, func(s *Settings) { s.Looks.System = "x" }} {
		y := x
		if bad(&y); m.Set(y) == nil {
			t.Error("was taken", y)
		}
	}
}

func TestReport(t *testing.T) {
	at := func(s string) time.Time { x, _ := time.ParseInLocation("2006-01-02 15:04", s, time.Local); return x }
	for _, c := range []struct{ every, now, last string }{
		{"daily", "2026-05-04 07:59", "2026-05-03 08:00"}, {"daily", "2026-05-04 08:00", "2026-05-04 08:00"},
		{"weekly", "2026-05-04 07:00", "2026-04-27 08:00"}, {"weekly", "2026-05-04 09:00", "2026-05-04 08:00"}, {"weekly", "2026-05-10 09:00", "2026-05-04 08:00"},
		{"monthly", "2026-05-01 07:00", "2026-04-01 08:00"}, {"monthly", "2026-01-01 07:00", "2025-12-01 08:00"}, {"monthly", "2026-05-31 07:00", "2026-05-01 08:00"},
	} {
		if l := (Report{c.every, "08:00"}).last(at(c.now)); !l.Equal(at(c.last)) {
			t.Error(c, l)
		}
	}
	m, _, now := make1(t)
	n := 0
	say := func() Fact { n++; return Fact{Level: Note, Title: "Report", Text: "fine"} }
	m.Plan(say)
	*now = at("2026-05-04 09:00")
	x := m.Settings()
	x.Report.Every = "daily"
	if err := m.Set(x); err != nil {
		t.Fatal(err)
	}
	m.Plan(say)
	if *now = at("2026-05-05 08:01"); n != 0 {
		t.Error("a report came at once")
	}
	m.Plan(say)
	m.Plan(say)
	// All in order: it isn't a notice. One with something to look at is.
	if v := m.View(); n != 1 || len(v.Notices) != 0 {
		t.Error(n, v)
	}
	*now = at("2026-05-06 08:01")
	m.Plan(func() Fact { n++; return Fact{Level: Warning, Title: "Report: 1 thing needs attention"} })
	if v := m.View(); n != 2 || len(v.Notices) != 1 || v.Notices[0].Sort != "report" {
		t.Error(n, v)
	}
	if m.Every("system") != 24*time.Hour {
		t.Error(m.Every("system"))
	}
}

func TestRetired(t *testing.T) {
	m, s, now := make1(t)
	m.Once(Fact{Key: "old note", Level: Note, Title: "Routine"})
	m.Once(Fact{Key: "old warning", Level: Warning, Title: "Trouble"})
	m.Look([]Fact{{Key: "old state", Level: Warning, Title: "Updates"}}, nil)
	*now = now.Add(2 * calm)
	m.Look([]Fact{{Key: "old state", Level: Warning, Title: "Updates"}}, nil)
	if !m.Known("new") || m.Known("new") {
		t.Error("known")
	}
	if err := m.Save(true); err != nil {
		t.Fatal(err)
	}
	n := &Manager{File: m.File, Run: m.Run, Persist: m.Persist, Server: m.Server, Now: m.Now, Post: m.Post,
		Retired: func(key string, l Level) bool {
			return key == "old state" || strings.HasPrefix(key, "old ") && l == Note
		}}
	if err := n.Load(); err != nil {
		t.Fatal(err)
	}
	if v := n.View(); len(v.Notices) != 1 || v.Notices[0].Title != "Trouble" {
		t.Error(v.Notices)
	}
	s.list()
	*now = now.Add(time.Hour)
	n.Look(nil, nil) // the retired one isn't "in order again"
	*now = now.Add(time.Hour)
	n.Look(nil, nil)
	n.Send(t.Context())
	if n.Wait(); strings.Contains(s.list(), "Updates") {
		t.Error("told it's over")
	}
}
