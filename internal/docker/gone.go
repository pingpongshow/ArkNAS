package docker

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Gone is the description of something that was removed. It's kept for a year, without its
// passwords, so that it can be installed again with its old settings and folders.
type Gone struct {
	Name  string    `json:"name"`
	When  time.Time `json:"when"`
	App   *App      `json:"app,omitempty"` // one of both
	Stack *Stack    `json:"stack,omitempty"`
}

const year = 365 * 24 * time.Hour

// keptGone is how many are kept at most. Older ones go first.
const keptGone = 200

var (
	private = regexp.MustCompile(`(?i)(pass(word|wd|phrase)?|pwd|secret|token|api_?key|private_?key|credential|auth_?key|salt|encryption_?key|_key)s?$|^key$`)
	setting = regexp.MustCompile(`^(\s*(?:-\s+)?["']?)([A-Za-z_][A-Za-z0-9_]*)(["']?\s*[:=]\s*)(.+?)(\s*)$`)
	inURL   = regexp.MustCompile(`(://[^:/@\s]+):([^@/\s$]+)@`)
)

// Secretly reports whether a setting with this name is probably a password or the like.
func Secretly(name string) bool { return private.MatchString(name) }

// forget takes out what is secret.
func (g Gone) forget() Gone {
	if g.App != nil {
		a := *g.App
		a.Vars = slices.Clone(a.Vars)
		for i, v := range a.Vars {
			if v.Secret || Secretly(v.Name) {
				a.Vars[i].Value, a.Vars[i].Secret = "", true
			} else {
				a.Vars[i].Value = inURL.ReplaceAllString(v.Value, "$1:@")
			}
		}
		a.Options, a.Command = wipe(a.Options), wipe(a.Command)
		g.App = &a
	}
	if g.Stack != nil {
		x := *g.Stack
		x.Risks, x.Go = nil, nil
		x.Compose, x.Override = hushed(x.Compose, true), hushed(x.Override, true)
		x.Env = hushed(x.Env, false)
		g.Stack = &x
	}
	return g
}

// wipe takes the values of secret variables out of a line with options.
func wipe(line string) string {
	ws, err := words(line)
	if err != nil {
		return ""
	}
	for i, w := range ws {
		if j := strings.LastIndexByte(w, '='); j > 0 {
			n := w[:j]
			if k := strings.LastIndexAny(n, "= "); k >= 0 {
				n = n[k+1:]
			}
			if Secretly(strings.TrimLeft(strings.ReplaceAll(n, "-", "_"), "_")) {
				w = w[:j+1]
			}
		}
		ws[i] = quote(inURL.ReplaceAllString(w, "$1:@"))
	}
	return strings.Join(ws, " ")
}

// hushed takes secret values out of a file's lines. In a Compose file, a name stands for them
// then, so that they are asked for again.
func hushed(text string, compose bool) string {
	ls := strings.Split(text, "\n")
	for i, l := range ls {
		if m := setting.FindStringSubmatch(l); m != nil && !emptyMark.MatchString(l) && Secretly(m[2]) && !strings.HasPrefix(strings.Trim(m[4], `"'`), "$") && !strings.HasPrefix(m[4], "#") {
			v := ""
			if compose {
				v = "${" + m[2] + "}"
			}
			if q := m[1]; strings.HasSuffix(q, `"`) || strings.HasSuffix(q, "'") { // - "NAME=value" has its end there too
				if strings.HasSuffix(m[4], q[len(q)-1:]) && !strings.ContainsAny(m[3], `"'`) {
					v += q[len(q)-1:]
				}
			}
			l = m[1] + m[2] + m[3] + v
		}
		ls[i] = inURL.ReplaceAllString(l, "$1:@")
	}
	return strings.Join(ls, "\n")
}

func goneKey(name string, stack bool) string {
	if stack {
		return group + name
	}
	return name
}

func (m *Manager) goneFile(k string) string {
	return filepath.Join(m.Dir, "gone", url.QueryEscape(k)+".json")
}

func (m *Manager) loadGone() {
	m.gone = map[string]Gone{}
	fs, _ := filepath.Glob(filepath.Join(m.Dir, "gone", "*.json"))
	for _, f := range fs {
		var g Gone
		b, err := os.ReadFile(f)
		if err == nil {
			err = json.Unmarshal(b, &g)
		}
		if err != nil || (g.App == nil) == (g.Stack == nil) || time.Since(g.When) > year { // nothing depends on it
			os.Remove(f)
			continue
		}
		m.gone[goneKey(g.Name, g.Stack != nil)] = g
	}
	for _, k := range m.surplus() {
		os.Remove(m.goneFile(k))
		delete(m.gone, k)
	}
}

// surplus says which are more than keptGone, the oldest. The lock is held.
func (m *Manager) surplus() []string {
	if len(m.gone) <= keptGone {
		return nil
	}
	ks := make([]string, 0, len(m.gone))
	for k := range m.gone {
		ks = append(ks, k)
	}
	slices.SortFunc(ks, func(a, b string) int { return cmp.Or(m.gone[b].When.Compare(m.gone[a].When), cmp.Compare(a, b)) })
	return ks[keptGone:]
}

// bury keeps the description of something that was removed.
func (m *Manager) bury(g Gone) error {
	g.When = time.Now().UTC().Truncate(time.Second)
	g = g.forget()
	b, err := json.Marshal(g)
	if err != nil {
		return err
	}
	k := goneKey(g.Name, g.Stack != nil)
	m.mu.Lock()
	prev, had := m.gone[k]
	m.gone[k] = g
	old := m.surplus()
	for _, o := range old {
		delete(m.gone, o)
	}
	m.mu.Unlock()
	for _, o := range old { // saved together with the new one
		os.Remove(m.goneFile(o))
	}
	if err := m.store(m.goneFile(k), b); err != nil {
		m.mu.Lock()
		if delete(m.gone, k); had {
			m.gone[k] = prev
		}
		m.mu.Unlock()
		return err
	}
	return nil
}

// Forget removes such a description.
func (m *Manager) Forget(name string, stack bool) error {
	k := goneKey(name, stack)
	m.mu.Lock()
	_, ok := m.gone[k]
	delete(m.gone, k)
	m.mu.Unlock()
	if !ok {
		return nil
	}
	return m.store(m.goneFile(k), nil)
}

// Removed lists them, the last one first.
func (m *Manager) Removed() []Gone {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Gone{}
	for _, g := range m.gone {
		if time.Since(g.When) < year {
			out = append(out, g)
		}
	}
	slices.SortFunc(out, func(a, b Gone) int { return cmp.Or(b.When.Compare(a.When), cmp.Compare(a.Name, b.Name)) })
	return out
}

// Take copies secret values from another app, for a copy of it.
func (m *Manager) Take(a *App, from string) error {
	m.mu.Lock()
	old, ok := m.apps[from]
	m.mu.Unlock()
	if !ok {
		return fmt.Errorf("there is no app %s", from)
	}
	a.unhide(old)
	if slices.ContainsFunc(a.Vars, func(v Variable) bool { return v.Value == Hidden }) {
		return errors.New("a secret value is missing")
	}
	return nil
}

// Settle says that a container or group is as the list describes it, or that its owner wants
// it as it is.
func (m *Manager) Settle(name string, stack bool, from, recipe string) error {
	m.mu.Lock()
	a, ok := m.apps[name]
	x, ok2 := m.stacks[name]
	m.mu.Unlock()
	if stack && ok2 {
		x.From, x.Recipe = from, recipe
		if err := x.save(m.stackDir(name)); err != nil {
			return err
		}
		m.mu.Lock()
		m.stacks[name] = x
		m.mu.Unlock()
		return m.Persist()
	}
	if stack || !ok {
		return fmt.Errorf("there is no %s", name)
	}
	a.From, a.Recipe = from, recipe
	return m.describe(a)
}
