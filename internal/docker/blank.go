package docker

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// A group from a list doesn't give its containers the values that are empty, since many programs
// take NAME= as a wrong value and don't start. A line of its env file such as
//
//	NAME="" # empty
//
// keeps those that come from NAME, for a program that reads an empty value as "off" or "none".
// One that the Compose file itself has empty, as NAME: "", is meant so and stays. Groups that
// somebody wrote get everything, as Compose has it.
var emptyMark = regexp.MustCompile(`(?m)^[ \t]*(?:export[ \t]+)?([A-Za-z_][A-Za-z0-9_]*)[ \t]*=[ \t]*(?:""|'')[ \t]+#[ \t]*empty[ \t]*\r?$`)

// keptEmpty are the names of an env file that are passed even when empty.
func keptEmpty(env string) []string {
	var out []string
	for _, m := range emptyMark.FindAllStringSubmatch(env, -1) {
		out = append(out, m[1])
	}
	return out
}

// dropBlank takes Compose's resolved file of a group and leaves out the environment values that
// are empty because the values they are made of are. raw is the same file without the values
// filled in, which says where each comes from. Without anything left out, the file is nil.
func dropBlank(resolved, raw []byte, keep []string) (run []byte, blank []string, err error) {
	var all map[string]any
	d := json.NewDecoder(bytes.NewReader(resolved))
	d.UseNumber()
	if err := d.Decode(&all); err != nil {
		return nil, nil, fmt.Errorf("the file can't be read: %w", err)
	}
	var r struct {
		Services map[string]struct{ Environment any }
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, nil, fmt.Errorf("the file can't be read: %w", err)
	}
	from := map[string]map[string]string{} // service, name: what it was written as
	for n, s := range r.Services {
		from[n] = written(s.Environment)
	}
	var refers *regexp.Regexp
	if len(keep) > 0 {
		q := make([]string, len(keep))
		for i, k := range keep {
			q[i] = regexp.QuoteMeta(k)
		}
		refers = regexp.MustCompile(`\$\{?(?:` + strings.Join(q, "|") + `)(?:[^A-Za-z0-9_]|$)`)
	}
	services, _ := all["services"].(map[string]any)
	for _, n := range sortedKeys(services) {
		s, _ := services[n].(map[string]any)
		env, _ := s["environment"].(map[string]any)
		for _, k := range sortedKeys(env) {
			if v, ok := env[k].(string); !ok || v != "" {
				continue
			}
			w := strings.ReplaceAll(from[n][k], "$$", "")
			if !strings.Contains(w, "$") || slices.Contains(keep, k) || refers != nil && refers.MatchString(w) {
				continue
			}
			delete(env, k)
			blank = append(blank, n+" "+k)
		}
	}
	if len(blank) == 0 {
		return nil, nil, nil
	}
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if err := e.Encode(all); err != nil {
		return nil, nil, err
	}
	return b.Bytes(), blank, nil
}

// written are the values of an environment as they are written, in either of Compose's forms.
func written(e any) map[string]string {
	out := map[string]string{}
	switch e := e.(type) {
	case []any:
		for _, l := range e {
			if s, ok := l.(string); ok {
				k, v, _ := strings.Cut(s, "=")
				out[k] = v
			}
		}
	case map[string]any:
		for k, v := range e {
			s, _ := v.(string)
			out[k] = s
		}
	}
	return out
}

func sortedKeys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}
