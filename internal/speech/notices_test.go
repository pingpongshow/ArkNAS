package speech

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

var (
	verb    = regexp.MustCompile(`%[-+# 0]*[\d.]*[a-zA-Z]`)
	english = regexp.MustCompile(`(?i)(?:^|[^\pL'])(the|and|is|are|isn't|aren't|were|with|can't|couldn't|didn't|it's|you|your|from|has|have)(?:[^\pL']|$)`) // any letter belongs to a word, as in hasło
)

// sample is a text as it could come out, or "" if nothing in it is written there.
func sample(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.BasicLit:
		s, _ := strconv.Unquote(e.Value)
		return s
	case *ast.ParenExpr:
		return sample(e.X)
	case *ast.BinaryExpr:
		a, b := sample(e.X), sample(e.Y)
		if a == "" {
			a = "Q7"
		}
		if b == "" {
			b = "Q7"
		}
		return a + b
	case *ast.CallExpr:
		name := ""
		switch f := e.Fun.(type) {
		case *ast.Ident:
			name = f.Name
		case *ast.SelectorExpr:
			name = f.Sel.Name
		}
		if name == "plural" && len(e.Args) == 3 {
			return "7 " + sample(e.Args[2])
		}
		if (name == "Sprintf" || name == "capital") && len(e.Args) > 0 {
			return strings.ReplaceAll(verb.ReplaceAllString(strings.ReplaceAll(sample(e.Args[0]), "%%", "\x00"), "7"), "\x00", "%")
		}
	}
	return ""
}

// Everything that people are told by email or on the bell is in every language.
func TestNoticesAreTranslated(t *testing.T) {
	texts := map[string]string{}
	note := func(at string, e ast.Expr) {
		if s := strings.TrimSpace(sample(e)); english.MatchString(s) || len(strings.Fields(s)) > 2 {
			texts[s] = at
		}
	}
	for _, root := range []string{"../../internal", "../../cmd/arknas-manager", "../../cmd/arknas-storage"} {
		filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			set := token.NewFileSet()
			f, err := parser.ParseFile(set, path, nil, 0)
			if err != nil {
				return err
			}
			ast.Inspect(f, func(n ast.Node) bool {
				at := func(n ast.Node) string { return strings.TrimPrefix(set.Position(n.Pos()).String(), "../../") }
				switch n := n.(type) {
				case *ast.CompositeLit:
					name := ""
					switch x := n.Type.(type) {
					case *ast.Ident:
						name = x.Name
					case *ast.SelectorExpr:
						name = x.Sel.Name
					}
					if name != "Fact" && name != "Alert" && name != "Event" {
						return true
					}
					for _, x := range n.Elts {
						if kv, ok := x.(*ast.KeyValueExpr); ok {
							if k, ok := kv.Key.(*ast.Ident); ok && slices.Contains([]string{"Title", "Text", "Do"}, k.Name) {
								note(at(kv), kv.Value)
							}
						}
					}
				case *ast.AssignStmt:
					for i, l := range n.Lhs {
						if s, ok := l.(*ast.SelectorExpr); ok && len(n.Rhs) == len(n.Lhs) && slices.Contains([]string{"Title", "Do"}, s.Sel.Name) {
							note(at(n), n.Rhs[i])
						}
					}
				case *ast.CallExpr:
					name := ""
					switch f := n.Fun.(type) {
					case *ast.Ident:
						name = f.Name
					case *ast.SelectorExpr:
						name = f.Sel.Name
					}
					// add(key, level, title, text, do, page), on the page Problems with one more, and raise(now, what, level, text, do)
					if name == "add" && (len(n.Args) == 6 || len(n.Args) == 7) {
						for _, x := range n.Args[2:5] {
							note(at(n), x)
						}
					} else if name == "raise" && len(n.Args) == 5 {
						note(at(n), n.Args[3])
						note(at(n), n.Args[4])
					}
				}
				return true
			})
			return nil
		})
	}
	if len(texts) < 100 {
		t.Fatalf("only %d texts were found, so this test looks at the wrong places", len(texts))
	}
	for s, at := range texts {
		for _, l := range langs(t) {
			if out := In(l, s); out == s || english.MatchString(out) && l != "fr" && l != "nl" { // words such as "is" are theirs too
				t.Errorf("%s: %s: %q is %q", at, l, s, out)
				break
			}
		}
	}
}

// A pattern that takes anything must not swallow a sentence that has a translation of its own.
func TestSeveralSentences(t *testing.T) {
	in := "The pool fast is 98% full. 159 MB are free"
	if out := In("de", in); out != "Der Pool fast ist zu 98 % voll. 159 MB sind frei" {
		t.Error(out)
	}
	in = "Everything on disk1 (4 TB), for good. Parity can't bring it back. The other disks stay protected the whole time. Run a parity check afterwards. Nothing was changed. This is in order again. Connect its drive."
	if out := In("de", in); english.MatchString(out) {
		t.Error(out)
	}
}
