package zfs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// fake is ZFS with datasets and snapshots, but without files.
type fake struct {
	sets  map[string]string // name: where
	snaps map[string]time.Time
	now   time.Time
	said  []string
	bad   error
	films string // which dataset is the first one for films
	held  map[string]bool
	shut  map[string]bool // encrypted, and locked or not
	uses  []Use
	open  []string
	key   string
	made  time.Time
	props map[string]string
	own   int
	ours  map[string]bool // made with the mark
}

func (f *fake) id(n string) string {
	if n == f.films {
		return "77"
	}
	return "1" + n
}

func (f *fake) run(_ context.Context, p string, a ...string) (string, error) {
	f.said = append(f.said, p+" "+strings.Join(a, " "))
	last := a[len(a)-1]
	var out []string
	switch {
	case a[0] == "get":
		return f.id(last) + "\n", nil
	case p == "zpool":
		return "fast\t/mnt\toff\nother\t/mnt/.arknas-look\ton\n", nil
	case a[0] == "list" && strings.Contains(strings.Join(a, " "), "filesystem,volume -o name "):
		for n := range f.sets {
			if n == last || strings.HasPrefix(n, last+"/") {
				out = append(out, n)
			}
		}
	case a[0] == "list" && slices.Contains(a, "filesystem,volume"):
		for n, w := range f.sets {
			crypt, state, root, form, up := "off", "-", "-", "none", "yes"
			if locked, ok := f.shut[n]; ok {
				crypt, state, root, form = "aes-256-gcm", "available", n, "passphrase"
				if locked {
					state, up = "unavailable", "no"
				}
			}
			out = append(out, strings.Join([]string{n, "filesystem", "900", "5000", fmt.Sprint(max(f.own, 500)), "400", up, w, "lz4", "1.50x", "0", "131072", crypt, state, f.id(n), root, form, "-", fmt.Sprint(f.made.Unix()), dash(f.props[n+" "+hide]), dash(f.props[n+" "+remind]), dash(f.props[n+" "+copied])}, "\t"))
		}
		slices.Sort(out)
	case a[0] == "list":
		type s struct {
			n string
			t time.Time
		}
		var all []s
		for n, t := range f.snaps {
			if d, _, _ := strings.Cut(n, "@"); d == last || !slices.Contains(a, "1") && strings.HasPrefix(d, last) {
				all = append(all, s{n, t})
			}
		}
		slices.SortFunc(all, func(a, b s) int { return a.t.Compare(b.t) })
		if slices.Contains(a, "-S") {
			slices.Reverse(all)
		}
		for _, x := range all {
			l := fmt.Sprintf("%s\t%d", x.n, x.t.Unix())
			if slices.Contains(a, "1") {
				l += "\t10\t500\t" + map[bool]string{false: "0", true: "2"}[f.held[x.n]] + "\t" + map[bool]string{false: "-", true: "yes"}[f.ours[x.n]]
			}
			out = append(out, l)
		}
	case a[0] == "snapshot":
		if f.bad != nil {
			return "", f.bad
		}
		names := a[1:]
		if a[1] == "-o" {
			names = a[3:]
		}
		for _, n := range names {
			f.snaps[n] = f.now
			if f.ours == nil {
				f.ours = map[string]bool{}
			}
			f.ours[n] = a[1] == "-o" && a[2] == Mark+"=yes"
		}
	case a[0] == "destroy" && strings.Contains(last, "@"):
		d, ns, _ := strings.Cut(last, "@")
		for _, n := range strings.Split(ns, ",") {
			delete(f.snaps, d+"@"+n)
		}
	case a[0] == "destroy":
		delete(f.sets, last)
	case a[0] == "rename":
		f.sets[last] = "/mnt/" + last
		delete(f.sets, a[1])
	case a[0] == "set":
		k, v, _ := strings.Cut(a[1], "=")
		f.props[last+" "+k] = v
	case a[0] == "inherit":
		delete(f.props, last+" "+a[1])
	case a[0] == "hold":
		f.held[last] = true
	case a[0] == "holds":
		return last + "\tarknas\tnow\n" + last + "\tother\tnow\n", nil
	case a[0] == "release" && a[1] == "other":
		delete(f.held, last)
	case a[0] == "unload-key":
		if f.bad != nil {
			return "", f.bad
		}
		f.shut[last] = true
	}
	return strings.Join(out, "\n"), nil
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func start(t *testing.T) (*Manager, *fake) {
	dir := t.TempDir()
	f := &fake{sets: map[string]string{"fast": "/mnt/fast", "fast/Films": "/mnt/fast/Films", "fast/Films/old": "/mnt/fast/Films/old", "fast/arknas-docker": "none", "fast/arknas-docker/a1": "none"}, snaps: map[string]time.Time{}, made: time.Unix(1e9, 0), props: map[string]string{}, held: map[string]bool{}, shut: map[string]bool{}, films: "fast/Films", now: time.Date(2026, 3, 1, 10, 30, 0, 0, time.Local)}
	m := &Manager{File: filepath.Join(dir, "snapshots.toml"), Root: "/mnt", Persist: func() error { return nil }, Log: func(string) {}, Run: f.run, Now: func() time.Time { return f.now },
		Uses: func(context.Context) ([]Use, error) { return f.uses, nil }, Files: func(string, bool, string) []string { return f.open },
		Keyed: func(_ context.Context, key []byte, _ string, a ...string) (string, error) {
			if f.said = append(f.said, "key "+strings.Join(a, " ")); a[0] == "load-key" {
				if string(key) != f.key {
					return "", errors.New("Key load error: Incorrect key provided for 'x'.")
				}
				f.shut[a[1]] = false
			}
			return "", nil
		}}
	if err := m.Load(); err != nil {
		t.Fatal(err)
	}
	return m, f
}

func TestLook(t *testing.T) {
	m, _ := start(t)
	ds, err := m.Look(context.Background())
	if err != nil || len(ds) != 5 || ds[1].Share != "Films" || ds[2].Share != "" || !ds[3].System || ds[0].Ratio != "1.50" {
		t.Fatalf("%+v %v", ds, err)
	}
}

func TestSchedule(t *testing.T) {
	m, f := start(t)
	ctx := context.Background()
	if err := m.Plan(context.Background(), "fast", &Rule{Hours: 3, Days: 2, Months: 2, Children: true}); err != nil {
		t.Fatal(err)
	}
	f.snaps["fast/Films@mine"] = f.now.Add(-time.Hour)
	end := f.now.Add(70 * 24 * time.Hour)
	for ; f.now.Before(end); f.now = f.now.Add(20 * time.Minute) {
		m.Tick(ctx)
	}
	by := map[string]int{}
	for n := range f.snaps {
		d, _, _ := strings.Cut(n, "@")
		by[d]++
	}
	// 3 hours, 2 days (the latest can't be one of the hours at this time of day), 2 months
	if by["fast"] != 7 || by["fast/Films"] != 8 || by["fast/Films/old"] != 7 || by["fast/arknas-docker"] != 0 || by["fast/arknas-docker/a1"] != 0 {
		t.Errorf("%v", by)
	}
	if _, ok := f.snaps["fast/Films@mine"]; !ok {
		t.Error("the schedule removed one that a person made")
	}
	// What was made is kept when the schedule ends, and a failed one removes nothing.
	n := len(f.snaps)
	f.bad = errors.New("out of space")
	m.Tick(ctx)
	f.now = f.now.Add(5 * time.Hour)
	m.Tick(ctx)
	if len(f.snaps) != n || m.Faults()["fast"] != "out of space" {
		t.Errorf("%d of %d, %v", len(f.snaps), n, m.Faults())
	}
	k := len(f.said)
	m.Tick(ctx)
	if len(f.said)-k > 3 { // only the look
		t.Errorf("it tries again at once: %v", f.said[k:])
	}
	if err := m.Plan(context.Background(), "fast", nil); err != nil || len(f.snaps) != n || len(m.Faults()) != 0 {
		t.Error(err)
	}
	f.bad = nil
	f.now = f.now.Add(24 * time.Hour)
	m.Tick(ctx)
	if len(f.snaps) != n {
		t.Error("a schedule that ended goes on")
	}
}

func TestClockBehind(t *testing.T) {
	m, f := start(t)
	m.Plan(context.Background(), "fast/Films", &Rule{Days: 2})
	f.snaps["fast/Films@auto-2026-03-05-0000"] = f.now.Add(96 * time.Hour)
	m.Tick(context.Background())
	if len(f.snaps) != 1 {
		t.Error("the clock is wrong, and it made one")
	}
}

func TestRules(t *testing.T) {
	m, f := start(t)
	ctx := context.Background()
	if err := m.Plan(context.Background(), "fast/Films", &Rule{Days: 5, Children: true}); err != nil {
		t.Fatal(err)
	}
	ds, _ := m.Look(ctx)
	if ds[2].From != "fast/Films" || ds[1].Rule == nil || ds[0].Rule != nil {
		t.Errorf("%+v", ds)
	}
	delete(f.sets, "fast/Films")
	f.sets["fast/Movies"], f.films = "/mnt/fast/Movies", "fast/Movies"
	if ds, err := m.Look(ctx); err != nil || ds[1].Rule != nil && ds[4].Rule == nil {
		t.Fatalf("%+v %v", ds, err)
	}
	again := &Manager{File: m.File, Run: f.run, Now: m.Now}
	if err := again.Load(); err != nil || again.rules["fast/Movies"].Days != 5 || len(again.rules) != 1 {
		t.Errorf("%v %v", again.rules, err)
	}
	for _, r := range []*Rule{{}, {Days: -1, Hours: 5}, {Hours: 100000}} {
		if m.Plan(context.Background(), "fast", r) == nil {
			t.Errorf("%+v is allowed", r)
		}
	}
	os.WriteFile(m.File, []byte("[datasets.\"a b/../c\"]\ndays=3\n[datasets.fast]\ndays=3\n"), 0o600)
	if err := m.Load(); err == nil || len(m.rules) != 1 {
		t.Errorf("%v %v", err, m.rules)
	}
}

func TestByHand(t *testing.T) {
	m, f := start(t)
	ctx := context.Background()
	for _, n := range []string{"a/b", "a@b", "", "-r", "a,b", "a%b", "auto-x", "ä", "x "} {
		if m.Take(ctx, "fast", n, false) == nil {
			t.Errorf("%q is allowed", n)
		}
	}
	if err := m.Take(ctx, "fast", "before", true); err != nil || len(f.snaps) != 3 {
		t.Errorf("%v %v", f.snaps, err)
	}
	f.now = f.now.Add(time.Hour)
	m.Take(ctx, "fast/Films", "after", false)
	if err := m.Back(ctx, "fast/Films@before", false); !errors.Is(err, ErrNewer) {
		t.Error(err)
	}
	if err := m.Back(ctx, "fast/Films@before", true); err != nil || f.said[len(f.said)-1] != "zfs rollback -r fast/Films@before" {
		t.Error(err, f.said[len(f.said)-1])
	}
	if err := m.Back(ctx, "fast/Films@after", false); err != nil || f.said[len(f.said)-1] != "zfs rollback fast/Films@after" {
		t.Error(err)
	}
	if err := m.Drop(ctx, []string{"fast/Films@before", "fast/Films@after", "fast@before"}); err != nil || len(f.snaps) != 1 {
		t.Errorf("%v %v", f.snaps, err)
	}
	for _, n := range []string{"fast", "fast/Films", "fast/arknas-docker/a1", "fast/arknas-docker", "other", "fast/none", "fast/Films@before", "-R"} {
		if m.Remove(ctx, n) == nil {
			t.Errorf("%s can be removed", n)
		}
	}
	if m.Drop(ctx, []string{"fast/arknas-docker/a1@x"}) == nil || m.Drop(ctx, []string{"fast/Films"}) == nil || m.Drop(ctx, []string{"fast@a,b"}) == nil || m.Drop(ctx, []string{"fast@a%b"}) == nil {
		t.Error("Docker's can be removed")
	}
	if err := m.Remove(ctx, "fast/Films/old"); err != nil || f.sets["fast/Films/old"] != "" {
		t.Error(err)
	}
	if err := m.Change(ctx, "fast/Films", Settings{Compression: "zstd", Quota: 1 << 30, Record: 1 << 20}); err != nil || f.said[len(f.said)-1] != "zfs set compression=zstd quota=1073741824 recordsize=1048576 fast/Films" {
		t.Error(err, f.said[len(f.said)-1])
	}
	for _, x := range []Settings{{Compression: "zstd; reboot"}, {Quota: 100}, {Record: 5000}, {Record: 2 << 20}} {
		if m.Change(ctx, "fast/Films", x) == nil {
			t.Errorf("%+v is allowed", x)
		}
	}
}

// In a trial, ArkNAS makes snapshots, but only removes its own: Unraid's schedule keeps its.
func TestTrialSnapshots(t *testing.T) {
	m, f := start(t)
	ctx := context.Background()
	m.Trial = func() bool { return true }
	f.snaps["fast/Films@autosnap_unraid"] = f.now.Add(-2 * time.Hour)
	f.snaps["fast/Films@auto-2026-01-01-0000"] = f.now.Add(-90 * 24 * time.Hour) // not ours, though it looks so
	if err := m.Take(ctx, "fast/Films", "mine", false); err != nil || !f.ours["fast/Films@mine"] {
		t.Fatal(err, f.said[len(f.said)-1])
	}
	if !slices.Contains(f.said, "zfs snapshot -o "+Mark+"=yes fast/Films@mine") {
		t.Error(f.said)
	}
	for _, n := range []string{"fast/Films@autosnap_unraid", "fast/Films@auto-2026-01-01-0000"} {
		if err := m.Drop(ctx, []string{n}); err == nil || !strings.Contains(err.Error(), "wasn't made by ArkNAS") {
			t.Error(n, err)
		}
		if err := m.Hold(ctx, []string{n}, true); err == nil {
			t.Error("held", n)
		}
	}
	if err := m.Back(ctx, "fast/Films@autosnap_unraid", true); err == nil {
		t.Error("back to one of Unraid")
	}
	f.now = f.now.Add(time.Hour)
	if err := m.Back(ctx, "fast/Films@mine", true); err != nil {
		t.Error(err)
	}
	f.snaps["fast/Films@later"] = f.now
	if err := m.Back(ctx, "fast/Films@mine", true); err == nil {
		t.Error("a newer one of Unraid would go")
	}
	delete(f.snaps, "fast/Films@later")
	// The schedule doesn't remove what it didn't make.
	if err := m.Plan(ctx, "fast/Films", &Rule{Hours: 1}); err != nil {
		t.Fatal(err)
	}
	for range 5 {
		f.now = f.now.Add(time.Hour)
		m.Tick(ctx)
	}
	if _, ok := f.snaps["fast/Films@auto-2026-01-01-0000"]; !ok {
		t.Error("the schedule removed one that it didn't make")
	}
	if err := m.Drop(ctx, []string{"fast/Films@mine"}); err != nil {
		t.Error(err)
	}
	if _, ok := f.snaps["fast/Films@autosnap_unraid"]; !ok {
		t.Error("gone")
	}
	m.Trial = nil
	if err := m.Drop(ctx, []string{"fast/Films@autosnap_unraid"}); err != nil {
		t.Error("after the trial", err)
	}
}
