package manage

import (
	"context"
	"strings"
	"testing"
	"time"

	"arrayinspect/internal/notify"
	"arrayinspect/internal/spare"
)

func TestStartFacts(t *testing.T) {
	now := time.Now()
	for want, s := range map[string]*spare.State{
		"":                    {State: "same", Seen: now},
		"server:start spare":  {State: "absent", Takes: true, Name: "Stick", Seen: now.AddDate(0, -2, 0)},
		"server:start older":  {State: "newer"},
		"server:start failed": {State: "failed", Why: "it's full"},
		"server:start absent": {State: "absent", Seen: now.AddDate(0, 0, -31)},
	} {
		got := ""
		startFacts(StartDrive{Spare: s}, now, func(key string, _ notify.Level, title, text, do, page string) {
			got += key
			if title == "" || text == "" || page != "/tools/drive" {
				t.Error(key, title, text, page)
			}
		})
		if got != want {
			t.Errorf("%q instead of %q", got, want)
		}
	}
	startFacts(StartDrive{}, now, func(string, notify.Level, string, string, string, string) { t.Error("there is no spare") })
}

func TestSpareWork(t *testing.T) {
	said := make(chan string, 9)
	s := &Starter{Log: func(string) {}, Call: func(_ context.Context, say func(string), args ...string) error {
		said <- strings.Join(args, " ")
		if args[1] == "status" {
			say(`{"device":"sda","spare":{"name":"SSD","state":"same"}}`)
		}
		return nil
	}}
	ctx, now := context.Background(), time.Now()
	s.Same(ctx, now) // not at once
	s.Same(ctx, now.Add(3*time.Minute))
	s.Same(ctx, now.Add(4*time.Minute))
	if x := <-said; x != "start sync" || len(said) != 0 {
		t.Error(x, len(said))
	}
	if v, err := s.look(ctx); err != nil || v.Spare == nil || v.Spare.Name != "SSD" || <-said != "start status" {
		t.Errorf("%+v %v", v, err)
	}
	if err := s.begin(StartPlace{Device: "sdb", Model: "SSD"}, "spare", "anna"); err != nil {
		t.Fatal(err)
	}
	if x := <-said; x != "start copy sdb spare" {
		t.Error(x)
	}
}
