package unlock

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"arrayinspect/internal/luks"
)

type world struct {
	file    File
	bad     error
	plugged map[string]bool
	files   map[string][]byte // on sticks
	tokens  map[string][]byte // of the helper
	down    bool
	asked   int

	key     string // of the storage
	waiting []string
	open    []string
	opened  int
}

func (w *world) Load() (File, error) { return w.file, w.bad }
func (w *world) Store(f File) error {
	if w.bad != nil {
		return w.bad
	}
	w.file = f
	return nil
}
func (w *world) Sticks() (out []Stick, err error) {
	for v, in := range w.plugged {
		if in {
			s := Stick{Serial: "S" + v, Model: "Stick", Volume: v}
			if v == "BOOT" {
				s.Refuse = "it's the boot stick"
			}
			out = append(out, s)
		}
	}
	return out, nil
}
func (w *world) Present(v string) bool { return w.plugged[v] }
func (w *world) Read(u USB) ([]byte, error) {
	if !w.plugged[u.Volume] {
		return nil, ErrAway
	}
	if b := w.files[u.Volume+u.File]; b != nil {
		return b, nil
	}
	return nil, errors.New("no file")
}
func (w *world) Write(v, f string, b []byte) error { w.files[v+f] = bytes.Clone(b); return nil }
func (w *world) Erase(u USB) error {
	if !w.plugged[u.Volume] {
		return ErrAway
	}
	delete(w.files, u.Volume+u.File)
	return nil
}
func (w *world) Print(string) (string, error) {
	if w.down {
		return "", ErrAway
	}
	return "PRINT", nil
}
func (w *world) Wrap(_, _ string, b []byte) (string, error) {
	t := fmt.Sprint("token", len(w.tokens))
	w.tokens[t] = bytes.Clone(b)
	return t, nil
}
func (w *world) Unwrap(t string) ([]byte, error) {
	w.asked++
	if w.down {
		return nil, ErrAway
	}
	return w.tokens[t], nil
}
func (w *world) Waiting() []string { return w.waiting }
func (w *world) Opened() []string  { return w.open }
func (w *world) Try(k luks.Secret) (a, b []string, err error) {
	if string(k) == w.key {
		return []string{"disk 1"}, nil, nil
	}
	return nil, []string{"disk 1"}, nil
}
func (w *world) Unlock(k luks.Secret) error {
	if string(k) != w.key {
		return luks.ErrKey
	}
	w.opened++
	w.waiting = nil
	return nil
}

const phrase = "correct horse battery"

func start() (*world, *Keeper) {
	w := &world{plugged: map[string]bool{"AAAA": true, "BOOT": true}, files: map[string][]byte{}, tokens: map[string][]byte{}, key: phrase}
	return w, New(w, w)
}

func want(name string, f func(*Want)) Want {
	w := Want{Name: name, Key: luks.Secret(phrase), Again: luks.Secret(phrase)}
	f(&w)
	return w
}

func says(t *testing.T, err error, text string) {
	t.Helper()
	if text == "" && err != nil || text != "" && (err == nil || !strings.Contains(err.Error(), text)) {
		t.Errorf("want %q, got %v", text, err)
	}
}

// The page shows the fingerprint first, and sets the way up with what came back.
func TestHelper(t *testing.T) {
	w, k := start()
	for _, a := range []string{"", "192.168.1.20", "ftp://box", "http://", "http://me:pw@box", "http://box/?a=b"} {
		_, _, err := k.Helper(a)
		says(t, err, "looks like http://HOST")
	}
	at, print, err := k.Helper(" http://box:8080/ ")
	if err != nil || at != "http://box:8080" || print != "PRINT" {
		t.Fatal(at, print, err)
	}
	if len(w.file.Ways) > 0 || len(w.tokens) > 0 {
		t.Error("asking changed something")
	}
	_, err = k.Add(want("net", func(w *Want) { w.URL, w.Print = at, "OTHER" }))
	says(t, err, "its fingerprint is PRINT")
	if _, err = k.Add(want("net", func(w *Want) { w.URL, w.Print = at, print })); err != nil {
		t.Fatal(err)
	}
	w.down = true
	_, _, err = k.Helper(at)
	says(t, err, "can't be used")
}

func TestAdd(t *testing.T) {
	for what, x := range map[string]struct {
		f    func(*Want)
		says string
	}{
		"nothing":       {func(w *Want) {}, "choose a USB stick"},
		"only a pin":    {func(w *Want) { w.PIN = "12345" }, "could be guessed"},
		"no passphrase": {func(w *Want) { w.Stick, w.Key = "AAAA", nil }, "passphrase of the storage is needed"},
		"a key file":    {func(w *Want) { w.Stick, w.Key = "AAAA", luks.Secret("abc\x00defghi") }, "can't be typed"},
		"typed wrong":   {func(w *Want) { w.Stick, w.Again = "AAAA", luks.Secret("correct horse") }, "once more"},
		"wrong": {func(w *Want) {
			w.Stick, w.Key, w.Again = "AAAA", luks.Secret("another one"), luks.Secret("another one")
		}, "doesn't open anything"},
		"boot stick":  {func(w *Want) { w.Stick = "SBOOT" }, "it's the boot stick"},
		"absent":      {func(w *Want) { w.Stick = "SBBBB" }, "is plugged in"},
		"fingerprint": {func(w *Want) { w.URL, w.Print = "http://helper", "OTHER" }, "its fingerprint is PRINT"},
		"address":     {func(w *Want) { w.URL = "file:///etc" }, "looks like"},
		"user in it":  {func(w *Want) { w.URL = "http://a:b@helper" }, "looks like"},
		"short pin":   {func(w *Want) { w.Stick, w.PIN = "AAAA", "123" }, "too short"},
		"a stick":     {func(w *Want) { w.Stick = "saaaa" }, ""},
		"a helper":    {func(w *Want) { w.URL, w.Print = "http://helper:7500/", "PRINT" }, ""},
		"all of it":   {func(w *Want) { w.URL, w.Print, w.Stick, w.PIN = "http://helper", "PRINT", "AAAA", "1234" }, ""},
	} {
		t.Run(what, func(t *testing.T) {
			w, k := start()
			_, err := k.Add(want("x", x.f))
			says(t, err, x.says)
			if (len(w.file.Ways) == 1) != (x.says == "") || x.says != "" && len(w.files) > 0 {
				t.Error(w.file, w.files)
			}
			if len(w.file.Ways) > 0 && bytes.Contains(w.file.Ways[0].Keys[0], []byte(phrase)) {
				t.Error("the key is readable")
			}
		})
	}
	w, k := start()
	_, err := k.Add(want("No Way", func(w *Want) { w.Stick = "AAAA" }))
	says(t, err, "small letters")
	_, err = k.Add(want("a", func(w *Want) { w.Stick = "AAAA" }))
	says(t, err, "")
	_, err = k.Add(want("a", func(w *Want) { w.Stick = "AAAA" }))
	says(t, err, "already")
	w.bad = errors.New("stick is full")
	_, err = k.Add(want("b", func(w *Want) { w.Stick = "AAAA" }))
	says(t, err, "stick is full")
	if ws, _, _ := k.Ways(); len(ws) != 1 || len(w.files) != 1 {
		t.Error("something was left over", ws, len(w.files))
	}
	w.bad = nil
	if _, err := k.Remove("a"); err != nil || len(w.files) != 0 || len(w.file.Ways) != 0 {
		t.Error(err, w.files)
	}
	_, err = k.Remove("a")
	says(t, err, "no way named")
}

func TestUse(t *testing.T) {
	w, k := start()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	k.Now = func() time.Time { return now }
	add := func(n string, f func(*Want)) { _, err := k.Add(want(n, f)); says(t, err, "") }
	add("stick", func(w *Want) { w.Stick = "AAAA" })
	add("helper", func(w *Want) { w.URL, w.Print = "http://helper", "PRINT" })
	add("both", func(w *Want) { w.URL, w.Print, w.Stick, w.PIN = "http://helper", "PRINT", "AAAA", "1234" })
	only := func(ns ...string) { // a new start with some of the ways
		f := w.file
		f.Ways = slices.DeleteFunc(slices.Clone(f.Ways), func(x Way) bool { return !slices.Contains(ns, x.Name) })
		save := w.file
		w.file = f
		k = New(w, w)
		k.Now = func() time.Time { return now }
		w.file = save
		w.waiting, w.opened, w.asked = []string{"disk 1"}, 0, 0
	}
	tick := func() { k.Tick(); k.Wait() }

	only("stick")
	w.plugged["AAAA"] = false
	tick()
	if w.opened != 0 {
		t.Error("opened without its stick")
	}
	w.plugged["AAAA"] = true
	tick()
	if w.opened != 1 {
		t.Error("the stick didn't open it")
	}
	tick()
	if len(k.Alerts()) != 0 {
		t.Error(k.Alerts())
	}
	now = now.Add(leave)
	tick()
	if a := k.Alerts(); len(a) != 1 || !strings.Contains(a[0].Text, "still plugged in") {
		t.Error(a)
	}
	w.plugged["AAAA"] = false
	tick()
	if len(k.Alerts()) != 0 {
		t.Error(k.Alerts())
	}

	only("helper")
	w.down = true
	for range 20 {
		tick()
	}
	if w.opened != 0 || w.asked != 1 {
		t.Error("opened", w.opened, "asked", w.asked)
	}
	if a := k.Alerts(); len(a) != 1 || !strings.Contains(a[0].Text, "didn't help") {
		t.Error(a)
	}
	now = now.Add(again)
	w.down = false
	tick()
	if w.opened != 1 || len(k.Alerts()) != 0 {
		t.Error("the helper didn't open it", k.Alerts())
	}

	// Every part is needed, and the PIN is never tried by itself.
	w.plugged["AAAA"] = true
	only("both")
	tick()
	if w.opened != 0 || w.asked != 0 {
		t.Error("tried without the PIN")
	}
	says(t, k.Open(nil, ""), "PIN is needed")
	says(t, k.Open(nil, "1235"), "PIN is wrong")
	w.down = true
	says(t, k.Open(nil, "1234"), "didn't help")
	w.down, w.plugged["AAAA"] = false, false
	says(t, k.Open(nil, "1234"), "isn't plugged in")
	w.plugged["AAAA"] = true
	says(t, k.Open(nil, "1234"), "")
	says(t, k.Open(nil, "1234"), "nothing is waiting")

	// Another file on the stick, or another answer, opens nothing.
	only("stick")
	for n := range w.files {
		w.files[n] = random(32)
	}
	tick()
	if w.opened != 0 {
		t.Error("opened with a wrong file")
	}
	says(t, k.Open(nil, ""), "isn't the right one")

	// Several at once: the one that works is enough. And the passphrase always is.
	only("stick", "helper")
	tick()
	if w.opened != 1 {
		t.Error("the helper alone should do")
	}
	only()
	says(t, k.Open(nil, ""), "give the passphrase")
	says(t, k.Open(luks.Secret("wrong one"), ""), "doesn't open anything")
	says(t, k.Open(luks.Secret(phrase), ""), "")

	// The storage gets a new key. The old one still has to do until that has ended.
	only("helper", "stick", "both")
	says(t, k.Learn(luks.Secret("a new passphrase")), "")
	tick()
	if w.opened != 1 {
		t.Error("the old key was forgotten too early")
	}
	w.key, w.waiting = "a new passphrase", []string{"pool cache"}
	now = now.Add(time.Hour)
	tick()
	if w.opened != 2 {
		t.Error("the new key isn't known")
	}
	for i := range most + 2 {
		says(t, k.Learn(luks.Secret(fmt.Sprint("passphrase ", i))), "")
	}
	if ws, _, _ := k.Ways(); len(ws[0].Keys) != most {
		t.Error(len(ws[0].Keys))
	}
	w.key, w.waiting = "something else", []string{"pool cache"}
	says(t, k.Open(nil, ""), "stayed locked")
}

func TestBoxes(t *testing.T) {
	b, err := lock([]byte("secret"), []byte("text"), "a")
	says(t, err, "")
	for i := range b {
		c := bytes.Clone(b)
		c[i] ^= 1
		if _, err := open([]byte("secret"), c, "a"); err == nil {
			t.Fatal("a changed box was opened")
		}
	}
	if _, err := open([]byte("secret"), b, "b"); err == nil {
		t.Error("a box for something else was opened")
	}
	if _, err := open(nil, b[:10], "a"); err == nil {
		t.Error("a short box was opened")
	}
	if bytes.Equal(join([]byte("a"), []byte("bc")), join([]byte("ab"), []byte("c"))) {
		t.Error("parts can be mixed up")
	}
}
