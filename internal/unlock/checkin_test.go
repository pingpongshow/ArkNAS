package unlock

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// tange is the other side: it answers as TangE's docs/heartbeat.md says.
type tange struct {
	secret []byte
	nonce  string
	closed bool
	down   bool
	other  bool // somebody else answers
	forget bool // it was restarted after the challenge
	beats  int
}

const mine = "http://10.0.0.9/s/abcd2345"

func (g *tange) send(_ context.Context, at string, body []byte) (int, []byte, error) {
	if g.down {
		return 0, nil, errors.New("it doesn't answer")
	}
	if at == mine+"/hello" && body == nil {
		g.nonce = hex.EncodeToString(random(24))
		return 200, []byte(`{"nonce":"` + g.nonce + `"}`), nil
	}
	if at != mine+"/beat" {
		return 404, nil, nil
	}
	var x struct{ Nonce, Mine, Mac string }
	json.Unmarshal(body, &x)
	n := g.nonce
	g.nonce = ""
	if g.forget {
		g.forget = false
		return 403, nil, nil
	}
	if x.Nonce != n || x.Mac != mac(g.secret, "tange-here-1", "abcd2345", n, x.Mine) {
		return 403, nil, nil
	}
	g.beats++
	state, key := Open, g.secret
	if g.closed {
		state = Closed
	}
	if g.other {
		key = []byte("guess")
	}
	return 200, fmt.Appendf(nil, `{"state":%q,"mac":%q}`, state, mac(key, "tange-ok-1", "abcd2345", n, x.Mine, state)), nil
}

func paired2(t *testing.T) (*world, *Keeper, *tange, *time.Time) {
	t.Helper()
	w, k := start()
	g := &tange{secret: random(32)}
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	k.Now, k.Send = func() time.Time { return now }, g.send
	w.open = []string{"disk 1"}
	_, err := k.Add(want("tange", func(x *Want) {
		x.URL, x.Print, x.Secret = mine+"/", "PRINT", strings.ToUpper(hex.EncodeToString(g.secret))
	}))
	says(t, err, "")
	return w, k, g, &now
}

func TestCheckIn(t *testing.T) {
	g := &tange{secret: random(32)}
	try := func() (string, error) { return checkIn(t.Context(), g.send, mine, g.secret) }
	if s, err := try(); s != Open || err != nil {
		t.Error(s, err)
	}
	g.closed, g.forget = true, true
	if s, err := try(); s != Closed || err != nil {
		t.Error("after a restart between the two steps:", s, err)
	}
	g.other = true
	_, err := try()
	says(t, err, "isn't the helper")
	g.other = false
	_, err = checkIn(t.Context(), g.send, mine, random(32))
	says(t, err, "refuses")
	_, err = checkIn(t.Context(), g.send, "http://10.0.0.9/s/zzzz2345", g.secret)
	says(t, err, "doesn't know")
	_, err = checkIn(t.Context(), func(context.Context, string, []byte) (int, []byte, error) { return 200, []byte("<html>"), nil }, mine, g.secret)
	says(t, err, "isn't the helper")
}

func TestPaired(t *testing.T) {
	for at, is := range map[string]bool{mine: true, mine + "/": true, " " + mine + " ": true, "http://10.0.0.9": false, "http://10.0.0.9/s/ABCD2345": false, "http://10.0.0.9/s/abcd234": false, "http://10.0.0.9/s/abcd2341": false} {
		if Paired(at) != is {
			t.Error(at, !is)
		}
	}
}

func TestAddWithSecret(t *testing.T) {
	w, k := start()
	g := &tange{secret: random(32)}
	k.Send = g.send
	add := func(at, secret, bad string) {
		t.Helper()
		_, err := k.Add(want("x", func(x *Want) { x.URL, x.Print, x.Secret = at, "PRINT", secret }))
		says(t, err, bad)
	}
	add(mine, "", "heartbeat secret")
	add(mine, "abc", "64 digits")
	add("http://10.0.0.9", hex.EncodeToString(g.secret), "belongs to an address")
	add(mine, hex.EncodeToString(random(32)), "check-in with")
	if len(w.file.Ways) != 0 {
		t.Fatal("something was saved")
	}
	add(mine, hex.EncodeToString(g.secret), "")
	h := w.file.Ways[0].Helper
	if s := fmt.Sprintf("%x %s", h.Secret, h.Token); strings.Contains(s, hex.EncodeToString(g.secret)) {
		t.Error("the secret is readable on the boot stick")
	}
}

func TestRounds(t *testing.T) {
	_, k, g, now := paired2(t)
	g.beats = 0
	k.round(t.Context())
	*now = now.Add(30 * time.Second)
	k.round(t.Context())
	if c := k.CheckIns()["tange"]; g.beats != 1 || c.State != Open {
		t.Errorf("%d %+v", g.beats, c)
	}
	g.closed = true
	*now = now.Add(pulse)
	k.round(t.Context())
	if a := k.Alerts(); len(a) != 1 || !strings.Contains(a[0].Text, "approval") {
		t.Error(a)
	}
	g.closed, g.down = false, true
	*now = now.Add(pulse)
	k.round(t.Context())
	if a := k.Alerts(); len(a) != 0 {
		t.Error("told too early", a)
	}
	*now = now.Add(quiet)
	k.round(t.Context())
	if a := k.Alerts(); len(a) != 1 || !strings.Contains(a[0].Text, "Nothing was heard") || !strings.Contains(a[0].Do, "stays open") {
		t.Error(a)
	}
	g.down = false
	*now = now.Add(pulse)
	k.round(t.Context())
	if a := k.Alerts(); len(a) != 0 {
		t.Error(a)
	}
}

// After a restart, the secret can only be read with the helper's help.
func TestSealed(t *testing.T) {
	w, k, g, now := paired2(t)
	k2 := New(w, w)
	k2.Now, k2.Send = k.Now, g.send
	w.down, g.beats = true, 0
	k2.round(t.Context())
	if c := k2.CheckIns()["tange"]; c.State != Sealed || g.beats != 0 {
		t.Errorf("%+v", c)
	}
	*now = now.Add(quiet)
	if a := k2.Alerts(); len(a) != 1 || !strings.Contains(a[0].Text, "haven't begun") {
		t.Error(a)
	}
	w.down = false
	k2.round(t.Context())
	if c := k2.CheckIns()["tange"]; c.State != Open || g.beats != 1 {
		t.Errorf("%+v", c)
	}
	// Nothing is open and nothing was ever unlocked: it tells nothing.
	w.open = nil
	k3 := New(w, w)
	k3.Now, k3.Send = k.Now, g.send
	k3.round(t.Context())
	if c := k3.CheckIns()["tange"]; c.State != Resting || g.beats != 1 {
		t.Errorf("%+v", c)
	}
	// But a stopped array doesn't end them.
	*now = now.Add(pulse)
	k2.round(t.Context())
	if g.beats != 2 {
		t.Error("they ended with the array")
	}
}

func TestLock(t *testing.T) {
	w, k, g, now := paired2(t)
	var asked []bool
	holds, bad := "", error(nil)
	k.Lock = func(anyway bool, note func()) (string, error) {
		asked = append(asked, anyway)
		if holds == "" {
			note()
		}
		return holds, bad
	}
	run := func(d time.Duration) {
		for ; d > 0; d -= pulse {
			*now = now.Add(pulse)
			k.round(t.Context())
		}
	}
	says(t, k.SetLock("tange", 30, false), "doesn't answer now") // nothing was sent yet
	k.round(t.Context())
	says(t, k.SetLock("tange", 5, false), "choose")
	says(t, k.SetLock("nas", 30, false), "no way named")

	g.down = true // never is the start
	run(24 * time.Hour)
	if len(asked) != 0 {
		t.Fatal("it locks without being told to")
	}
	g.down = false
	run(pulse)
	says(t, k.SetLock("tange", 30, false), "")
	g.closed = true // an answer, even if it won't help
	run(2 * time.Hour)
	g.closed, g.down = false, true
	run(29 * time.Minute)
	if len(asked) != 0 {
		t.Fatal("too early")
	}
	if a := k.Alerts(); len(a) != 1 || !strings.Contains(a[0].Do, "restarts at") {
		t.Error(a)
	}
	says(t, k.SetLock("tange", 20, false), "doesn't answer now")
	says(t, k.SetLock("tange", 40, false), "")
	run(5 * time.Minute)
	if len(asked) != 0 {
		t.Fatal("more time was given")
	}
	holds = "a parity check"
	run(10 * time.Minute)
	if len(asked) == 0 || !w.file.Locked.IsZero() || k.CheckIns()["tange"].Holds != holds {
		t.Fatal(asked, w.file.Locked, k.CheckIns())
	}
	holds, bad, asked = "", errors.New("no"), nil
	run(9 * time.Minute)
	if len(asked) != 1 {
		t.Error("a failure is tried again at once:", len(asked))
	}
	bad, asked = nil, nil
	says(t, k.SetLock("tange", 40, true), "")
	run(20 * time.Minute)
	if !slices.Equal(asked, []bool{true}) || w.file.Locked.IsZero() {
		t.Error(asked, w.file.Locked)
	}
	k.Tick()
	if w.file.Locked.IsZero() {
		t.Error("the reason is forgotten before the restart")
	}

	// After the restart somebody opens it with the passphrase, and the helper is still away.
	k2 := New(w, w)
	k2.Now, k2.Send, k2.Lock = k.Now, g.send, k.Lock
	asked, w.open, w.waiting, w.down = nil, nil, []string{"disk 1"}, true
	k = k2
	if a := k.Alerts(); len(a) != 1 || !strings.Contains(a[0].Text, "nothing was heard from TangE") {
		t.Error(a)
	}
	says(t, k.Open([]byte(phrase), ""), "")
	w.open = []string{"disk 1"}
	k.Tick()
	if !w.file.Locked.IsZero() {
		t.Error("the reason stays")
	}
	run(3 * time.Hour)
	if len(asked) != 0 {
		t.Error("it locks again and again")
	}
}

// Opened with the passphrase while the helper is away, after the array was stopped.
func TestNoLockAfterOpening(t *testing.T) {
	w, k, g, now := paired2(t)
	n := 0
	k.Lock = func(bool, func()) (string, error) { n++; return "wait", nil }
	run := func(m int) {
		for range m {
			*now = now.Add(pulse)
			k.round(t.Context())
		}
	}
	run(1)
	says(t, k.SetLock("tange", 30, false), "")
	w.open, g.down = nil, true
	run(60)
	w.open = []string{"disk 1"}
	run(60)
	if n != 0 {
		t.Error("locked at once")
	}
	g.down = false
	run(1)
	g.down = true
	run(40)
	if n == 0 {
		t.Error("never locked")
	}
}

func TestEveryHelperHasToBeSilent(t *testing.T) {
	_, k, g, now := paired2(t)
	n := 0
	k.Lock = func(bool, func()) (string, error) { n++; return "wait", nil }
	f := k.file
	b := f.Ways[0]
	h := *b.Helper
	h.Lock = 10
	b.Name, b.Helper = "second", &h
	k.file.Ways = append(k.file.Ways, b)
	k.secrets["second"] = g.secret
	k.round(t.Context())
	says(t, k.SetLock("tange", 60, false), "")
	g.down = true
	for i := range 70 {
		*now = now.Add(pulse)
		if k.round(t.Context()); i < 58 && n > 0 {
			t.Fatal("one of them had time left")
		}
	}
	if n == 0 {
		t.Error("never")
	}
}
