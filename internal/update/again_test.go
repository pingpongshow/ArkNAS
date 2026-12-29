package update

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"arrayinspect/internal/bundle"
)

type noNames struct{ on bool }

func (n *noNames) RoundTrip(q *http.Request) (*http.Response, error) {
	if n.on {
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: &net.DNSError{Err: "server misbehaving", Name: q.URL.Hostname(), Server: "127.0.0.53:53"}}
	}
	return http.DefaultTransport.RoundTrip(q)
}

// After a start the name server may be missing for a while, as it can be a container here.
func TestLooksAgainSoon(t *testing.T) {
	man, sig, trust := signed(t, 20)
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		w.Write(map[bool][]byte{true: sig, false: man}[strings.HasSuffix(q.URL.Path, bundle.SigName)])
	}))
	defer web.Close()
	now, every, names := time.Unix(1e9, 0), 24*time.Hour, &noNames{on: true}
	m := &Manager{Client: &http.Client{Transport: names}, Now: func() time.Time { return now }, Every: func() time.Duration { return every }, From: func() string { return web.URL }, Trust: func() (bundle.Trust, error) { return trust, nil }, Run: func(_ context.Context, in io.Reader, a ...string) ([]byte, error) {
		if in != nil {
			io.Copy(io.Discard, in)
			return nil, errors.New("the stick is full")
		}
		return json.Marshal(Copies{Running: Copy{Version: "1.1", Build: 10}, Confirmed: true})
	}}
	ctx := context.Background()
	for i, wait := range []time.Duration{5, 10, 20, 40, 80, 160, 320, 640, 1280, 1440, 1440} { // minutes
		if !m.Due() {
			t.Fatal(i, "it isn't due")
		}
		err := m.Look(ctx)
		if err == nil || !strings.Contains(err.Error(), "can't look up 127.0.0.1. Check") || strings.Contains(err.Error(), "misbehaving") {
			t.Fatal(i, err)
		}
		next := now.Add(wait * time.Minute)
		if v, _ := m.View(ctx); v.Why != err.Error() || !v.Again.Equal(next) {
			t.Fatal(i, v.Why, v.Again, next)
		}
		if _, _, x := m.Looks(); !x.Equal(next) {
			t.Error(i, "the schedule says", x)
		}
		if now = next; m.Due() {
			t.Error(i, "it's due too early")
		}
		now = now.Add(time.Second)
	}
	if every = 0; m.Due() {
		t.Error("it looks although that is switched off")
	}
	if v, _ := m.View(ctx); !v.Again.IsZero() {
		t.Error("it promises to look although that is switched off")
	}
	every, names.on = 24*time.Hour, false
	if err := m.Look(ctx); err != nil {
		t.Fatal(err)
	}
	if v, _ := m.View(ctx); v.Found == nil || v.Why != "" || !v.Again.IsZero() || m.Due() {
		t.Errorf("%+v", v)
	}
	if now = now.Add(23 * time.Hour); m.Due() {
		t.Error("after a success it's asked for too often")
	}
	// Another failure isn't about looking.
	if m.File(ctx, strings.NewReader("x"), 1) == nil {
		t.Error("no error")
	}
	if v, _ := m.View(ctx); v.Why == "" || !v.Again.IsZero() {
		t.Errorf("%+v", v)
	}
}
