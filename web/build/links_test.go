package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Links into Settings and Tools, in the pages and in what the services say, lead to a page that's there.
func TestLinks(t *testing.T) {
	b, err := os.ReadFile("../ui/src/places.tsx")
	if err != nil {
		t.Fatal(err)
	}
	first, rest, ok := strings.Cut(string(b), "export const tools")
	if !ok {
		t.Fatal("places.tsx has changed")
	}
	here, place := map[string]bool{}, regexp.MustCompile(`p\("([a-z]+)"`)
	for at, s := range map[string]string{"settings/": first, "tools/": rest} {
		for _, m := range place.FindAllStringSubmatch(s, -1) {
			here[at+m[1]] = true
		}
	}
	if len(here) < 40 {
		t.Fatal("only ", len(here), " pages were found")
	}
	link := regexp.MustCompile("[\"`(]/((settings|tools)/[a-z]+)\\b")
	for _, top := range []string{"../ui/src", "../../internal", "../../cmd"} {
		filepath.WalkDir(top, func(f string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || strings.HasSuffix(f, "_test.go") || filepath.Ext(f) != ".go" && filepath.Ext(f) != ".tsx" && filepath.Ext(f) != ".ts" {
				return err
			}
			b, err := os.ReadFile(f)
			for _, m := range link.FindAllStringSubmatch(string(b), -1) {
				if !here[m[1]] {
					t.Errorf("%s: /%s isn't a page", f, m[1])
				}
			}
			return err
		})
	}
}

// Every sign that a page asks for is drawn.
func TestSigns(t *testing.T) {
	b, err := os.ReadFile("../ui/src/icons.tsx")
	if err != nil {
		t.Fatal(err)
	}
	here := map[string]bool{}
	for _, m := range regexp.MustCompile(`(?m)^  ([a-z]+):`).FindAllStringSubmatch(string(b), -1) {
		here[m[1]] = true
	}
	fs, _ := filepath.Glob("../ui/src/*.tsx")
	for _, f := range fs {
		b, _ := os.ReadFile(f)
		for _, m := range regexp.MustCompile(`(?:icon=|<Icon name=)"([a-z]+)"`).FindAllStringSubmatch(string(b), -1) {
			if !here[m[1]] {
				t.Errorf("%s: there is no sign %q", filepath.Base(f), m[1])
			}
		}
	}
}
