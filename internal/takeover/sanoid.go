package takeover

import (
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// SnapRule is what the plugin Sanoid did with a dataset: how many snapshots it kept.
type SnapRule struct {
	Dataset  string   `json:"dataset"`
	Hours    int      `json:"hours"`
	Days     int      `json:"days"`
	Weeks    int      `json:"weeks"`
	Months   int      `json:"months"`
	Years    int      `json:"years"`
	Children bool     `json:"children"`
	Notes    []string `json:"notes"`
}

var datasetName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.:-]*(/[A-Za-z0-9_.: -]+)*$`)

// SnapRules reads the plans of Sanoid. Datasets for which it made no snapshots aren't in it.
func (f *Found) SnapRules() []SnapRule {
	files, _ := filepath.Glob(f.file("plugins", "*", "sanoid.conf"))
	if len(files) == 0 {
		return nil
	}
	return sanoid(sanoidParts(files[0]))
}

type sanoidPart struct {
	name string
	kv   map[string]string
}

// sanoidParts keeps the order, and names with any letters.
func sanoidParts(file string) (out []sanoidPart) {
	b, _ := read(file, mostFile)
	for _, l := range strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n") {
		if i := strings.IndexAny(l, "#;"); i >= 0 {
			l = l[:i]
		}
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "[") && strings.HasSuffix(l, "]") {
			out = append(out, sanoidPart{strings.TrimSpace(l[1 : len(l)-1]), map[string]string{}})
		} else if k, v, ok := strings.Cut(l, "="); ok && len(out) > 0 {
			out[len(out)-1].kv[strings.ToLower(strings.TrimSpace(k))] = strings.Trim(strings.TrimSpace(v), `"`)
		}
	}
	return out
}

func sanoid(parts []sanoidPart) (out []SnapRule) {
	tempts := map[string]map[string]string{}
	for _, p := range parts {
		if n, ok := strings.CutPrefix(p.name, "template_"); ok {
			tempts[n] = p.kv
		}
	}
	yes := func(s string) bool { s = strings.ToLower(s); return s == "yes" || s == "1" || s == "true" || s == "on" }
	for _, p := range parts {
		if strings.HasPrefix(p.name, "template_") || p.name == "version" || !datasetName.MatchString(p.name) {
			continue
		}
		// Sanoid's own usual numbers, then the templates in their order, then the dataset itself.
		kv := map[string]string{"hourly": "48", "daily": "90", "weekly": "0", "monthly": "6", "yearly": "0", "frequently": "0", "autosnap": "yes", "autoprune": "yes"}
		lay := func(m map[string]string) {
			for k, v := range m {
				if v != "" {
					kv[k] = v
				}
			}
		}
		lay(tempts["default"])
		for _, t := range strings.Split(p.kv["use_template"], ",") {
			lay(tempts[strings.TrimSpace(t)])
		}
		lay(p.kv)
		if !yes(kv["autosnap"]) {
			continue
		}
		r := SnapRule{Dataset: p.name, Notes: []string{}}
		rec := strings.ToLower(kv["recursive"])
		r.Children = yes(rec) || rec == "zfs"
		for _, x := range []struct {
			key  string
			to   *int
			most int
		}{{"hourly", &r.Hours, 500}, {"daily", &r.Days, 400}, {"weekly", &r.Weeks, 260}, {"monthly", &r.Months, 240}, {"yearly", &r.Years, 50}} {
			n, _ := strconv.Atoi(kv[x.key])
			*x.to = max(0, min(n, x.most))
		}
		if n, _ := strconv.Atoi(kv["frequently"]); n > 0 {
			r.Notes = append(r.Notes, "it also made snapshots every few minutes. Here it's every hour at most")
			r.Hours = max(r.Hours, 1)
		}
		if yes(kv["process_children_only"]) {
			r.Notes = append(r.Notes, "only the datasets in it had snapshots. Here it gets them too")
		}
		if !yes(kv["autoprune"]) {
			r.Notes = append(r.Notes, "old snapshots were never removed. Here those that the plan made are")
		}
		if r.Hours+r.Days+r.Weeks+r.Months+r.Years == 0 {
			continue
		}
		out = append(out, r)
	}
	return out
}

// Backups is what the plugin for backups had set up and what it knew.
func (f *Found) Backups() (config, known []byte) {
	config, _ = read(f.file("plugins", "unraid.backup", "config.json"), mostFile)
	known, _ = read(f.file("plugins", "unraid.backup", "state.json"), mostFile)
	return config, known
}
