package manage

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestProcessor(t *testing.T) {
	make := func(files map[string]string) processor {
		d := t.TempDir()
		for n, v := range files {
			os.MkdirAll(filepath.Dir(filepath.Join(d, n)), 0o755)
			if err := os.WriteFile(filepath.Join(d, n), []byte(v+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return processor(d)
	}
	for name, c := range map[string]struct {
		files       map[string]string
		modes       []string
		mode        string
		file, value string
		boost       string
		off         string
	}{
		"alone": {map[string]string{"cpufreq/policy0/scaling_available_governors": "performance powersave", "cpufreq/policy0/scaling_governor": "powersave", "cpufreq/policy0/energy_performance_preference": "balance_performance",
			"cpufreq/policy0/cpuinfo_max_freq": "5400000", "cpufreq/policy0/cpuinfo_min_freq": "800000", "cpufreq/policy0/scaling_cur_freq": "1200000", "intel_pstate/no_turbo": "0"},
			[]string{"saving", "balanced", "fast"}, "saving", "cpufreq/policy0/energy_performance_preference", "power", "intel_pstate/no_turbo", "1"},
		"told": {map[string]string{"cpufreq/policy0/scaling_available_governors": "ondemand performance schedutil", "cpufreq/policy0/scaling_governor": "ondemand", "cpufreq/boost": "1",
			"cpufreq/policy0/cpuinfo_max_freq": "5400000", "cpufreq/policy0/cpuinfo_min_freq": "800000", "cpufreq/policy0/scaling_cur_freq": "1200000"},
			[]string{"balanced", "fast"}, "balanced", "cpufreq/policy0/scaling_governor", "schedutil", "cpufreq/boost", "0"},
	} {
		p := make(c.files)
		x := p.look()
		if !slices.Equal(x.Modes, c.modes) || x.Most != 5400 || x.Least != 800 || !slices.Equal(x.Now, []int{1200}) || x.Boost == nil || !*x.Boost {
			t.Errorf("%s: %+v", name, x)
		}
		if err := p.set(c.mode, true); err != nil || p.text(c.file) != c.value || p.text(c.boost) != c.off {
			t.Errorf("%s: %v %s %s", name, err, p.text(c.file), p.text(c.boost))
		}
		if err := p.set("fast", false); err != nil || p.text("cpufreq/policy0/scaling_governor") != "performance" {
			t.Error(name, err)
		}
	}
	// The system's own choice has a name, and can be had again.
	q, file := make(map[string]string{"cpufreq/policy0/scaling_available_governors": "performance powersave", "cpufreq/policy0/scaling_governor": "powersave", "cpufreq/policy0/energy_performance_preference": "balance_power"}), filepath.Join(t.TempDir(), "was")
	if q.own(file) != "balanced" {
		t.Error("its own choice", q.own(file))
	}
	if err := q.choose("fast", false, file); err != nil || q.choice("cpufreq/policy0") == "powersave balance_power" || q.own(file) != "balanced" {
		t.Error("another one", err, q.choice("cpufreq/policy0"), q.own(file))
	}
	if err := q.choose("", false, file); err != nil || q.choice("cpufreq/policy0") != "powersave balance_power" {
		t.Error("and back", err, q.choice("cpufreq/policy0"))
	}
	p := make(nil)
	if x := p.look(); len(x.Modes) != 0 || x.Boost != nil || p.set("fast", true) != nil {
		t.Errorf("a machine without any switches: %+v", x)
	}
}

func TestMistake(t *testing.T) {
	if mistake("Load smb config files from x\nLoaded services file OK.\n", nil) != "" {
		t.Error("this one is right")
	}
	if mistake("Unknown parameter encountered: \"this is\"\nIgnoring unknown parameter \"this is\"\n", nil) == "" || mistake("", errors.New("exit 1")) == "" {
		t.Error("these are wrong")
	}
}

func TestListening(t *testing.T) {
	d := t.TempDir()
	os.WriteFile(d+"/tcp", []byte("  sl  local_address rem_address   st\n   0: 00000000:1F90 00000000:0000 0A 00000000:00000000\n   1: 0100007F:0050 0100007F:9999 01 0:0\n"), 0o644)
	os.WriteFile(d+"/udp6", []byte("  sl  local_address\n  9: 00000000000000000000000000000000:14E9 0:0000 07 0:0\n"), 0o644)
	if p := listening(d); len(p) != 2 || !p["tcp 8080"] || !p["udp 5353"] {
		t.Error(p)
	}
}
