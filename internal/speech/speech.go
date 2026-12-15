// Package speech says in the language of the owner what the server writes itself: its
// messages, and why something can't be done.
//
// Everything is written in English in the code. A language is a list of what each text is
// there. What changes, such as a name, is written {0}, {1} and so on, in the order of the
// English text. A part that changes can be a text of ours itself, and is then looked up too.
// The pages do the same with the same lists, in web/ui/src/words.ts.
package speech

import (
	"embed"
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

//go:embed *.json
var files embed.FS

type pattern struct {
	re   *regexp.Regexp
	long string // the longest part that doesn't change, to leave out most patterns quickly
	size int
	to   string
}

type list struct {
	colon    string
	same     map[string]string
	patterns []pattern
}

var (
	hole  = regexp.MustCompile(`\{(\d+)\}`)
	known sync.Map // string → func() *list
	ends  = regexp.MustCompile(`[.!?] `)
)

func load(language string) *list {
	b, err := files.ReadFile(language + ".json")
	if err != nil {
		return nil
	}
	l := &list{same: map[string]string{}, colon: ": "}
	if language == "fr" {
		l.colon = "\u00a0: "
	}
	if json.Unmarshal(b, &l.same) != nil {
		return nil
	}
	for k, to := range l.same {
		if !hole.MatchString(k) {
			continue
		}
		p := pattern{to: to}
		var re strings.Builder
		re.WriteString(`(?s)^`)
		for i, s := range hole.Split(k, -1) {
			if i > 0 {
				re.WriteString(`(.+?)`)
			}
			re.WriteString(regexp.QuoteMeta(s))
			p.size += len(s)
			if len(s) > len(p.long) {
				p.long = s
			}
		}
		p.re = regexp.MustCompile(re.String() + `$`)
		l.patterns = append(l.patterns, p)
	}
	// The one that says most comes first.
	slices.SortFunc(l.patterns, func(a, b pattern) int {
		if a.size != b.size {
			return b.size - a.size
		}
		return strings.Compare(a.long, b.long)
	})
	return l
}

// In says s in a language. What isn't in its list stays as it is.
func In(language, s string) string {
	if language == "" || language == "en" || s == "" {
		return s
	}
	f, _ := known.LoadOrStore(language, sync.OnceValue(func() *list { return load(language) }))
	l := f.(func() *list)()
	if l == nil {
		return s
	}
	t, ok := l.say(s, 4)
	if ok {
		return t
	}
	o, big := turn(s)
	if t, ok = l.say(o, 4); !ok {
		return s
	}
	if _, small := turn(t); big != small {
		t, _ = turn(t)
	}
	return t
}

func (l *list) say(s string, deep int) (string, bool) {
	if t := l.same[s]; t != "" {
		return t, true
	}
	if deep == 0 || len(s) > 4000 {
		return s, false
	}
	if t, ok := strings.CutSuffix(s, "."); ok {
		if t, ok := l.say(t, deep-1); ok {
			return strings.TrimSuffix(t, ".") + ".", true
		}
	}
	// What fits only if a hole takes more than one sentence waits until each sentence was tried.
	if t, ok := l.fit(s, deep, false); ok {
		return t, true
	}
	// Several sentences, or where it was and what it was.
	for _, i := range ends.FindAllStringIndex(s, -1) {
		a, ok := l.say(s[:i[1]-1], deep-1)
		if !ok {
			continue
		}
		b, _ := l.say(s[i[1]:], deep) // as deep as here, because a text may have many sentences
		return a + " " + b, true
	}
	if t, ok := l.fit(s, deep, true); ok {
		return t, true
	}
	for i := strings.Index(s, ": "); i >= 0; {
		a, x := l.say(s[:i], deep-1)
		b, y := l.say(s[i+2:], deep-1)
		if x || y {
			return a + l.colon + b, true
		}
		n := strings.Index(s[i+2:], ": ")
		if n < 0 {
			break
		}
		i += 2 + n
	}
	return s, false
}

// fit says s by the first pattern that it has. With long, a hole can take several sentences.
func (l *list) fit(s string, deep int, long bool) (string, bool) {
	for _, p := range l.patterns {
		if !strings.Contains(s, p.long) {
			continue
		}
		m := p.re.FindStringSubmatch(s)
		if m == nil || !long && slices.ContainsFunc(m[1:], ends.MatchString) {
			continue
		}
		return hole.ReplaceAllStringFunc(p.to, func(h string) string {
			if i, _ := strconv.Atoi(h[1 : len(h)-1]); i+1 < len(m) {
				t, _ := l.say(m[i+1], deep-1)
				return t
			}
			return h
		}), true
	}
	return s, false
}

// turn makes the first letter of s the other kind: small instead of capital, or the other way
// round. The server writes many messages small, and begins them with a capital letter later.
func turn(s string) (string, bool) {
	r, n := utf8.DecodeRuneInString(s)
	if unicode.IsUpper(r) {
		return string(unicode.ToLower(r)) + s[n:], true
	}
	return string(unicode.ToUpper(r)) + s[n:], false
}
