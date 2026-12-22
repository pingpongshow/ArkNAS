package update

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHistory(t *testing.T) {
	ctx, d := context.Background(), t.TempDir()
	now := time.Date(2026, 12, 13, 20, 0, 0, 0, time.UTC)
	c := Copies{Running: Copy{Version: "1.1", Build: 10}, Confirmed: true}
	var did []string
	kept := ""
	fresh := func() *Manager {
		return &Manager{Book: filepath.Join(d, "updates.json"), Now: func() time.Time { return now }, From: func() string { return "" }, Settings: func() ([]byte, error) { return []byte("all"), nil }, Run: func(_ context.Context, in io.Reader, a ...string) ([]byte, error) {
			did = append(did, a[1])
			switch a[1] {
			case "status":
				return json.Marshal(c)
			case "keep":
				b, _ := io.ReadAll(in)
				kept = string(b)
			case "kept":
				return []byte(kept), nil
			}
			return nil, nil
		}}
	}
	m := fresh()
	m.Note(ctx)
	if v, err := m.View(ctx); err != nil || len(v.Past) != 1 || v.Past[0].What != "first" || !v.Since.Equal(now) {
		t.Fatalf("%+v %v", v, err)
	}
	if _, err := m.Kept(ctx); err == nil {
		t.Error("nothing was kept, and it doesn't say so")
	}
	// A new one is on trial: nothing is written until it's known to work.
	now = now.Add(time.Hour)
	m = fresh()
	c = Copies{Running: Copy{Version: "1.2", Build: 20}, Trial: true, Other: &Copy{Version: "1.1", Build: 10}}
	m.Note(ctx)
	if v, _ := m.View(ctx); len(v.Past) != 1 || !v.Since.IsZero() {
		t.Errorf("%+v", v)
	}
	c.Confirmed = true
	now = now.Add(time.Minute)
	m.Note(ctx)
	if v, _ := m.View(ctx); len(v.Past) != 2 || v.Past[0].What != "update" || v.Past[0].From != "1.1" || !v.Since.Equal(now) {
		t.Errorf("%+v", v)
	}
	// Going back keeps the settings first, and has a time for the restart.
	did = nil
	if err := m.Back(ctx); err != nil || strings.Join(did, " ") != "keep rollback" || kept != "all" {
		t.Error(did, err)
	}
	if m.Plan(ctx, now.Add(time.Hour)) == nil {
		t.Error("a restart was planned for nothing")
	}
	c.Next = true
	m.Changed() // as if the stick had been changed elsewhere
	if m.Plan(ctx, now.Add(-time.Hour)) == nil || m.Plan(ctx, now.Add(30*24*time.Hour)) == nil {
		t.Error("a strange time was taken")
	}
	if err := m.Plan(ctx, now.Add(time.Hour)); err != nil {
		t.Error(err)
	}
	if v, _ := m.View(ctx); !v.Restart.Equal(now.Add(time.Hour)) || m.Ripe(now) != "" || m.Ripe(now.Add(61*time.Minute)) != "now" || m.Ripe(now.Add(4*time.Hour)) != "late" {
		t.Errorf("%+v", v)
	}
	if err := m.Stay(ctx); err != nil || m.Ripe(now.Add(61*time.Minute)) != "" {
		t.Error("it restarts although it stays", err)
	}
	// One that didn't work says why, and is written down once.
	b, _ := json.Marshal(Failure{Build: 30, Why: "the array driver is missing", At: now})
	os.WriteFile(filepath.Join(d, FailedFile), b, 0o600)
	c = Copies{Running: Copy{Version: "1.2", Build: 20}, Confirmed: true, Failed: true, Other: &Copy{Version: "1.3", Build: 30}}
	for range 2 {
		m = fresh()
		m.Note(ctx)
	}
	if v, _ := m.View(ctx); len(v.Past) != 3 || v.Past[0].What != "failed" || v.Past[0].Why != "the array driver is missing" || v.Reason != v.Past[0].Why {
		t.Errorf("%+v", v)
	}
	c = Copies{Running: Copy{Version: "1.1", Build: 10}, Confirmed: true}
	m = fresh()
	m.Note(ctx)
	if v, _ := m.View(ctx); len(v.Past) != 4 || v.Past[0].What != "back" {
		t.Errorf("%+v", v)
	}
}

// The stick is mounted to be read, so it's read once, and again only after a change or an hour.
func TestCopiesHeld(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 21, 20, 0, 0, 0, time.UTC)
	c := Copies{Running: Copy{Version: "1.2", Build: 20}, Trial: true}
	reads := 0
	m := &Manager{Now: func() time.Time { return now }, From: func() string { return "" }, Run: func(_ context.Context, in io.Reader, a ...string) ([]byte, error) {
		if a[1] == "status" {
			reads++
			return json.Marshal(c)
		}
		return nil, nil
	}}
	look := func(want int, what string) {
		t.Helper()
		if _, err := m.View(ctx); err != nil || reads != want {
			t.Errorf("%s: %d reads, not %d (%v)", what, reads, want, err)
		}
	}
	look(1, "first")
	look(2, "on trial") // arknas-system confirms it, so it's read each time
	c.Confirmed = true
	look(3, "confirmed now")
	for range 10 {
		now = now.Add(15 * time.Second)
		look(3, "every 15 seconds")
	}
	if err := m.Stay(ctx); err != nil {
		t.Fatal(err)
	}
	look(4, "after a change")
	now = now.Add(held)
	look(5, "after an hour")
	c.Next = true
	m.Changed()
	if v, _ := m.View(ctx); reads != 6 || !v.Next {
		t.Errorf("%d reads, %+v", reads, v.Copies)
	}
}
