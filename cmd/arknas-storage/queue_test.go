package main

import (
	"os"
	"path/filepath"
	"testing"

	"arrayinspect/internal/api"
)

func TestQueue(t *testing.T) {
	q := queue{t.TempDir(), map[string]string{}, map[string]bool{}}
	put := func(p, s string) {
		p = filepath.Join(q.sys, p)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(s+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for d, turns := range map[string]string{"sda": "1", "sdb": "0"} {
		put(d+"/queue/rotational", turns)
		put(d+"/queue/scheduler", "none [mq-deadline] bfq")
		put(d+"/queue/nr_requests", "64")
	}
	is := func(p, want string) {
		t.Helper()
		if got := now(filepath.Join(q.sys, p)); got != want {
			t.Errorf("%s is %q and not %q", p, got, want)
		}
	}
	q.set(api.Expert{Requests: 128, Order: "bfq"})
	is("sda/queue/scheduler", "bfq")
	is("sda/queue/nr_requests", "128")
	is("sdb/queue/scheduler", "mq-deadline")
	is("sdb/queue/nr_requests", "64")
	q.set(api.Expert{Requests: 256, Order: "kyber"}) // which this kernel doesn't have
	is("sda/queue/scheduler", "mq-deadline")
	is("sda/queue/nr_requests", "256")
	q.set(api.Expert{})
	is("sda/queue/nr_requests", "64")
	if len(q.was) != 0 {
		t.Error("something is left", q.was)
	}
}
