package bootopt

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

var four = []Core{{Threads: []int{0, 4}}, {Threads: []int{1, 5}}, {Threads: []int{2, 6}}, {Threads: []int{3, 7}}}

func TestLine(t *testing.T) {
	gpu, sound := Held{"0000:01:00.0", "10de:2882"}, Held{"0000:01:00.1", "10de:22be"}
	for _, c := range []struct {
		s    Settings
		want string // empty is a mistake
	}{
		{Settings{Use: []string{"steady-cpu"}}, "processor.max_cstate=1 rcu_nocbs=0-7"},
		{Settings{Cores: "2,3,6-7"}, "isolcpus=managed_irq,domain,2-3,6-7"},
		{Settings{Devices: []Held{sound, gpu, gpu}}, "arknas.hold=0000:01:00.0@10de:2882,0000:01:00.1@10de:22be initcall_blacklist=sysfb_init"},
		{Settings{Devices: []Held{sound}, More: "quiet  a.b=1"}, "arknas.hold=0000:01:00.1@10de:22be quiet a.b=1"},
		{Settings{Off: []string{"nouveau", "joydev", "nouveau"}, Params: []Param{{"mpt3sas", "max_queue", "64"}}, More: "quiet"}, "module_blacklist=joydev,nouveau mpt3sas.max_queue=64 quiet"},
		{Settings{Off: []string{"a b"}}, ""},
		{Settings{Params: []Param{{"a", "b", "c d"}}}, ""},
		{Settings{Params: []Param{{"arknas.x", "b", "c"}}}, ""},
		{Settings{Params: []Param{{"a", "b", ""}}}, ""},
		{Settings{Cores: "2"}, ""},
		{Settings{Cores: "0,4"}, ""},
		{Settings{Cores: "8"}, ""},
		{Settings{Cores: "1-x"}, ""},
		{Settings{Use: []string{"nothing"}}, ""},
		{Settings{More: "arknas.hold=x"}, ""},
		{Settings{More: "init=/bin/sh"}, ""},
		{Settings{Devices: []Held{{"01:00.0", "10de:2882"}}}, ""},
		{Settings{Devices: []Held{{"0000:01:00.0", "10de:2882 x"}}}, ""},
	} {
		got, err := c.s.Line(four, func(at string) bool { return at == gpu.At })
		if got != c.want && c.want != "" || (err == nil) != (c.want != "") {
			t.Errorf("%+v: %q %v", c.s, got, err)
		}
	}
	if _, err := (Settings{Cores: "1-3,5-7,0,4"}).Line(four, nil); err == nil {
		t.Error("nothing is left for the server")
	}
}

func TestList(t *testing.T) {
	for in, want := range map[string]string{"": "", "3": "3", "1-2,3, 7": "1-3,7", "5,4,4": "4-5"} {
		if ts, err := Threads(in); err != nil || List(ts) != want {
			t.Errorf("%q: %v %v", in, ts, err)
		}
	}
}

func TestManager(t *testing.T) {
	d := t.TempDir()
	put := func(f, s string) {
		os.MkdirAll(filepath.Dir(filepath.Join(d, f)), 0o755)
		os.WriteFile(filepath.Join(d, f), []byte(s), 0o644)
	}
	for n, sib := range map[string]string{"0": "0-1", "1": "0-1", "2": "2-3", "3": "2-3", "4": "4", "5": "5"} {
		put("sys/devices/system/cpu/cpu"+n+"/topology/thread_siblings_list", sib+"\n")
		f := "5000000"
		if n > "3" {
			f = "3800000"
		}
		put("sys/devices/system/cpu/cpu"+n+"/cpufreq/cpuinfo_max_freq", f)
	}
	put("sys/devices/system/cpu/cpufreq/x", "")
	put("cmdline", "BOOT_IMAGE=/vmlinuz arknas.slot=a panic=10 arknas.opts=0 nomodeset\n")
	answer, said := `{"used":"nomodeset"}`, ""
	var bad error
	m := &Manager{File: d + "/boot.toml", Sys: d + "/sys", Cmdline: d + "/cmdline", Persist: func() error { return nil }, Run: func(_ context.Context, a ...string) ([]byte, error) {
		said = strings.Join(a, " ")
		return []byte(answer), bad
	}}
	if err := m.Load(); err != nil {
		t.Fatal(err)
	}
	c := m.Cores()
	if len(c) != 4 || len(c[1].Threads) != 2 || c[1].Threads[0] != 2 || c[0].Slow || !c[3].Slow {
		t.Fatalf("%+v", c)
	}
	if v := m.See(context.Background()); v.State != "other" || v.Running != "nomodeset" {
		t.Errorf("%+v", v)
	}
	if err := m.Set(context.Background(), Settings{Use: []string{"no-picture", "no-picture"}}); err != nil || said != "options try nomodeset" {
		t.Error(err, said)
	}
	if v := m.See(context.Background()); v.State != "" {
		t.Errorf("%+v", v)
	}
	for a, want := range map[string]string{`{"used":"","next":"nomodeset"}`: "waiting", `{"used":"","next":"nomodeset","trial":true}`: "trial", `{"used":"","failed":true}`: "failed", `{"used":""}`: "other"} {
		answer, m.state = a, nil
		if v := m.See(context.Background()); v.State != want {
			t.Errorf("%s: %q", a, v.State)
		}
	}
	// What the stick didn't take isn't kept either.
	bad = errors.New("the stick is gone")
	if m.Set(context.Background(), Settings{Cores: "2-3"}) == nil || m.s.Cores != "" {
		t.Error("kept")
	}
	m.state = nil
	if v := m.See(context.Background()); v.Why != "the stick is gone" {
		t.Errorf("%+v", v)
	}
	answer, bad, m.state = `{"used":""}`, nil, nil // the one before can be any of them
	m.See(context.Background())
	said = ""
	if m.See(context.Background()); said != "" {
		t.Error("it looks at the drives again and again")
	}
	// Other options one by one, with what they're for.
	if err := m.Set(context.Background(), Settings{Own: []Own{{" a=1  b=2 ", "for  the card"}, {"c", ""}, {"", ""}}}); err != nil || said != "options try a=1 b=2 c" {
		t.Error(err, said)
	}
	answer, m.state = `{"used":"","next":"a=1 b=2 c","menu":{"wait_seconds":5,"usual":"safe"}}`, nil
	v := m.See(context.Background())
	if v.Settings.More != "a=1 b=2 c" || len(v.Settings.Own) != 2 || v.Settings.Own[0] != (Own{"a=1 b=2", "for the card"}) || v.Former == nil || len(v.Former.Use) != 1 || v.Coming != "a=1 b=2 c" || v.Menu == nil || v.Menu.Wait != 5 {
		t.Errorf("%+v", v)
	}
	if m.Set(context.Background(), Settings{Own: []Own{{"", "what for"}}}) == nil {
		t.Error("a note without an option")
	}
	if l, err := m.Try(Settings{More: "x=1"}); err != nil || l != "x=1" {
		t.Error(l, err)
	}
	for _, x := range []Menu{{Wait: 0}, {Wait: 601}, {Wait: 5, Usual: "x"}} {
		if m.SetMenu(context.Background(), x) == nil {
			t.Error(x, "is accepted")
		}
	}
	if err := m.SetMenu(context.Background(), Menu{Wait: 10}); err != nil || said != "options menu 10 normal" {
		t.Error(err, said)
	}
	// This one is only for boards that need it.
	has := func() bool {
		return slices.ContainsFunc(m.See(context.Background()).Options, func(o Option) bool { return o.Key == Unsafe })
	}
	put("sys/class/iommu/dmar0/intel-iommu/ecap", "f020df\n")
	if has() || m.Set(context.Background(), Settings{Use: []string{Unsafe}}) == nil {
		t.Error("it's offered without need")
	}
	put("sys/class/iommu/dmar0/intel-iommu/ecap", "f020d7\n")
	if !has() {
		t.Error("it isn't offered")
	}
	// From the time before there was a list.
	os.WriteFile(m.File, []byte("use = [\"no-picture\"]\nmore = \"y=1 z\"\ncores = \"\"\n"), 0o600)
	again := &Manager{File: m.File}
	if err := again.Load(); err != nil || len(again.s.Use) != 1 || len(again.s.Own) != 1 || again.s.Own[0].Words != "y=1 z" || again.old == nil {
		t.Error(err, again.s)
	}
}
