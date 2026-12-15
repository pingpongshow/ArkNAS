package zfs

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestRename(t *testing.T) {
	m, f := start(t)
	ctx := context.Background()
	f.sets["fast/Films/old/deep"] = "/mnt/fast/Films/old/deep"
	for _, d := range []string{"fast/Films/old", "fast/Films/old/deep"} {
		if err := m.Plan(ctx, d, &Rule{Days: 3}); err != nil {
			t.Fatal(err)
		}
	}
	no := func(name, to, why string) {
		t.Helper()
		if err := m.Rename(ctx, name, to); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%s: %v", name, err)
		}
	}
	no("fast", "slow", "whole pool")
	no("fast/Films", "Movies", "share")
	no("fast/arknas-docker", "x", "Docker")
	no("fast/Films/old", "../x", "letters")
	for _, p := range []string{"/mnt/fast/Films/old", "/mnt/user/Films/old/in", "/mnt/fast/Films/old/deep/x"} {
		f.uses = []Use{{"the container web", p, false}}
		no("fast/Films/old", "new", "the container web")
	}
	f.uses = []Use{{"a", "/mnt/user/Films", true}, {"b", "/mnt/user/Films/older", true}}
	f.open = []string{"/mnt/user/Films/old/one.mkv"}
	no("fast/Films/old", "new", "one.mkv")
	f.open = nil
	m.now = "fast/Films/old/folder"
	no("fast/Films/old", "new", "being turned")
	m.now = ""
	if err := m.Rename(ctx, "fast/Films/old", "new"); err != nil {
		t.Fatal(err)
	}
	if m.rules["fast/Films/new"].Days != 3 || m.rules["fast/Films/new/deep"].Days != 3 || len(m.rules) != 2 {
		t.Error("the schedules didn't follow", m.rules)
	}
}

func TestHold(t *testing.T) {
	m, f := start(t)
	ctx := context.Background()
	s := "fast/Films@one"
	f.snaps[s] = f.now
	if err := m.Hold(ctx, []string{s}, true); err != nil || !f.held[s] {
		t.Fatal(err)
	}
	if ss, err := m.Snapshots(ctx, "fast/Films"); err != nil || !ss[0].Held {
		t.Error(ss, err)
	}
	if err := m.Hold(ctx, []string{s}, false); err != nil || f.held[s] {
		t.Error("also what another program holds", err)
	}
	if err := m.Hold(ctx, []string{"fast/Films@two"}, true); err == nil {
		t.Error("one that isn't there")
	}
	if err := m.Clone(ctx, s, "other", "x"); err == nil {
		t.Error("to another pool")
	}
	if err := m.Clone(ctx, s, "fast/Films", "copy"); err != nil || f.said[len(f.said)-1] != "zfs clone fast/Films@one fast/Films/copy" {
		t.Error(err, f.said[len(f.said)-1])
	}
	if err := m.Promote(ctx, "fast/Films"); err == nil {
		t.Error("it depends on nothing")
	}
}

func TestLock(t *testing.T) {
	m, f := start(t)
	ctx := context.Background()
	if err := m.Lock(ctx, "fast/Films/old"); err == nil {
		t.Error("it isn't encrypted")
	}
	f.shut["fast/Films/old"], f.shut["fast/Films"], f.key = false, false, "long enough"
	if err := m.Lock(ctx, "fast/Films"); err == nil || !strings.Contains(err.Error(), "share") {
		t.Error(err)
	}
	f.uses = []Use{{"the machine x", "/mnt/user/Films/old/x.img", false}}
	if err := m.Lock(ctx, "fast/Films/old"); err == nil {
		t.Error("a machine has its disk there")
	}
	f.uses = nil
	f.bad = errors.New("Key unload error: 'fast/Films/old' is busy.")
	if err := m.Lock(ctx, "fast/Films/old"); err == nil || !strings.Contains(err.Error(), "still uses") || f.said[len(f.said)-1] != "zfs mount fast/Films/old" {
		t.Error("it isn't mounted again:", err, f.said[len(f.said)-1])
	}
	f.bad = nil
	if err := m.Lock(ctx, "fast/Films/old"); err != nil || !f.shut["fast/Films/old"] {
		t.Fatal(err)
	}
	if err := m.Unlock(ctx, "fast/Films/old", []byte("wrong one")); !errors.Is(err, ErrKey) {
		t.Error(err)
	}
	if err := m.Unlock(ctx, "fast/Films/old", []byte(f.key)); err != nil || f.shut["fast/Films/old"] {
		t.Error(err)
	}
	if err := m.Make(ctx, "fast", "x", Settings{}, "long enough"); err == nil {
		t.Error("a share that is locked after each start")
	}
	if slices.ContainsFunc(f.said, func(s string) bool { return strings.Contains(s, "long enough") }) {
		t.Error("the password is in the list of programs")
	}
}

func TestLeave(t *testing.T) {
	m, _ := start(t)
	ctx, over, err := m.begin(context.Background(), "fast/Films/x")
	if err != nil {
		t.Fatal(err)
	}
	go func() { <-ctx.Done(); over() }()
	back, err := m.Leave()
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.begin(context.Background(), "fast/Films/x"); !errors.Is(err, errHeld) {
		t.Error("it begins while storage is being closed")
	}
	back()
	if _, over, err := m.begin(context.Background(), "fast/Films/x"); err != nil {
		t.Error(err)
	} else {
		over()
	}
}

func TestChoices(t *testing.T) {
	m, f := start(t)
	ctx := context.Background()
	look := func(name string) Dataset {
		t.Helper()
		d, err := m.find(ctx, name)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	if look("fast").Alone != 0 {
		t.Error("a pool that has just come is blamed for what was before")
	}
	f.now = f.now.Add(40 * 24 * time.Hour)
	if look("fast/Films").Alone != 0 {
		t.Error("there is nothing in it")
	}
	f.own = 5 << 20
	if n := look("fast/Films").Alone; n != 40 {
		t.Error(n)
	}
	f.snaps["fast/Films@x"] = f.now.Add(-31 * 24 * time.Hour)
	if n := look("fast/Films").Alone; n != 31 {
		t.Error(n)
	}
	if err := m.Remind(ctx, "fast/Films", 31); err != nil || look("fast/Films").Alone != 0 {
		t.Error("its own limit", err)
	}
	if err := m.Remind(ctx, "fast/Films", -1); err != nil || look("fast/Films").Alone == 0 || look("fast/Films").Remind != nil {
		t.Error("as for all again", err)
	}
	if err := m.Hide(ctx, "fast/Films", true); err != nil || !look("fast/Films").Hidden || look("fast/Films").Alone != 0 {
		t.Error(err)
	}
	if err := m.Hide(ctx, "fast/Films", false); err != nil || look("fast/Films").Hidden {
		t.Error(err)
	}
	if err := m.Choose(Choices{Begin: "auto-x"}); err == nil {
		t.Error("names of the schedule")
	}
	if err := m.Choose(Choices{Begin: "by hand ", Days: 0}); err != nil || look("fast/Films").Alone != 0 {
		t.Error(err)
	}
	was := m.known
	if err := m.Load(); err != nil || m.like.Begin != "by hand " || len(m.known) != 1 || !m.known["1fast"].Equal(was["1fast"]) {
		t.Error(err, m.like, m.known)
	}
}
