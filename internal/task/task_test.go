package task

import (
	"context"
	"errors"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func until(t *testing.T, f func() bool) {
	t.Helper()
	for range 500 {
		if f() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("it takes too long")
}

func TestTasks(t *testing.T) {
	file := filepath.Join(t.TempDir(), "tasks")
	ctx, stop := context.WithCancel(context.Background())
	r := &Runner{File: file, Most: 2}
	go1 := make(chan bool)
	var runs atomic.Int32
	work := func(ctx context.Context, x Task, step Step) error {
		runs.Add(1)
		step("working", 1, 2)
		select {
		case <-go1:
		case <-ctx.Done():
			return ctx.Err()
		}
		if string(x.Args) == `"bad"` {
			return errors.New("broken")
		}
		return nil
	}
	r.Handle("k", work)
	r.Start(ctx)
	a, _ := r.Add("k", "x", "anna", "good")
	b, _ := r.Add("k", "x", "anna", "bad") // about the same, so it waits
	if c, _ := r.Add("k", "x", "anna", "bad"); c.ID != b.ID {
		t.Error("the same task waits twice")
	}
	if _, err := r.Add("other", "x", "", nil); err == nil {
		t.Error("nobody does this")
	}
	until(t, func() bool { x, _ := r.Get(a.ID); return x.State == Running && x.Text == "working" })
	if x, _ := r.Get(b.ID); x.State != Waiting || x.Args != nil {
		t.Error(x)
	}
	go1 <- true
	until(t, func() bool { x, _ := r.Get(b.ID); return x.State == Running })
	if x, _ := r.Get(a.ID); x.State != Done {
		t.Error(x)
	}
	// The service is restarted in the middle of b.
	stop()
	r.Wait()
	ctx, stop = context.WithCancel(context.Background())
	defer stop()
	r = &Runner{File: file}
	r.Handle("k", work)
	r.Start(ctx)
	until(t, func() bool { x, _ := r.Get(b.ID); return x.State == Running && x.Tries == 1 })
	go1 <- true
	until(t, func() bool { x, _ := r.Get(b.ID); return x.State == Failed && x.Error == "broken" })
	c, _ := r.Add("k", "y", "", 1)
	if c.ID == a.ID || c.ID == b.ID {
		t.Error("a number is used twice")
	}
	until(t, func() bool { x, _ := r.Get(c.ID); return x.State == Running })
	if err := r.Cancel(c.ID); err != nil {
		t.Error(err)
	}
	until(t, func() bool { x, _ := r.Get(c.ID); return x.State == Cancelled })
	if r.Cancel(c.ID) == nil || r.Cancel("77") == nil {
		t.Error("cancelled twice")
	}
	if runs.Load() != 4 {
		t.Error(runs.Load())
	}
}
