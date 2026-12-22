package update

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"arrayinspect/internal/bundle"
)

func signed(t *testing.T, build int64) (m, s []byte, trust bundle.Trust) {
	t.Helper()
	pub, root, _ := ed25519.GenerateKey(nil)
	rp, rel, _ := ed25519.GenerateKey(nil)
	x := bundle.Manifest{Product: "ArkNAS", Version: "1.2", Build: build, Notes: "Better", Files: map[string]bundle.File{}}
	for _, n := range bundle.Required {
		x.Files[n] = bundle.File{Size: 10, SHA256: strings.Repeat("ab", 32)}
	}
	m, _ = json.Marshal(x)
	s, err := bundle.Sign(m, rel, 1, bundle.Certify(root, 1, rp))
	if err != nil {
		t.Fatal(err)
	}
	return m, s, bundle.Trust{Root: pub, MinSerial: 1}
}

func TestUpdate(t *testing.T) {
	man, sig, trust := signed(t, 20)
	broken := false
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		switch q.URL.Path {
		case "/stable/manifest.json":
			w.Write(man)
			if broken {
				w.Write([]byte(" "))
			}
		case "/stable/manifest.sig":
			w.Write(sig)
		case "/stable/arknas-1.2-20.update":
			w.Write(make([]byte, 40))
		default:
			http.NotFound(w, q)
		}
	}))
	defer web.Close()
	var did []string
	var got int
	fail := error(nil)
	from := ""
	now := time.Unix(1e9, 0)
	c := Copies{Running: Copy{Version: "1.1", Build: 10}, Slot: "a", Confirmed: true}
	m := &Manager{Client: web.Client(), Now: func() time.Time { return now }, From: func() string { return from }, Trust: func() (bundle.Trust, error) { return trust, nil }, Run: func(_ context.Context, in io.Reader, a ...string) ([]byte, error) {
		if a[1] == "status" {
			b, _ := json.Marshal(c)
			return b, nil
		}
		did = append(did, strings.Join(a, " "))
		if in != nil {
			b, _ := io.ReadAll(in)
			got = len(b)
		}
		if a[1] == "install" && fail == nil { // it's on the stick now
			c.Other, c.Next = &Copy{Version: "1.2", Build: 20}, true
		}
		return nil, fail
	}}
	ctx := context.Background()
	if m.Due() || m.Look(ctx) == nil {
		t.Error("it looks without an address")
	}
	from, now = web.URL+"/stable/", now.Add(25*time.Hour)
	if !m.Due() || m.Fetch(ctx) == nil {
		t.Error("it isn't due, or loads what it hasn't found")
	}
	if err := m.Look(ctx); err != nil {
		t.Fatal(err)
	}
	v, err := m.View(ctx)
	if err != nil || v.Found == nil || v.Found.Build != 20 || v.Found.Notes != "Better" || v.Found.Bytes != 40 || v.Running.Build != 10 || m.Due() || m.New(10) == nil || m.New(20) != nil {
		t.Fatalf("%+v %v", v, err)
	}
	wait := func() (v View) {
		for range 200 {
			if v, _ = m.View(ctx); v.Busy == "" {
				return v
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("it never ends")
		return v
	}
	if err := m.Fetch(ctx); err != nil {
		t.Fatal(err)
	}
	if v := wait(); v.Why != "" || got != 40 || fmt.Sprint(did) != "[update install -]" {
		t.Error(v.Why, got, did)
	}
	if v := wait(); v.Found != nil || !v.Next {
		t.Error("it offers what is installed already")
	}
	fail = errors.New("it isn't signed")
	if err := m.File(ctx, strings.NewReader("nonsense"), 8); err == nil || wait().Why != "it isn't signed" || got != 8 {
		t.Error(err, got)
	}
	fail = nil
	if err := errors.Join(m.Back(ctx), m.Stay(ctx)); err != nil || did[len(did)-2] != "update rollback" || did[len(did)-1] != "update forget" {
		t.Error(err, did)
	}
	// What was changed on its way is never offered.
	broken = true
	if err := m.Look(ctx); err == nil || !strings.Contains(err.Error(), "trusted") {
		t.Error(err)
	}
	from = web.URL + "/elsewhere"
	if m.New(10) != nil || !m.Due() {
		t.Error("what was found at another address still counts")
	}
	for s, ok := range map[string]bool{"": true, "https://a.example/x": true, "http://10.0.0.1/": true, "ftp://a": false, "https://": false, "https://a?b": false, "https://u:p@a/": false, "x": false} {
		if (Valid(s) == nil) != ok {
			t.Error(s)
		}
	}
	if err := Said([]byte("Writing\narknas-system: it's old\n"), errors.New("exit 1")); err.Error() != "it's old" {
		t.Error(err)
	}
}
