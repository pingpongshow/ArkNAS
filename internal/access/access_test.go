package access

import (
	"encoding/base32"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"arrayinspect/internal/rest"
	"arrayinspect/internal/users"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func wants(t *testing.T, err error, code string) {
	t.Helper()
	var f rest.Failure
	if !errors.As(err, &f) || f.Code != code {
		t.Errorf("%q is expected, not %v", code, err)
	}
}

type world struct {
	*Keeper
	m   *users.Manager
	now time.Time
	dir string
}

func open(t *testing.T) *world {
	w := &world{now: time.Unix(1800000000, 0), dir: t.TempDir()}
	w.m = &users.Manager{Dir: w.dir}
	must(t, w.m.Load())
	must(t, w.m.Set("anna", users.Change{Role: users.Admin, Password: "correct horse"}))
	must(t, w.m.Set("vera", users.Change{Role: users.Viewer, Password: "battery staple"}))
	must(t, w.m.Set("sam", users.Change{Password: "only shares"}))
	w.start(t)
	return w
}

func (w *world) start(t *testing.T) {
	w.Keeper = &Keeper{File: filepath.Join(w.dir, "access.toml"), Run: w.dir, Idle: time.Hour, People: func() (*users.Manager, error) { return w.m, nil }, Now: func() time.Time { return w.now }}
	must(t, w.Load())
}

func (w *world) in(name, password, code string) (string, Who, error) {
	return w.SignIn(Trial{Name: name, Password: password, Code: code, From: "10.0.0.5", With: "a browser"})
}

func TestSession(t *testing.T) {
	w := open(t)
	for _, x := range [][2]string{{"anna", "wrong"}, {"nobody", "x"}} {
		_, _, err := w.in(x[0], x[1], "")
		wants(t, err, "sign-in")
	}
	_, _, err := w.in("sam", "only shares", "") // right, but not for the pages
	wants(t, err, "sign-in")
	if _, _, err := w.SignIn(Trial{Name: "anna", Password: "", From: "10.0.0.6"}); err == nil {
		t.Error("no password")
	}
	key, who, err := w.in("anna", "correct horse", "")
	must(t, err)
	if !who.May("storage", true) || who.Role != "admin" {
		t.Error(who)
	}
	if b, _ := os.ReadFile(filepath.Join(w.dir, "sessions")); len(b) == 0 || strings.Contains(string(b), key) {
		t.Error("the key itself is kept")
	}
	w.start(t) // the service is restarted
	got, err := w.Session(key)
	must(t, err)
	if got.Name != "anna" || got.Session != who.Session {
		t.Error(got)
	}
	for _, k := range []string{"", key[1:], key + "x"} {
		_, err = w.Session(k)
		wants(t, err, "sign-in")
	}
	w.now = w.now.Add(59 * time.Minute)
	_, err = w.Session(key)
	must(t, err)
	w.now = w.now.Add(61 * time.Minute)
	_, err = w.Session(key)
	wants(t, err, "sign-in")

	// A session that is always used ends some day too.
	key, _, err = w.in("anna", "correct horse", "")
	must(t, err)
	for i := 0; err == nil && i < 2000; i++ {
		w.now = w.now.Add(50 * time.Minute)
		_, err = w.Session(key)
	}
	wants(t, err, "sign-in")

	// Another password, another role and being removed end it, whoever did that.
	view, _, err := w.in("vera", "battery staple", "")
	must(t, err)
	must(t, w.m.Set("vera", users.Change{Password: "battery staple 2"}))
	_, err = w.Session(view)
	wants(t, err, "sign-in")
	view, who, err = w.in("vera", "battery staple 2", "")
	must(t, err)
	if who.May("storage", true) || !who.May("storage", false) {
		t.Error("a viewer's rights")
	}
	must(t, w.m.Set("vera", users.Change{Role: users.Share}))
	_, err = w.Session(view)
	wants(t, err, "sign-in")
	must(t, w.m.Set("vera", users.Change{Role: users.Viewer, Password: "battery staple 3"}))
	view, _, err = w.in("vera", "battery staple 3", "")
	must(t, err)
	must(t, w.m.Remove("vera"))
	must(t, w.m.Set("vera", users.Change{Role: users.Viewer, Password: "battery staple 3"})) // someone else
	_, err = w.Session(view)
	wants(t, err, "sign-in")
}

func TestEnd(t *testing.T) {
	w := open(t)
	a, anna, err := w.in("anna", "correct horse", "")
	must(t, err)
	b, _, err := w.in("anna", "correct horse", "")
	must(t, err)
	v, vera, err := w.in("vera", "battery staple", "")
	must(t, err)
	if len(w.Sessions(anna)) != 3 || len(w.Sessions(vera)) != 1 {
		t.Error("who sees which sessions")
	}
	wants(t, w.End(vera, anna.Session), "unknown")
	must(t, w.End(anna, vera.Session))
	_, err = w.Session(v)
	wants(t, err, "sign-in")
	wants(t, w.Again(anna, "no", "x"), "forbidden")
	must(t, w.Again(anna, "correct horse", "x"))
	must(t, w.m.Set("anna", users.Change{Password: "new password"}))
	w.Renew(anna)
	_, err = w.Session(a)
	must(t, err)
	_, err = w.Session(b)
	wants(t, err, "sign-in")
}

func TestDelay(t *testing.T) {
	w := open(t)
	slow := 0
	for range 200 { // an hour of guessing
		_, _, err := w.in("anna", "wrong", "")
		var f rest.Failure
		if errors.As(err, &f) && f.Code == "slow" {
			slow++
		}
		w.now = w.now.Add(18 * time.Second)
	}
	if slow < 170 {
		t.Errorf("only %d of 200 attempts were slowed down", slow)
	}
	_, _, err := w.in("anna", "correct horse", "")
	wants(t, err, "slow")
	// The owner comes from elsewhere, and waits at most half a minute.
	w.now = w.now.Add(31 * time.Second)
	if _, _, err := w.SignIn(Trial{Name: "anna", Password: "correct horse", From: "10.0.0.9"}); err != nil {
		t.Error(err)
	}
}

func TestSecond(t *testing.T) {
	w := open(t)
	_, who, err := w.in("anna", "correct horse", "")
	must(t, err)
	if got := code([]byte("12345678901234567890"), 59/30); got != "287082" { // from the standard
		t.Error(got)
	}
	secret, uri := w.Begin(who, "tower")
	if !strings.HasPrefix(uri, "otpauth://totp/ArkNAS%20tower:anna?issuer=ArkNAS%20tower&secret="+secret) {
		t.Error(uri)
	}
	raw, _ := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	app := func() string { return code(raw, w.now.Unix()/30) }
	_, err = w.Finish(who, secret, "000000")
	wants(t, err, "invalid")
	codes, err := w.Finish(who, secret, app())
	must(t, err)
	if len(codes) != 10 || !w.Second(who.Number) {
		t.Error(codes)
	}
	_, _, err = w.in("anna", "correct horse", "")
	wants(t, err, "second")
	_, _, err = w.in("anna", "wrong", app())
	wants(t, err, "sign-in")
	_, _, err = w.in("anna", "correct horse", app()) // was used when it was set up
	wants(t, err, "second")
	w.now = w.now.Add(90 * time.Second)
	w.start(t)
	_, _, err = w.in("anna", "correct horse", app())
	must(t, err)
	_, _, err = w.in("anna", "correct horse", app())
	wants(t, err, "second")
	_, _, err = w.in("anna", "correct horse", strings.ToLower(codes[3]))
	must(t, err)
	_, _, err = w.in("anna", "correct horse", codes[3])
	wants(t, err, "second")
	if b, _ := os.ReadFile(w.File); strings.Contains(string(b), strings.ReplaceAll(codes[4], "-", "")) {
		t.Error("a recovery code is kept")
	}
	// With a damaged file nobody gets in without the second factor.
	b, _ := os.ReadFile(w.File)
	must(t, os.WriteFile(w.File, b[:len(b)/2], 0o600))
	w.start2()
	if _, _, err = w.in("anna", "correct horse", ""); err == nil || errors.Is(err, errSecond) {
		t.Error(err)
	}
	must(t, os.WriteFile(w.File, b, 0o600))
	w.start(t)
	must(t, w.Without(who.Number))
	_, _, err = w.in("anna", "correct horse", "")
	must(t, err)
}

func (w *world) start2() {
	k := &Keeper{File: w.File, Run: w.Run, Idle: w.Idle, People: w.People, Now: w.Now}
	k.Load()
	w.Keeper = k
}

func TestToken(t *testing.T) {
	w := open(t)
	_, anna, err := w.in("anna", "correct horse", "")
	must(t, err)
	_, vera, err := w.in("vera", "battery staple", "")
	must(t, err)
	week := w.now.Add(7 * 24 * time.Hour)
	for _, can := range [][]string{nil, {"storage"}, {"storage:write"}, {"users:change"}, {"all:read"}} {
		_, _, err := w.NewToken(anna, Wish{Name: "x", Can: can, Expires: week})
		wants(t, err, "invalid")
	}
	_, _, err = w.NewToken(anna, Wish{Name: "x", Can: []string{"storage:read"}, Expires: w.now.Add(400 * 24 * time.Hour)})
	wants(t, err, "invalid")
	key, tok, err := w.NewToken(anna, Wish{Name: "Home page", Can: []string{"storage:read", "docker:change"}, Expires: week})
	must(t, err)
	w.start(t)
	who, err := w.Token(key, "192.0.2.7")
	must(t, err)
	if who.May("storage", true) || !who.May("storage", false) || !who.May("docker", false) || !who.May("docker", true) || who.May("users", false) {
		t.Error(who)
	}
	vk, vt, err := w.NewToken(vera, Wish{Name: "more than she may", Can: []string{"storage:change"}, Expires: week})
	must(t, err)
	if who, err = w.Token(vk, "192.0.2.7"); err != nil || who.May("storage", true) || !who.May("storage", false) {
		t.Error("a token may do more than its owner", err)
	}
	ts, _ := w.Tokens(vera)
	if len(ts) != 1 || ts[0].User != "vera" || ts[0].Used.IsZero() {
		t.Error(ts)
	}
	if ts[0].From != "192.0.2.7" {
		t.Error("nobody knows from where it was used", ts)
	}
	// A key is changed without a new text. More rights need a proof, and fewer don't.
	asked := 0
	sure := func() error { asked++; return nil }
	must(t, w.ChangeToken(anna, tok.ID, Wish{Name: "Home", Says: "Shows the disks", Can: []string{"storage:read", "docker:read"}, Expires: week}, sure))
	if who, err = w.Token(key, ""); err != nil || asked != 0 || who.May("docker", true) || !who.May("docker", false) {
		t.Error(who, err, asked)
	}
	must(t, w.ChangeToken(anna, tok.ID, Wish{Name: "Home", Can: []string{"storage:change"}, Expires: week}, sure))
	no := errors.New("no")
	if err := w.ChangeToken(anna, tok.ID, Wish{Name: "Home", Can: []string{"storage:read"}, Expires: week.Add(time.Hour)}, func() error { return no }); asked != 1 || err != no {
		t.Error(asked, err)
	}
	wants(t, w.ChangeToken(anna, vt.ID, Wish{Name: "x", Can: []string{"storage:read"}, Expires: week}, sure), "unknown")
	must(t, w.SetPrograms(false))
	_, err = w.Token(key, "")
	wants(t, err, "forbidden")
	w.start(t)
	if w.Programs() {
		t.Error("it's switched on again by a restart")
	}
	must(t, w.SetPrograms(true))
	wants(t, w.DropToken(vera, tok.ID), "unknown")
	must(t, w.DropToken(anna, vt.ID))
	_, err = w.Token(vk, "192.0.2.7")
	wants(t, err, "sign-in")
	if b, _ := os.ReadFile(w.File); strings.Contains(string(b), key) {
		t.Error("the token itself is kept")
	}
	w.now = week
	_, err = w.Token(key, "192.0.2.7")
	wants(t, err, "sign-in")
}

// Many attempts at once get no further than one after another, and don't keep others out.
func TestFlood(t *testing.T) {
	w := open(t)
	var n, slow atomic.Int32
	var all sync.WaitGroup
	for range 60 {
		all.Add(1)
		go func() {
			defer all.Done()
			_, _, err := w.SignIn(Trial{Name: "anna", Password: "wrong", From: "10.0.0.66"})
			var f rest.Failure
			if errors.As(err, &f) && f.Code == "slow" {
				slow.Add(1)
			} else {
				n.Add(1)
			}
		}()
	}
	all.Wait()
	if n.Load() > 6 {
		t.Error(n.Load(), "were tried,", slow.Load(), "refused")
	}
	if len(w.queue) != 1 || w.queue[""] != 0 {
		t.Error(w.queue)
	}
	if _, _, err := w.in("anna", "correct horse", ""); err != nil {
		t.Error("the owner is kept out: ", err)
	}
	for i, a := range [][2]string{{"2001:db8:1:2::5", "2001:db8:1:2:ffff::1"}, {"2001:db8:1:2::5", "2001:db8:1:3::5"}, {"10.0.0.1", "10.0.0.2"}} {
		if (near(a[0]) == near(a[1])) != (i == 0) {
			t.Error(a)
		}
	}
}

// Sessions outlive a restart of the computer, which empties the folder in memory. The stick
// is written when someone signs in or out, and then at most once an hour.
func TestSessionsOnStick(t *testing.T) {
	w := open(t)
	run := t.TempDir()
	var saves atomic.Int32
	again := func() {
		w.Keeper = &Keeper{File: filepath.Join(w.dir, "access.toml"), Run: run, Idle: 12 * time.Hour, People: func() (*users.Manager, error) { return w.m, nil },
			Now: func() time.Time { return w.now }, Persist: func() error { saves.Add(1); return nil }}
		must(t, w.Load())
	}
	again()
	key, _, err := w.in("anna", "correct horse", "")
	must(t, err)
	if b, _ := os.ReadFile(filepath.Join(w.dir, "sessions.json")); len(b) == 0 || strings.Contains(string(b), key) {
		t.Fatal("the session isn't on the stick, or its key is")
	}
	for range 20 { // in use for 10 hours
		w.now = w.now.Add(30 * time.Minute)
		_, err = w.Session(key)
		must(t, err)
	}
	must(t, w.Flush())
	time.Sleep(50 * time.Millisecond) // the stick is written in the background
	if n := saves.Load(); n < 5 || n > 13 {
		t.Errorf("the stick was written %d times", n)
	}
	os.RemoveAll(run) // the computer is switched off
	run = t.TempDir()
	w.now = w.now.Add(11 * time.Hour)
	again()
	_, err = w.Session(key)
	must(t, err)
	w.now = w.now.Add(13 * time.Hour)
	_, err = w.Session(key)
	wants(t, err, "sign-in")
}
