package appstore

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// A list puts its chosen programs first: among those to begin with, and in each kind.
func TestFeatured(t *testing.T) {
	app := func(title, kind string, good bool) []byte {
		return fmt.Appendf(nil, "title = %q\nkind = %q\nabout = \"x\"\ngood = %v\n[app]\nimage = \"example/%s:1\"\n", title, kind, good, strings.ToLower(title))
	}
	files := map[string][]byte{
		"apps/plex.toml":    app("Plex", "Media", true),
		"apps/marquee.toml": app("Marquee", "Media", true),
		"apps/jelly.toml":   app("Jelly", "Media", true),
		"apps/alpha.toml":   app("Alpha", "Media", false),
		"apps/zed.toml":     app("Zed", "Files", true),
		"featured.toml":     []byte("good = [\"marquee\", \"gone\", \"plex\"]\nlater = 1\n[kinds]\nMedia = [\"marquee\", \"alpha\"]\nToys = [\"zed\"]\n"),
	}
	use := func(files map[string][]byte) {
		t.Helper()
		c, err := readB(Ours, "", archive(t, files))
		if err != nil || len(c.skipped) > 0 {
			t.Fatal(err, c.skipped)
		}
		s := &Store{File: filepath.Join(t.TempDir(), "s.toml"), Dir: t.TempDir()}
		s.Load()
		s.state[Ours] = &state{got: c, here: true}
		s.mu.Lock()
		s.build()
		s.mu.Unlock()
	}
	names := func(w Want) string {
		v, err := List(Around{}, w)
		if err != nil {
			t.Fatal(err)
		}
		var l []string
		for _, i := range v.Apps {
			l = append(l, i.Name)
		}
		return strings.Join(l, " ")
	}
	use(files)
	for w, want := range map[*Want]string{
		{Good: true}:            "marquee plex jelly zed",
		{Kind: "Media"}:         "marquee alpha jelly plex",
		{}:                      "alpha jelly marquee plex zed",
		{Find: "e"}:             "marquee plex jelly zed alpha", // in their titles: the featured first, then by title
		{Find: "plex"}:          "plex",
		{Kind: "Files"}:         "zed",
		{Find: "z", Good: true}: "zed",
	} {
		if got := names(*w); got != want {
			t.Errorf("%+v: %s, not %s", *w, got, want)
		}
	}
	delete(files, "featured.toml") // a list without it
	use(files)
	if got := names(Want{Good: true}); got != "jelly marquee plex zed" {
		t.Error(got)
	}
	if got := names(Want{Kind: "Media"}); got != "jelly marquee plex alpha" {
		t.Error("those to begin with first in a kind", got)
	}
}
