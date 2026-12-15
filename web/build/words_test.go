package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestWords(t *testing.T) {
	n := filepath.Join(t.TempDir(), "x.tsx")
	code := `const name = "Films", list: [string, string][] = [["docker", "Docker containers"]];
export const A = ({ n, c }) => <p class="soft wide" title="A title">Open {c} and {n} disk{n === 1 ? "" : "s"}. <b>Now</b> it's {name === "Other" ? "good" : "bad"}</p>;
export const B = p => <><svg viewBox="0 0 1 1" /> {p.x && <i>part</i>}The rest {` + "`${p.y} of ${p.z}`" + `}</>;
export const go = x => call("POST", "/a/b", { do: "disk format", text: ` + "`Remove ${x}?`" + ` }), key = e => e.key === "Escape" || /a"b\//.test(e.key);
export const plan = can("disk add") && ["Add a disk …", () => can("parity check")];
`
	if err := os.WriteFile(n, []byte(code), 0o644); err != nil {
		t.Fatal(err)
	}
	all := map[string]bool{}
	out, err := translatable(n, all)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for k := range all {
		got = append(got, k)
	}
	slices.Sort(got)
	want := []string{"A title", "Add a disk …", "Docker containers", "Films", "Now", "Open {0} and {1} disk. {2} it's bad", "Open {0} and {1} disk. {2} it's good", "Open {0} and {1} disks. {2} it's bad", "Open {0} and {1} disks. {2} it's good", "Remove {0}?", "The rest {0} of {1}", "part"}
	if !slices.Equal(got, want) {
		t.Errorf("texts:\n%s\ninstead of\n%s\nin\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"), out)
	}
	for _, s := range []string{`"docker"`, `do: "disk format"`, `can("disk add")`, `can("parity check")`, `=== "Escape"`, `=== "Other"`, `class: "soft wide"`} {
		if !strings.Contains(out, s) {
			t.Errorf("%s is changed in\n%s", s, out)
		}
	}
}

// What a language says must have the same parts as the English text.
func TestLanguages(t *testing.T) {
	t.Chdir("../..")
	fs, _ := filepath.Glob("web/ui/src/languages/*.json")
	for _, f := range fs {
		l := strings.TrimSuffix(filepath.Base(f), ".json")
		lack, old, wrong, err := missing(l)
		if err != nil || len(wrong) > 0 {
			t.Error(l, err, wrong)
		}
		t.Logf("%s lacks %d texts, and has %d that aren't used", l, len(lack), len(old))
	}
}

// Each file is offered, with how much of it is done.
func TestTongues(t *testing.T) {
	t.Chdir("../..")
	s, err := tongues()
	if err != nil || !strings.Contains(s, `"de": () => import("./languages/de.json")`) || !strings.Contains(s, `done = { "de": `) {
		t.Error(s, err)
	}
}
