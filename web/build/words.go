package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"

	esbuild "github.com/evanw/esbuild/pkg/api"
)

// The pages are written in English. A language is a list of what each text is there, and the
// pages look each one up when they show it. This file finds all texts in the source code.
//
// A part that changes is written {0}, {1} and so on, whether it's a name, a number or
// something within the sentence that has a look of its own. While the pages are packed, each
// text in the code gives way to a call that looks it up. What somebody wrote, such as the
// name of a share, is no text of ours and stays as it is, even if it's the same word.

type sort int

const (
	word sort = iota // a name or number
	sign
	text     // a string
	template // a string with parts that change
	pattern  // a regular expression
)

type token struct {
	kind  sort
	s     string    // the sign or name, or what the string says
	parts []string  // of a template, around what changes
	in    [][]token // what changes
	a, b  int       // where it is in the code
}

type scanner struct {
	s string
	i int
}

// after says that a / begins a regular expression there, and no division.
func after(prev token, first bool) bool {
	if first {
		return true
	}
	if prev.kind == word {
		return slices.Contains([]string{"return", "typeof", "case", "in", "of", "delete", "void", "throw", "else"}, prev.s)
	}
	return prev.kind == sign && prev.s != ")" && prev.s != "]" && prev.s != "}"
}

// scan reads JavaScript as esbuild writes it, until the bracket that isn't opened here.
func (c *scanner) scan() (out []token, err error) {
	depth := 0
	for c.i < len(c.s) {
		b, a, n := c.s[c.i], c.i, len(out)
		switch {
		case b == ' ' || b == '\n' || b == '\t' || b == '\r':
			c.i++
		case strings.HasPrefix(c.s[c.i:], "//"):
			n := strings.IndexByte(c.s[c.i:], '\n')
			if n < 0 {
				n = len(c.s) - c.i
			}
			c.i += n
		case strings.HasPrefix(c.s[c.i:], "/*"):
			n := strings.Index(c.s[c.i:], "*/")
			if n < 0 {
				return nil, fmt.Errorf("a comment doesn't end")
			}
			c.i += n + 2
		case b == '"' || b == '\'':
			j := c.i + 1
			for ; j < len(c.s) && c.s[j] != b; j++ {
				if c.s[j] == '\\' {
					j++
				}
			}
			if j >= len(c.s) {
				return nil, fmt.Errorf("a string doesn't end")
			}
			out = append(out, token{kind: text, s: plain(c.s[c.i+1 : j])})
			c.i = j + 1
		case b == '`':
			t, err := c.template()
			if err != nil {
				return nil, err
			}
			out = append(out, t)
		case b == '/' && after(last(out), len(out) == 0):
			j, set := c.i+1, false
			for ; j < len(c.s) && (c.s[j] != '/' || set); j++ {
				switch c.s[j] {
				case '\\':
					j++
				case '[':
					set = true
				case ']':
					set = false
				}
			}
			out = append(out, token{kind: pattern})
			c.i = j + 1
		case b == '_' || b == '$' || b >= 0x80 || unicode.IsLetter(rune(b)) || unicode.IsDigit(rune(b)):
			j := c.i
			for j < len(c.s) && (c.s[j] == '_' || c.s[j] == '$' || c.s[j] >= 0x80 || unicode.IsLetter(rune(c.s[j])) || unicode.IsDigit(rune(c.s[j]))) {
				j++
			}
			out = append(out, token{kind: word, s: c.s[c.i:j]})
			c.i = j
		default:
			if strings.IndexByte("([{", b) >= 0 {
				depth++
			} else if strings.IndexByte(")]}", b) >= 0 {
				if depth--; depth < 0 {
					return out, nil
				}
			}
			s := string(b)
			for _, w := range []string{"===", "!==", "=>", "==", "!=", "&&", "||", "??", "?."} {
				if strings.HasPrefix(c.s[c.i:], w) {
					s = w
					break
				}
			}
			out = append(out, token{kind: sign, s: s})
			c.i += len(s)
		}
		if len(out) > n {
			out[n].a, out[n].b = a, c.i
		}
	}
	if depth != 0 {
		return nil, fmt.Errorf("a bracket isn't closed")
	}
	return out, nil
}

func last(t []token) token {
	if len(t) == 0 {
		return token{}
	}
	return t[len(t)-1]
}

func (c *scanner) template() (token, error) {
	t := token{kind: template}
	c.i++
	begin := c.i
	for c.i < len(c.s) {
		switch {
		case c.s[c.i] == '\\':
			c.i += 2
		case c.s[c.i] == '`':
			t.parts = append(t.parts, plain(c.s[begin:c.i]))
			c.i++
			return t, nil
		case strings.HasPrefix(c.s[c.i:], "${"):
			t.parts = append(t.parts, plain(c.s[begin:c.i]))
			c.i += 2
			in, err := c.scan()
			if err != nil {
				return t, err
			}
			t.in = append(t.in, in)
			c.i++
			begin = c.i
		default:
			c.i++
		}
	}
	return t, fmt.Errorf("a template doesn't end")
}

var escaped = regexp.MustCompile(`\\(u\{[0-9a-fA-F]+\}|u[0-9a-fA-F]{4}|x[0-9a-fA-F]{2}|[\s\S])`)

func plain(s string) string {
	return escaped.ReplaceAllStringFunc(s, func(m string) string {
		switch m[1] {
		case 'n':
			return "\n"
		case 't':
			return "\t"
		case 'r':
			return "\r"
		case 'u', 'x':
			if n, err := strconv.ParseUint(strings.Trim(m[2:], "{}"), 16, 32); err == nil {
				return string(rune(n))
			}
		}
		return m[1:]
	})
}

// shown are properties whose text people see or hear, and hidden those that only programs
// read. In others only what looks like a sentence counts.
var (
	shown  = []string{"children", "title", "label", "help", "placeholder", "aria-label", "alt", "yes", "right"}
	hidden = []string{"class", "to", "href", "key", "d", "viewBox", "style", "type", "id", "src", "rel", "target", "kind", "autocomplete", "role", "method", "pattern", "icon", "under", "at", "list", "htmlFor", "for", "accept", "inputMode", "loading", "lang", "fill", "stroke"}
)

// given are functions that get words which nobody sees.
var given = strings.Fields("includes startsWith endsWith indexOf split getItem setItem removeItem querySelector querySelectorAll matchMedia addEventListener removeEventListener call download useGet createElement setAttribute getAttribute import test match get set has append getPropertyValue setProperty kept keep")

// never are words of the code that look like texts: names in the browser's store, and the words
// that the search knows for a page.
var never = []string{"disk {0}", "{0}//{1}.local", "folded groups", "ArkNAS light", "ArkNAS dark", "alerts notifications", "headscale vpn outside", "import takeover migrate back", "journal array", "keyboard screen terminal history", "memory heat watts", "nfs shares export linux", "people accounts passwords rights", "unlock passphrase luks", "user scripts cron schedule", "vm manager kvm", "wireguard phone outside remote", "folded tiles", "graphics show", "graphics more", "more container", "more docker", "spot of-", "wrap home arranging", "key change"}

type edit struct {
	a, b int
	s    string
}

type finder struct {
	code  string
	all   map[string]bool
	edits []edit
}

var (
	letters  = regexp.MustCompile(`\pL{2}`)
	holes    = regexp.MustCompile(`\{\d+\}`)
	nature   = regexp.MustCompile(`^[^a-z]*[A-ZÄ“][a-z’']+([ ,.:!?…].*)?$|\pL[\pL’',:;.)”]* [\pL“(]|\{\d+\}[,.:]? \(?\pL{2,}([ ,.:)?!]|$)|(^|[ (])\pL{2,}[:,]? \{\d+\}($|[ ,.:)])`)
	internal = regexp.MustCompile(`^[a-z0-9_:/.\-]+$|^[/#.?&]|^https?:|^\S+/\S+$|^[A-Z0-9_-]+$|^@|%`)
)

// classes are the names in our style sheets.
var classes = sync.OnceValue(func() map[string]bool {
	m := map[string]bool{"x": true}
	fs, _ := filepath.Glob("web/ui/src/*.css")
	for _, f := range fs {
		b, _ := os.ReadFile(f)
		for _, c := range regexp.MustCompile(`\.([a-zA-Z_][\w-]*)`).FindAllStringSubmatch(string(b), -1) {
			m[c[1]] = true
		}
	}
	return m
})

// command is one of "arknas", or of another system.
var command = regexp.MustCompile(`^(array|disk|parity|pool|config) (add|allow|cancel|check|clear|close|create|decrypt|encrypt|forget|format|import|move|new|open|pause|rebuild|remove|repair|replace|rescan|restore|resume|scrub|settle|start|stop|swap|test|trim|unassign)( --\w+)?$|^(dnf|pkg|zypper|apt) install `)

// said are texts whose words all happen to be names in our style sheets too.
var said = []string{"at work", "goes on", "in between", "in use", "left out", "one open file", "sound card", "three copies", "two copies", "top left", "top right"}

// looks says that a few small words are only names of our style sheets, or for the browser.
func looks(s string) bool {
	if command.MatchString(s) {
		return true
	}
	if !regexp.MustCompile(`^[a-z0-9\-_]+( [a-z0-9\-_]+){0,3}$`).MatchString(s) {
		return false
	}
	if slices.Contains(said, s) {
		return false
	}
	for w := range strings.FieldsSeq(s) {
		if !classes()[w] {
			return false
		}
	}
	return true
}

// text says whether it's one, and gives it without the space around it.
func (f *finder) is(s string, loose bool) (string, bool) {
	s = strings.Trim(s, " \n")
	if strings.HasPrefix(s, "<") && strings.HasSuffix(s, ">") { // markup, such as pictures in patterns.ts
		return "", false
	}
	if !letters.MatchString(holes.ReplaceAllString(s, "")) || loose && (!nature.MatchString(s) || internal.MatchString(s) || looks(s)) || slices.Contains(never, s) {
		return "", false
	}
	return s, true
}

// change puts something else there, and forgets what was to be changed within it.
func (f *finder) change(a, b int, s string) {
	f.edits = slices.DeleteFunc(f.edits, func(e edit) bool { return e.a >= a && e.b <= b })
	f.edits = append(f.edits, edit{a, b, s})
}

// now is the code from a to b, with its changes.
func (f *finder) now(a, b int) string {
	slices.SortFunc(f.edits, func(x, y edit) int { return x.a - y.a })
	var o strings.Builder
	for _, e := range f.edits {
		if e.a >= a && e.b <= b {
			o.WriteString(f.code[a:e.a])
			o.WriteString(e.s)
			a = e.b
		}
	}
	o.WriteString(f.code[a:b])
	return o.String()
}

func quoted(s string) string {
	var b strings.Builder
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	e.Encode(s)
	return strings.TrimSpace(b.String())
}

// piece is a part of a text: words, something that changes, or one of two words.
type piece struct {
	s    string
	hole []token
	cond []token   // what decides
	two  [2]string // between these
}

// pieces takes a string or template apart, and what is none becomes a hole.
func (f *finder) pieces(it []token) (out []piece) {
	if len(it) == 1 && it[0].kind == text {
		return []piece{{s: it[0].s}}
	}
	if len(it) == 1 && it[0].kind == template {
		for i, p := range it[0].parts {
			if p != "" {
				out = append(out, piece{s: p})
			}
			if i < len(it[0].in) {
				out = append(out, f.either(it[0].in[i])...)
			}
		}
		return out
	}
	return f.either(it)
}

// either finds a choice between two words, such as one "s" more or less.
func (f *finder) either(it []token) []piece {
	n := len(it)
	if n > 4 && it[n-1].kind == text && is(it, n-2, ":") && it[n-3].kind == text && is(it, n-4, "?") && !slices.ContainsFunc(it[:n-4], func(t token) bool { return t.kind == sign && (t.s == "?" || t.s == "=>" || t.s == ":") }) {
		return []piece{{cond: it[:n-4], two: [2]string{it[n-3].s, it[n-1].s}}}
	}
	return []piece{{hole: it}}
}

const look = "__t" // the function of words.ts

// put makes one text of pieces, and gives the code for it. With joined, that code gives a string.
func (f *finder) put(ps []piece, joined, loose bool) (string, bool) {
	literal, choices := false, 0
	for _, p := range ps {
		literal = literal || p.hole == nil && p.cond == nil && letters.MatchString(p.s) || p.cond != nil && !loose && len(ps) > 1 && letters.MatchString(p.two[0]+p.two[1])
		if p.cond != nil {
			choices++
		}
	}
	if !literal {
		return "", false
	}
	if choices > 2 {
		return "", false
	}
	// Each combination of choices is a text of its own, because other languages change more than an ending.
	var keys, conds []string
	var args []string
	before, after := "", ""
	for c := range 1 << choices {
		s, hole, nth := "", 0, 0
		for _, p := range ps {
			switch {
			case p.hole != nil:
				s += fmt.Sprintf("{%d}", hole)
				if hole++; c == 0 {
					args = append(args, f.now(p.hole[0].a, p.hole[len(p.hole)-1].b))
				}
			case p.cond != nil:
				if c == 0 {
					conds = append(conds, f.now(p.cond[0].a, p.cond[len(p.cond)-1].b))
				}
				s += p.two[c>>nth&1]
				nth++
			default:
				s += p.s
			}
		}
		if c == 0 {
			if t := strings.TrimLeft(s, " \n"); len(t) < len(s) {
				before = " "
			}
			if t := strings.TrimRight(s, " \n"); len(t) < len(s) {
				after = " "
			}
		}
		k, ok := f.is(s, loose)
		if !ok {
			return "", false
		}
		keys = append(keys, k)
	}
	for _, k := range keys {
		f.all[k] = true
	}
	var pick func(i, c int) string
	pick = func(i, c int) string {
		if i == len(conds) {
			return quoted(keys[c])
		}
		return "((" + conds[i] + ")?" + pick(i+1, c) + ":" + pick(i+1, c|1<<i) + ")"
	}
	name := look
	if !joined && len(args) > 0 {
		name += "x" // a list, because there may be elements in it
	}
	out := name + "(" + pick(0, 0)
	for _, a := range args {
		out += ",(" + a + ")"
	}
	out += ")"
	if joined && before+after != "" {
		out = "(" + quoted(before) + "+" + out + "+" + quoted(after) + ")"
	} else if !joined {
		if before != "" {
			out = `" ",` + out
		}
		if after != "" {
			out += `," "`
		}
	}
	return out, true
}

func split(t []token) (out [][]token) {
	depth, begin := 0, 0
	for i, x := range t {
		if x.kind != sign {
			continue
		}
		switch x.s {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			depth--
		case ",":
			if depth == 0 {
				out = append(out, t[begin:i])
				begin = i + 1
			}
		}
	}
	if begin < len(t) {
		out = append(out, t[begin:])
	}
	return out
}

// end finds the bracket that closes the one at i.
func end(t []token, i int) int {
	depth := 0
	for ; i < len(t); i++ {
		if t[i].kind == sign {
			switch t[i].s {
			case "(", "[", "{":
				depth++
			case ")", "]", "}":
				if depth--; depth == 0 {
					return i
				}
			}
		}
	}
	return len(t)
}

func is(t []token, i int, s string) bool {
	return i >= 0 && i < len(t) && t[i].kind == sign && t[i].s == s
}

// element says that this makes one, or perhaps none.
func element(t []token) bool {
	return slices.ContainsFunc(t, func(x token) bool { return x.kind == word && (x.s == "jsx" || x.s == "jsxs") })
}

// within goes through what changes in a text. Words between which it chooses belong to the text.
func (f *finder) within(it []token) {
	if p := f.either(it)[0]; p.cond != nil {
		it = p.cond
	}
	f.find(it, true)
}

// children are the parts of an element in a row. Neighbours with words among them are one text.
func (f *finder) children(items [][]token) {
	for _, it := range items {
		if len(it) == 1 && it[0].kind == template {
			for _, in := range it[0].in {
				f.within(in)
			}
		} else if len(it) != 1 || it[0].kind != text {
			f.within(it)
		}
	}
	// Elements at the beginning or end without a space before the words stand beside the text.
	bare := func(it []token) bool {
		return element(it) || len(it) == 1 && it[0].kind == text && strings.TrimSpace(it[0].s) == ""
	}
	first, end := 0, len(items)
	for i := 0; i+1 < end && bare(items[i]); i++ {
		n := f.either(items[i+1])[0]
		if element(items[i]) && (len(n.hole) == 1 && n.hole[0].kind == text && !strings.HasPrefix(n.hole[0].s, " ") || n.cond != nil) {
			first = i + 1
		}
	}
	for i := len(items) - 1; i > first && bare(items[i]); i-- {
		if n := items[i-1]; element(items[i]) && len(n) == 1 && n[0].kind == text && !strings.HasSuffix(n[0].s, " ") {
			end = i
		}
	}
	items = items[first:end]
	var ps []piece
	for _, it := range items {
		ps = append(ps, f.pieces(it)...)
	}
	if len(items) == 0 {
		return
	}
	a, b := items[0][0].a, last(items[len(items)-1]).b
	if s, ok := f.put(ps, false, false); ok {
		f.change(a, b, s)
		return
	}
	for _, it := range items { // each for itself
		f.find(it, true)
	}
}

// find goes through code. seen says that its strings end up in front of people.
func (f *finder) find(t []token, seen bool) {
	for i := 0; i < len(t); i++ {
		x := t[i]
		prop := ""
		if (x.kind == word || x.kind == text) && is(t, i+1, ":") && (i == 0 || is(t, i-1, "{") || is(t, i-1, ",")) {
			prop = x.s
		}
		if prop != "" {
			// The value goes on until the next comma or bracket of the same depth.
			j, depth := i+2, 0
		value:
			for ; j < len(t); j++ {
				if t[j].kind != sign {
					continue
				}
				switch t[j].s {
				case "(", "[", "{":
					depth++
				case ")", "]", "}":
					if depth--; depth < 0 {
						break value
					}
				case ",":
					if depth == 0 {
						break value
					}
				}
			}
			v := t[i+2 : j]
			switch {
			case slices.Contains(hidden, prop):
				if len(v) > 1 && !(len(v) < 12 && is(v, len(v)-2, ":")) { // there may be something else in a function
					f.find(v, false)
				}
			case prop == "children" && is(v, 0, "[") && end(v, 0) == len(v)-1:
				f.children(split(v[1 : len(v)-1]))
			case prop == "children" && len(v) == 1 && v[0].kind == template:
				for _, in := range v[0].in {
					f.within(in)
				}
				if s, ok := f.put(f.pieces(v), true, false); ok {
					f.change(v[0].a, v[0].b, s)
				}
			default:
				f.find(v, slices.Contains(shown, prop))
			}
			i = j - 1
			continue
		}
		compared := is(t, i-1, "===") || is(t, i-1, "!==") || is(t, i+1, "===") || is(t, i+1, "!==") || is(t, i-1, "[") && is(t, i+1, "]") || i > 0 && t[i-1].kind == word && (t[i-1].s == "case" || t[i-1].s == "from" || t[i-1].s == "import" || t[i-1].s == "in")
		switch x.kind {
		case text:
			// A single small word may be one for programs, unless it stands there alone or is chosen.
			alone := len(t) == 1 || is(t, i-1, "?") || is(t, i-1, ":") || is(t, i-1, "||") || is(t, i-1, "??") || is(t, i-1, "&&")
			if compared {
				break
			}
			if s, ok := f.put([]piece{{s: x.s}}, true, !seen || !alone); ok {
				f.change(x.a, x.b, s)
			}
		case template:
			for _, in := range x.in {
				f.find(in, seen)
			}
			if s, ok := f.put(f.pieces(t[i:i+1]), true, !seen); ok && !compared {
				f.change(x.a, x.b, s)
			}
		case sign:
			// What is in another call isn't shown as it is, but a list or a choice is.
			if x.s == "(" && i > 0 && (t[i-1].kind == word || is(t, i-1, ")")) {
				j, by := end(t, i), t[i-1].s
				in := t[i+1 : min(j, len(t))]
				if slices.Contains(given, by) {
					if len(in) > 1 && !is(in, 0, ",") {
						for _, a := range split(in) {
							if len(a) > 1 {
								f.find(a, false)
							}
						}
					}
				} else {
					f.find(in, seen && (by == "capital" || by == "sentence" || by == "map") || by == "word")
				}
				i = j
			}
		}
	}
}

// translatable gives the code with all texts looked up, and notes them in all.
func translatable(name string, all map[string]bool) (string, error) {
	b, err := os.ReadFile(name)
	if err != nil {
		return "", err
	}
	r := esbuild.Transform(string(b), esbuild.TransformOptions{Loader: esbuild.LoaderTSX, JSX: esbuild.JSXAutomatic, JSXImportSource: "preact", Target: esbuild.ESNext, Charset: esbuild.CharsetUTF8, Sourcefile: name})
	if len(r.Errors) > 0 {
		return "", fmt.Errorf("%s: %s", name, r.Errors[0].Text)
	}
	code := string(r.Code)
	if filepath.Base(name) == "words.ts" || filepath.Base(name) == "types.ts" {
		return code, nil
	}
	t, err := (&scanner{s: code}).scan()
	if err != nil {
		return "", fmt.Errorf("%s: %w", name, err)
	}
	f := &finder{code: code, all: all}
	f.find(t, false)
	if len(f.edits) == 0 {
		return code, nil
	}
	return "import { one as " + look + ", parts as " + look + "x } from \"./words\";\n" + f.now(0, len(code)), nil
}

// words are all texts of the pages, in order.
func words() ([]string, error) {
	fs, err := filepath.Glob("web/ui/src/*.ts*")
	if err != nil {
		return nil, err
	}
	all := map[string]bool{}
	for _, n := range fs {
		if _, err := translatable(n, all); err != nil {
			return nil, err
		}
	}
	return slices.Sorted(maps.Keys(all)), nil
}

// missing compares a language with the texts: which it doesn't have, and which aren't used any more.
func missing(language string) (lack, old []string, wrong []string, err error) {
	all, err := words()
	if err != nil {
		return nil, nil, nil, err
	}
	b, err := os.ReadFile("web/ui/src/languages/" + language + ".json")
	if err != nil {
		return nil, nil, nil, err
	}
	has := map[string]string{}
	if err := json.Unmarshal(b, &has); err != nil {
		return nil, nil, nil, err
	}
	for _, k := range all {
		if has[k] == "" {
			lack = append(lack, k)
		}
	}
	places := func(s string) string {
		l := holes.FindAllString(s, -1)
		slices.Sort(l)
		return strings.Join(l, "")
	}
	for _, k := range slices.Sorted(maps.Keys(has)) {
		if !slices.Contains(all, k) {
			old = append(old, k)
		}
		if places(k) != places(has[k]) {
			wrong = append(wrong, k)
		}
	}
	return lack, old, wrong, nil
}

// languages makes the module that tells the pages which languages there are: a file in the
// folder "languages" is all that a new one needs. It also says how much of each is done.
func languages(b esbuild.PluginBuild) {
	b.OnResolve(esbuild.OnResolveOptions{Filter: `^languages$`}, func(esbuild.OnResolveArgs) (esbuild.OnResolveResult, error) {
		return esbuild.OnResolveResult{Path: "languages", Namespace: "languages"}, nil
	})
	b.OnLoad(esbuild.OnLoadOptions{Filter: `.*`, Namespace: "languages"}, func(esbuild.OnLoadArgs) (r esbuild.OnLoadResult, err error) {
		s, err := tongues()
		if err != nil {
			return r, err
		}
		dir, err := filepath.Abs("web/ui/src")
		r.Contents, r.ResolveDir, r.Loader = &s, dir, esbuild.LoaderJS
		return r, err
	})
}

func tongues() (string, error) {
	fs, err := filepath.Glob("web/ui/src/languages/*.json")
	if err != nil {
		return "", err
	}
	all, err := words()
	if err != nil {
		return "", err
	}
	var load, done, speech strings.Builder
	for _, f := range fs {
		l := strings.TrimSuffix(filepath.Base(f), ".json")
		lack, _, _, err := missing(l)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&load, "%q: () => import(\"./languages/%s.json\"), ", l, l)
		if _, err := os.Stat("internal/speech/" + l + ".json"); err == nil {
			fmt.Fprintf(&speech, "%q: () => import(\"../../../internal/speech/%s.json\"), ", l, l)
		}
		fmt.Fprintf(&done, "%q: %d, ", l, 100*(len(all)-len(lack))/max(1, len(all))) // never 100 if something is missing
	}
	return "export const load = { " + load.String() + "};\nexport const speech = { " + speech.String() + "};\nexport const done = { " + done.String() + "};\n", nil
}
