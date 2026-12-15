package stick

import (
	"maps"
	"strings"
	"testing"
)

func TestOptions(t *testing.T) {
	for _, l := range []string{"", "nomodeset", "isolcpus=managed_irq,domain,2-5 arknas.hold=0000:01:00.0@10de:2882,0000:01:00.1@10de:22be pcie_aspm=off", "  a=b   c "} {
		b, err := formatLine(l)
		if err != nil || len(b) != EnvSize {
			t.Fatal(l, err)
		}
		if got, err := parseLine(b); err != nil || got != strings.Join(strings.Fields(l), " ") {
			t.Errorf("%q became %q %v", l, got, err)
		}
	}
	for _, l := range []string{"init=/bin/sh", "arknas.slot=b", "a;b", "a\\b", "x=$y", `x="a b"`, "a=b\nc=#", "systemd.unit=rescue.target", "ro", "a={", strings.Repeat("abcdefgh ", 110), "rd.break", "ä=1", "a'b"} {
		if _, err := formatLine(l); err == nil {
			t.Errorf("%q is allowed", l)
		}
	}
	for _, l := range []string{"rootwait", "rodata=on", "raid456.devices=1"} {
		if err := GoodOptions(l); err != nil {
			t.Error(err)
		}
	}
}

// menu does what the boot menu does with the state.
func menu(m map[string]string) (uses string, trial bool) {
	uses = m["opts"]
	if n := m["new"]; n == "a" || n == "b" || n == "none" {
		if m["newtries"] == "1" {
			m["newtries"] = "0"
			return n, true
		}
		m["new"], m["newbad"] = "", "1"
	}
	return uses, false
}

func TestOptionsState(t *testing.T) {
	m := map[string]string{"good": "b"}
	if o := OptionsFrom(m); o != (Options{}) {
		t.Fatal(o)
	}
	// Tried and works
	maps.Copy(m, Options{New: "a", Try: true}.env())
	if u, trial := menu(m); u != "a" || !trial {
		t.Fatal(u, trial)
	}
	maps.Copy(m, OptionsFrom(m).Confirm().env())
	if u, trial := menu(m); u != "a" || trial || OptionsFrom(m) != (Options{Used: "a"}) {
		t.Fatal(u, trial, m)
	}
	// Others don't work, so they are only used once
	if f := OptionsFrom(m).file(); f != "b" {
		t.Fatal(f)
	}
	maps.Copy(m, Options{Used: "a", New: "b", Try: true}.env())
	if u, _ := menu(m); u != "b" {
		t.Fatal(u)
	}
	for range 3 {
		if u, trial := menu(m); u != "a" || trial || !OptionsFrom(m).Bad {
			t.Fatal(u, trial, m)
		}
	}
	// A server that waits for its restart confirms nothing
	o := Options{Used: "a", New: "none", Try: true}
	if o.Confirm() != o {
		t.Fatal(o.Confirm())
	}
	maps.Copy(m, o.env())
	if u, trial := menu(m); u != "none" || !trial {
		t.Fatal(u)
	}
	maps.Copy(m, OptionsFrom(m).Confirm().env())
	if u, _ := menu(m); u != "" {
		t.Fatal(u)
	}
	if b := BootFrom(m); b.Good != "b" {
		t.Error("the copy was forgotten")
	}
	if e, err := FormatEnv(map[string]string{"good": "b", "next": "a", "bad": "a", "tries": "3", "opts": "a", "new": "none", "newtries": "1", "newbad": "1"}); err != nil || len(e) != EnvSize {
		t.Error(err)
	}
}
