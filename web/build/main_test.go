package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"arrayinspect/internal/manage"
)

var (
	calls = regexp.MustCompile("(?:call(?:<[^(]*>)?\\(|send\\()\"(GET|POST|PUT|DELETE)\", (\"[^\"]*\"(?: \\+ (?:encodeURIComponent\\([^)]*\\)|[a-z]+))?|`[^`]*`)")
	gets  = regexp.MustCompile(`useGet<[^(]*>\((?:on \? )?"(/[^"]*)"`)
	links = regexp.MustCompile(`"/api/v1(/[^"]*)"( \+)?`)
)

// The pages must only ask for what there is.
func TestCalls(t *testing.T) {
	known := map[string]bool{}
	for path, ms := range manage.OpenAPI()["paths"].(map[string]map[string]any) {
		for m := range ms {
			known[strings.ToUpper(m)+" "+regexp.MustCompile(`\{[^}]*\}`).ReplaceAllString(strings.TrimPrefix(path, "/api/v1"), "{}")] = true
		}
	}
	fs, _ := filepath.Glob("../ui/src/*.ts*")
	n := 0
	for _, f := range fs {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var all []string
		for _, m := range calls.FindAllStringSubmatch(string(b), -1) {
			p := m[2]
			if a, b, ok := strings.Cut(p, " + "); ok && strings.HasPrefix(b, "encode") {
				p = a + "{}"
			} else if ok {
				continue // one of a few words, such as restart
			}
			p, _, _ = strings.Cut(regexp.MustCompile(`\$\{[^}]*\}`).ReplaceAllString(strings.Trim(strings.NewReplacer(`"`, "", "`", "").Replace(p), " "), "{}"), "?")
			all = append(all, m[1]+" "+p)
		}
		for _, m := range gets.FindAllStringSubmatch(string(b), -1) {
			all = append(all, "GET "+m[1])
		}
		for _, m := range links.FindAllStringSubmatch(string(b), -1) {
			if m[2] != "" {
				m[1] += "{}"
			}
			all = append(all, "GET "+m[1])
		}
		for _, a := range all {
			n++
			a, _, _ = strings.Cut(a, "?") // what comes after it isn't a part of the path
			if a == "PUT /shares/appdata" {
				a = "PUT /shares/{}"
			}
			if strings.Contains(a, " {}") { // the beginning is in a variable
				continue
			}
			if !known[a] && a != "GET /{}" {
				t.Errorf("%s asks for %q, which doesn't exist", filepath.Base(f), a)
			}
		}
	}
	if n < 40 {
		t.Errorf("only %d requests were found", n)
	}
	t.Logf("%d requests", n)
}

// The generated files must be those of the present source.
func TestFresh(t *testing.T) {
	b, err := os.ReadFile("../ui/src/types.ts")
	if err != nil || string(b) != types() {
		t.Fatalf("run \"go run ./web/build\": the types are out of date %v", err)
	}
}

var (
	gotten = regexp.MustCompile(`useGet<([^(]+)>\(`)
	called = regexp.MustCompile("call<([^(]+)>\\(\"(GET|POST|PUT|DELETE)\", ")
	path   = regexp.MustCompile("^[^\\n;]*?(?:\"(/[^\"]*)\"( \\+ )?|`(/[^`]*)`)")
	filled = regexp.MustCompile(`\$\{[^}]*\}`)
)

// TypeScript believes the pages when they say what an answer is, so that is compared here.
func TestAnswers(t *testing.T) {
	gives := map[string]string{}
	for p, ms := range manage.OpenAPI()["paths"].(map[string]map[string]any) {
		for m, x := range ms {
			for code, r := range x.(object)["responses"].(object) {
				if !strings.HasPrefix(code, "2") {
					continue
				}
				if c, ok := r.(object)["content"].(object); ok {
					if j, ok := c["application/json"].(object); ok {
						gives[strings.ToUpper(m)+" "+regexp.MustCompile(`\{[^}]*\}`).ReplaceAllString(strings.TrimPrefix(p, "/api/v1"), "{}")] = kind(j["schema"])
					}
				}
			}
		}
	}
	fs, _ := filepath.Glob("../ui/src/*.tsx")
	n := 0
	for _, f := range fs {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		look := func(as, method, rest string) {
			for _, end := range []string{"useGet<", "call<", "useState"} { // the next one's isn't this one's
				rest, _, _ = strings.Cut(rest, end)
			}
			m := path.FindStringSubmatch(rest)
			if m == nil || as == "unknown" || as == "X" {
				return
			}
			p := m[1] + m[3]
			if m[2] != "" {
				p += "{}"
			}
			p, _, _ = strings.Cut(filled.ReplaceAllString(p, "{}"), "?")
			want, ok := gives[method+" "+p]
			if !ok || p == "/openapi.json" {
				return // TestCalls says whether it exists
			}
			n++
			if as = strings.ReplaceAll(as, "T.", ""); as != want {
				t.Errorf("%s takes the answer to %s %s for %s, but it's %s", filepath.Base(f), method, p, as, want)
			}
		}
		x := string(b)
		for _, m := range gotten.FindAllStringSubmatchIndex(x, -1) {
			look(x[m[2]:m[3]], "GET", x[m[1]:])
		}
		for _, m := range called.FindAllStringSubmatchIndex(x, -1) {
			look(x[m[2]:m[3]], x[m[4]:m[5]], x[m[1]:])
		}
	}
	if n < 100 {
		t.Errorf("only %d answers were compared", n)
	}
	t.Logf("%d answers", n)
}
