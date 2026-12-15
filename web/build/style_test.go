package main

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// Two style sheets that give the same name a look of its own break pages that nobody was looking at.
func TestNames(t *testing.T) {
	note, media, rule, one := regexp.MustCompile(`(?s)/\*.*?\*/`), regexp.MustCompile(`@media[^{]*\{(?:[^{}]*\{[^{}]*\})*[^{}]*\}`), regexp.MustCompile(`([^{}]+)\{([^{}]*)\}`), regexp.MustCompile(`^\.[\w-]+$`)
	in := map[string][]string{}
	fs, _ := filepath.Glob("../ui/src/*.css")
	for _, f := range fs {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range rule.FindAllStringSubmatch(media.ReplaceAllString(note.ReplaceAllString(string(b), ""), ""), -1) {
			if !strings.Contains(m[2], "display") {
				continue // small additions are fine
			}
			for _, s := range strings.Split(m[1], ",") {
				if s = strings.TrimSpace(s); one.MatchString(s) && !slices.Contains(in[s], filepath.Base(f)) {
					in[s] = append(in[s], filepath.Base(f))
				}
			}
		}
	}
	for s, f := range in {
		if len(f) > 1 {
			t.Errorf("%s has a look of its own in %s", s, strings.Join(f, " and in "))
		}
	}
}
