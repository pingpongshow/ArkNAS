package speech

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// langs are all the languages there are files for.
func langs(t *testing.T) []string {
	es, err := files.ReadDir(".")
	if err != nil || len(es) < 3 {
		t.Fatal("the languages aren't there", err)
	}
	var out []string
	for _, e := range es {
		out = append(out, strings.TrimSuffix(e.Name(), ".json"))
	}
	return out
}

func holes(s string) []string { h := hole.FindAllString(s, -1); slices.Sort(h); return h }

// Every list has the same messages, and each translation the same changing parts as the original.
func TestLists(t *testing.T) {
	var first map[string]string
	for _, l := range langs(t) {
		b, err := files.ReadFile(l + ".json")
		if err != nil {
			t.Fatal(err)
		}
		m := map[string]string{}
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatal(l, err)
		}
		if first == nil {
			first = m
		}
		if len(m) != len(first) || len(m) < 1000 {
			t.Errorf("%s has %d messages, not %d", l, len(m), len(first))
		}
		for en, s := range m {
			if s == "" || !slices.Equal(holes(en), holes(s)) {
				t.Errorf("%s: %q is %q", l, en, s)
			}
			if _, ok := first[en]; !ok {
				t.Errorf("%s: %q is only here", l, en)
			}
		}
	}
}

func TestIn(t *testing.T) {
	for _, x := range [][3]string{
		{"de", "Docker doesn't run", "Docker läuft nicht"},
		{"de", "the name or password is wrong", "Name oder Passwort ist falsch"},
		{"de", "The name or password is wrong.", "Name oder Passwort ist falsch."},
		{"es", "there is no share films", "no existe el recurso compartido films"},
		{"fr", "ArkNAS 0.3.0 is available", "ArkNAS 0.3.0 est disponible"},
		{"de", "the mail server can't be reached: the address can't be used", "der Mailserver ist nicht erreichbar: die Adresse ist nicht benutzbar"},
		{"de", "nobody has translated this one", "nobody has translated this one"},
		{"en", "Docker doesn't run", "Docker doesn't run"},
		{"xx", "Docker doesn't run", "Docker doesn't run"},
		{"", "Docker doesn't run", "Docker doesn't run"},
	} {
		if got := In(x[0], x[1]); got != x[2] {
			t.Errorf("%s: %q gives %q, not %q", x[0], x[1], got, x[2])
		}
	}
}
