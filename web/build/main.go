// Command build makes the server's pages: it writes the types of our API for the pages'
// source code, and packs everything that a browser loads into web/ui/files.
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	esbuild "github.com/evanw/esbuild/pkg/api"

	"arrayinspect/internal/manage"
)

func main() {
	log.SetFlags(0)
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	if err := os.WriteFile("web/ui/src/types.ts", []byte(types()), 0o644); err != nil {
		return err
	}
	if len(os.Args) > 1 && os.Args[1] == "types" {
		return nil
	}
	if len(os.Args) > 2 && os.Args[1] == "words" { // what is missing in a language
		lack, old, wrong, err := missing(os.Args[2])
		if err != nil {
			return err
		}
		for title, l := range map[string][]string{"Not translated": lack, "Not used any more": old, "Other placeholders than in English": wrong} {
			if len(l) > 0 {
				fmt.Println(title + ":")
			}
			for _, s := range l {
				if strings.ContainsAny(s, "\r\n") {
					s = strconv.Quote(s)
				}
				fmt.Println("  " + s)
			}
		}
		return nil
	}
	if len(os.Args) > 1 && os.Args[1] == "words" {
		l, err := words()
		for _, s := range l {
			fmt.Println(s)
		}
		return err
	}
	r := esbuild.Build(esbuild.BuildOptions{
		EntryPoints: []string{"web/ui/src/main.tsx", "web/ui/src/home.tsx"}, Bundle: true, Outdir: "out", Format: esbuild.FormatESModule,
		Splitting: true, ChunkNames: "part-[hash]", // what is seldom needed is loaded then
		MinifyWhitespace: true, MinifyIdentifiers: true, MinifySyntax: true, Target: esbuild.ES2022,
		JSX: esbuild.JSXAutomatic, JSXImportSource: "preact", NodePaths: []string{"web/vendor/node_modules"},
		LegalComments: esbuild.LegalCommentsNone, Charset: esbuild.CharsetUTF8,
		Loader: map[string]esbuild.Loader{".svg": esbuild.LoaderText, ".md": esbuild.LoaderText},
		Plugins: []esbuild.Plugin{{Name: "terminal", Setup: func(b esbuild.PluginBuild) {
			b.OnLoad(esbuild.OnLoadOptions{Filter: `@xterm/xterm/lib/xterm\.mjs$`}, terminal)
		}}, {Name: "languages", Setup: languages}, {Name: "words", Setup: func(b esbuild.PluginBuild) {
			b.OnLoad(esbuild.OnLoadOptions{Filter: `/web/ui/src/[^/]+\.tsx?$`}, func(a esbuild.OnLoadArgs) (r esbuild.OnLoadResult, err error) {
				s, err := translatable(a.Path, map[string]bool{})
				r.Contents, r.Loader = &s, esbuild.LoaderJS
				return r, err
			})
		}}},
	})
	for _, m := range r.Errors {
		if m.Location != nil {
			fmt.Fprintf(os.Stderr, "%s:%d: ", m.Location.File, m.Location.Line)
		}
		fmt.Fprintln(os.Stderr, m.Text)
	}
	if len(r.Errors) > 0 {
		return fmt.Errorf("%d mistakes", len(r.Errors))
	}
	out := "web/ui/files"
	if err := os.RemoveAll(filepath.Join(out, "lasting")); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(out, "lasting"), 0o755); err != nil {
		return err
	}
	names := map[string]string{}
	for _, f := range r.OutputFiles {
		h := sha256.Sum256(f.Contents)
		ext := filepath.Ext(f.Path)
		n := "lasting/" + strings.TrimSuffix(filepath.Base(f.Path), ext) + "-" + hex.EncodeToString(h[:6]) + ext
		if base := filepath.Base(f.Path); strings.HasPrefix(base, "part-") {
			n = "lasting/" + base // others refer to it by this name
		} else {
			names[base] = n
		}
		if err := os.WriteFile(filepath.Join(out, n), f.Contents, 0o644); err != nil {
			return err
		}
		fmt.Printf("%s %.0f KB\n", n, float64(len(f.Contents))/1000)
	}
	page := func(name string) []byte {
		return []byte(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="color-scheme" content="light dark">
<title>ArkNAS</title>
<link rel="icon" href="/icon.svg" type="image/svg+xml">
<link rel="stylesheet" href="/` + names[name+".css"] + `">
<script type="module" src="/` + names[name+".js"] + `"></script>
</head>
<body>
<noscript>These pages need JavaScript.</noscript>
</body>
</html>
`)
	}
	icon, err := os.ReadFile("web/ui/src/icon.svg")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(out, "icon.svg"), icon, 0o644); err != nil {
		return err
	}
	notice, err := os.ReadFile("web/ui/src/NOTICE.txt") // what others made, and under which terms
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(out, "NOTICE.txt"), notice, 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(out, "home.html"), page("home"), 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(out, "index.html"), page("main"), 0o644)
}

// sheet stands for a <style> in the page. It has the same effect without one.
const sheet = `const arkSheet=()=>{const s=new CSSStyleSheet,e=document.createElement("template");document.adoptedStyleSheets=[...document.adoptedStyleSheets,s];Object.defineProperty(e,"textContent",{set:t=>s.replaceSync(t)});e.remove=()=>{document.adoptedStyleSheets=document.adoptedStyleSheets.filter(x=>x!==s);Element.prototype.remove.call(e)};return e};
`

var styled = regexp.MustCompile(`[\w.]+\.createElement\("style"\)`)

// terminal changes the four places at which xterm.js writes styles into the page as text. Our
// pages forbid that to everybody, as it's one way in for strangers, and colours would be
// missing. A new version that does it otherwise has to be looked at first.
func terminal(a esbuild.OnLoadArgs) (r esbuild.OnLoadResult, err error) {
	b, err := os.ReadFile(a.Path)
	if err != nil {
		return r, err
	}
	const letters = "t.setAttribute(\"style\",`${t.getAttribute(\"style\")||\"\"}${e};`)"
	s := string(b)
	if n, m, all := len(styled.FindAllString(s, -1)), strings.Count(s, letters), strings.Count(s, `setAttribute("style"`); n != 3 || m != 1 || all != 1 {
		return r, fmt.Errorf("this xterm.js writes styles at %d, %d and %d places instead of 3, 1 and 1", n, m, all)
	}
	s = sheet + strings.Replace(styled.ReplaceAllString(s, "arkSheet()"), letters, `(t.style.cssText+=e+";")`, 1)
	r.Contents, r.Loader = &s, esbuild.LoaderJS
	return r, nil
}

type object = map[string]any

// types turns the description of our API into TypeScript, so that the pages can't expect
// something that the server doesn't send.
func types() string {
	all := manage.OpenAPI()["components"].(object)["schemas"].(object)
	var names []string
	for n := range all {
		names = append(names, n)
	}
	slices.Sort(names)
	var b strings.Builder
	b.WriteString("// Made by web/build from the API. Don't change it by hand.\n")
	for _, n := range names {
		s := all[n].(object)
		ps, _ := s["properties"].(object)
		need, _ := s["required"].([]string)
		var fields []string
		for f := range ps {
			fields = append(fields, f)
		}
		slices.Sort(fields)
		fmt.Fprintf(&b, "\nexport interface %s {\n", n)
		for _, f := range fields {
			q := "?"
			if slices.Contains(need, f) {
				q = ""
			}
			fmt.Fprintf(&b, "  %s%s: %s;\n", f, q, kind(ps[f]))
		}
		b.WriteString("}\n")
	}
	return b.String()
}

func kind(v any) string {
	s := v.(object)
	if r, ok := s["$ref"].(string); ok {
		return r[strings.LastIndex(r, "/")+1:]
	}
	switch s["type"] {
	case "array":
		return kind(s["items"]) + "[]"
	case "integer", "number":
		return "number"
	case "object":
		if a, ok := s["additionalProperties"]; ok {
			return "Record<string, " + kind(a) + ">"
		}
	case "boolean":
		return "boolean"
	}
	return "string"
}
