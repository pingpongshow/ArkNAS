package cooling

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func board(t *testing.T) (Sys, func(string, string), func(string) string) {
	d := t.TempDir()
	put := func(f, s string) {
		f = filepath.Join(d, "class/hwmon", f)
		os.MkdirAll(filepath.Dir(f), 0o755)
		if err := os.WriteFile(f, []byte(s+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for f, s := range map[string]string{
		"hwmon0/name": "acpitz", "hwmon0/temp1_input": "27800",
		"hwmon1/name": "coretemp", "hwmon1/temp1_input": "41000", "hwmon1/temp1_label": "Package id 0", "hwmon1/temp1_crit": "100000",
		"hwmon2/name": "nct6798", "hwmon2/temp1_input": "33000", "hwmon2/temp1_label": "SYSTIN", "hwmon2/temp2_input": "-62000", "hwmon2/fan1_input": "0", "hwmon2/fan2_input": "900", "hwmon2/pwm2": "102", "hwmon2/pwm2_enable": "5", "hwmon2/pwm3": "255", "hwmon2/pwm3_enable": "1",
		"hwmon3/name": "nvme", "hwmon3/temp1_input": "50000",
	} {
		put(f, s)
	}
	return Sys(d), put, func(f string) string { return Sys(d).text(d, "class/hwmon", f) }
}

func TestLook(t *testing.T) {
	s, _, _ := board(t)
	ts, fs := s.Look()
	var l []string
	for _, x := range ts {
		l = append(l, x.Key+" "+x.Kind+" "+x.Name)
	}
	if x := strings.Join(l, ", "); x != "acpitz/temp1 board acpitz 1, coretemp/temp1 processor Package id 0, nct6798/temp1 board SYSTIN" || ts[1].High != 100 || *ts[1].Celsius != 41 {
		t.Error(x)
	}
	if len(fs) != 3 || fs[0].Can || fs[1].Key != "nct6798/pwm2" || *fs[1].RPM != 900 || fs[1].Percent != 40 || !fs[2].Can || fs[2].RPM != nil {
		t.Errorf("%+v", fs)
	}
	// A driver that only reads the chip: the fan is shown, but can't be set.
	os.Chmod(filepath.Join(string(s), "class/hwmon/hwmon2/pwm2"), 0o444)
	if _, fs = s.Look(); fs[1].Can || fs[1].Key != "nct6798/fan2" || fs[1].Percent != 40 {
		t.Errorf("read only: %+v", fs[1])
	}
}

func TestKeeper(t *testing.T) {
	s, put, get := board(t)
	warm, some, broken := 30.0, true, error(nil)
	k := &Keeper{Sys: s, Before: filepath.Join(t.TempDir(), "fans"), Drives: func() (float64, bool, error) { return warm, some, broken }}
	rs := []Rule{{Fan: "nct6798/pwm2", By: []string{Drives, "coretemp/temp1"}, Cool: 40, Warm: 60, Least: 20}, {Fan: "nct6798/pwm3", By: []string{Drives}, Cool: 30, Warm: 50, Least: 0}}
	if err := (Settings{Rules: rs}).Valid(); err != nil {
		t.Fatal(err)
	}
	is := func(what, want string) {
		t.Helper()
		if x := get("hwmon2/pwm2") + " " + get("hwmon2/pwm2_enable"); x != want {
			t.Errorf("%s: %s, not %s", what, x, want)
		}
	}
	k.Step(rs)
	is("the processor is a little warm", "61 1") // 24 %
	warm = 50
	k.Step(rs)
	is("a drive is warm", "153 1")
	warm = 49
	k.Step(rs)
	is("it's hardly cooler", "153 1")
	warm = 47.9
	k.Step(rs)
	is("it's cooler", "132 1")
	some = false
	k.Step(rs)
	is("all drives sleep", "61 1")
	broken = errors.New("no answer")
	k.Step(rs)
	is("nobody knows how warm the drives are", "255 1")
	broken = nil
	put("hwmon1/temp1_input", "0")
	k.Step(rs)
	is("the sensor is gone", "255 1")
	put("hwmon1/temp1_input", "41000")
	k.Step(rs)
	// Another one, after a crash, gives them back.
	k2 := &Keeper{Sys: s, Before: k.Before}
	if err := k2.Free(rs); err != nil {
		t.Fatal(err)
	}
	if x := get("hwmon2/pwm2_enable") + get("hwmon2/pwm3_enable") + get("hwmon2/pwm3"); x != "51255" {
		t.Error("they weren't given back:", x)
	}
	if err := k2.Free(rs); err != nil || get("hwmon2/pwm2_enable") != "5" {
		t.Error("a second time:", err)
	}
	for _, r := range []Rule{{Fan: "x", By: []string{Drives}, Cool: 30, Warm: 50}, {Fan: "../../x/pwm1", By: []string{Drives}, Cool: 30, Warm: 50}, {Fan: "a/pwm1", Cool: 30, Warm: 50}, {Fan: "a/pwm1", By: []string{Drives}, Cool: 30, Warm: 32}, {Fan: "a/pwm1", By: []string{Drives}, Cool: 30, Warm: 120}} {
		if (Settings{Rules: []Rule{r}}).Valid() == nil {
			t.Errorf("taken: %+v", r)
		}
	}
}
