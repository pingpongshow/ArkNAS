package appstore

import (
	"bytes"
	"cmp"
	"fmt"
	"image/png"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"arrayinspect/internal/docker"
)

// Problem is something wrong with a program of the project's list. check.py in the list's
// repository says the same, under the same rules, so that both find the same.
type Problem struct {
	ID   string `json:"id"`
	Rule string `json:"rule"`
	Text string `json:"text"`
}

// Rules that check.py has as well. The others need the server's own code.
var Shared = []string{"setup", "hash", "keys", "ask", "placeholder", "compose", "compose-var", "page", "folder", "secret", "secret-shared", "reserved", "options", "files"}

var (
	webLabel   = regexp.MustCompile(`org\.arknas\.webui: "https?://\[IP\]:\[PORT:([0-9]+|\$\{[A-Za-z0-9_]+\})\][^"]*"`)
	anyLabel   = regexp.MustCompile(`org\.arknas\.webui:`)
	composeVar = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)
	envLine    = regexp.MustCompile(`(?m)^\s*([A-Za-z_][A-Za-z0-9_]*)=`)
	publish    = regexp.MustCompile(`(^|\s)(-p|--publish)(\s|=|$)|(^|\s)-p[0-9]`)
	userOption = regexp.MustCompile(`(^|\s)(-u|--user)(\s|=|$)`)
)

// Lint looks at every program of the lists as the project's tests do. reserved are the ports
// that the server keeps, such as "tcp 22".
func Lint(reserved map[string]string) []Problem {
	var out []Problem
	es, err := all()
	if err != nil {
		return []Problem{{"", "read", err.Error()}}
	}
	for _, e := range es {
		say := func(rule, f string, x ...any) { out = append(out, Problem{e.ID, rule, fmt.Sprintf(f, x...)}) }
		if !strings.HasPrefix(e.Page, "https://") || !strings.HasPrefix(e.Source, "https://") {
			say("item", "it needs addresses with https:// of its page and its code")
		}
		if _, err := png.Decode(bytes.NewReader(Picture(e.List+"/"+e.ID, ""))); err != nil {
			say("picture", "it has no picture")
		}
		forms, _ := e.forms()
		hashes := func(t string, names []string) {
			for _, m := range hashMark.FindAllStringSubmatch(t, -1) {
				if !slices.Contains(HashKinds, m[1]) || !slices.Contains(names, m[2]) {
					say("hash", "%s needs a hash of %s and one of its values", m[0], strings.Join(HashKinds, ", "))
				}
			}
		}
		lone := map[string]bool{}
		// Where each secret with a name stands. One that stands in several places, in the command
		// or options, or within a value, has to be a value of its own, so that it can be kept.
		used := map[string]map[string]bool{}
		mark := func(t, place string) {
			for _, m := range secretMark.FindAllStringSubmatch(t, -1) {
				if m[4] != "" { // a password, which the program needs as one of its values
					if used[m[4]] == nil {
						used[m[4]] = map[string]bool{}
					}
					used[m[4]]["password"] = true
				}
				switch {
				case m[2] == "":
				case place == "value" && m[3] == "" && m[0] == strings.TrimSpace(t):
					lone[m[2]] = true
				case place == "value" && m[3] != "": // a part among the values is kept with them
				default:
					if used[m[2]] == nil {
						used[m[2]] = map[string]bool{}
					}
					used[m[2]][place] = true
				}
			}
		}
		for _, f := range e.Files {
			mark(f.Text, "file")
			for _, m := range envMark.FindAllStringSubmatch(f.Text, -1) {
				if !slices.ContainsFunc(e.App.Vars, func(v docker.Variable) bool { return v.Name == m[1] }) && !slices.Contains(envNames(e.Group.Env), m[1]) {
					say("files", "the file %s uses {env:%s}, which isn't one of its values", f.Path, m[1])
				}
			}
		}
		for i, x := range e.Setup {
			for _, w := range append(slices.Clone(x.Command), x.Entrypoint...) {
				mark(w, "setup")
				for _, m := range secretMark.FindAllStringSubmatch(w, -1) {
					if m[2] == "" {
						say("setup", "setup step %d makes a secret that nobody would know; give it a #name that stands alone as one of its values", i+1)
					}
				}
				for _, m := range envMark.FindAllStringSubmatch(w, -1) {
					if !slices.ContainsFunc(e.App.Vars, func(v docker.Variable) bool { return v.Name == m[1] }) && !slices.Contains(envNames(e.Group.Env), m[1]) {
						say("setup", "setup step %d uses {env:%s}, which isn't one of its values", i+1, m[1])
					}
				}
				if unknown(envMark.ReplaceAllString(secretMark.ReplaceAllString(strings.NewReplacer("{data}", "", "{zone}", "", "{host}", "").Replace(w), ""), "")) {
					say("setup", "setup step %d has a placeholder that isn't known", i+1)
				}
			}
			if e.Many && !slices.Contains(services(e.Group.Compose), x.Service) {
				say("setup", "setup step %d runs in %s, which isn't a service of the Compose file", i+1, x.Service)
			}
		}
		r, err := Prepare(e.ID, Around{Zone: "Europe/Berlin", Host: "10.0.0.5", Dry: true})
		if err != nil {
			say("prepare", "%v", err)
			continue
		}
		if e.Many {
			names := envNames(e.Group.Env)
			for _, q := range e.Group.Asks {
				if !slices.Contains(AskKinds, q.Kind) || q.Title == "" || !slices.Contains(names, q.Name) {
					say("ask", "the value %s needs a title, a kind of %s, and a line %s= in env", q.Name, strings.Join(AskKinds, ", "), q.Name)
				}
			}
			for l := range strings.Lines(e.Group.Env) {
				_, v, _ := strings.Cut(l, "=")
				mark(v, "value")
			}
			for _, l := range strings.Split(e.Group.Env, "\n") {
				for _, m := range secretMark.FindAllStringSubmatch(l, -1) {
					if manyLines(cmp.Or(m[1], forms[m[2]]), m[3]) {
						say("keys", "%s makes several lines, which can't stand in env; put it into a file", m[0])
					}
				}
			}
			hashes(e.Group.Env, names)
			if unknown(r.Stack.Env) {
				say("placeholder", "its env has a placeholder that isn't known")
			}
			if placeholder.MatchString(e.Group.Compose) {
				say("compose", "the Compose file has a placeholder; put it into env and use ${NAME}")
			}
			missing := map[string]bool{}
			for _, m := range composeVar.FindAllStringSubmatch(strings.ReplaceAll(e.Group.Compose, "$$", ""), -1) {
				if !slices.Contains(names, m[1]) && !missing[m[1]] {
					missing[m[1]] = true
					say("compose-var", "the Compose file uses ${%s}, which isn't in env", m[1])
				}
			}
			switch {
			case e.Group.NoPage && anyLabel.MatchString(e.Group.Compose):
				say("page", "it says no_page, but has an org.arknas.webui label")
			case !e.Group.NoPage && !webLabel.MatchString(e.Group.Compose):
				say("page", `it has no link to its page: a label org.arknas.webui: "http://[IP]:[PORT:${PORT}]/", or no_page = true`)
			}
		} else {
			a := *r.App
			for k, f := range a.Folders {
				if unknown(f.Outside) || f.Outside == "" && !f.Required {
					say("folder", "the folder %s is chosen by the owner, so it has to be required, or has an unknown placeholder", f.Inside)
				}
				if f.Outside == "" {
					a.Folders[k].Outside = "/mnt/user/Films"
				}
			}
			for k, v := range a.Vars {
				t := e.App.Vars[k].Value
				mark(t, "value")
				if unknown(v.Value) {
					say("placeholder", "the value %s has a placeholder that isn't known", v.Name)
				}
				if v.Secret && t != "" && !secretMark.MatchString(t) && !hashMark.MatchString(t) {
					say("secret", "the secret %s has a fixed value, the same on every server; leave it empty or use {secret}", v.Name)
				}
			}
			var vars []string
			for _, v := range e.App.Vars {
				vars = append(vars, v.Name)
			}
			for _, v := range e.App.Vars {
				hashes(v.Value, vars)
			}
			hashes(e.App.Command+" "+e.App.Options, vars)
			mark(e.App.Command, "command")
			mark(e.App.Options, "command")
			for _, m := range secretMark.FindAllStringSubmatch(e.App.Command+" "+e.App.Options, -1) {
				if m[2] == "" {
					say("secret-shared", "a secret in the command or options needs a #name, and has to stand alone as one of its values")
				}
			}
			if unknown(a.Command) || unknown(a.Options) {
				say("placeholder", "its command or options have a placeholder that isn't known")
			}
			if publish.MatchString(e.App.Options) {
				say("options", "ports are given as ports, not in options, so that they're checked")
			}
			if userOption.MatchString(e.App.Options) {
				say("options", "the user is given as user, not in options")
			}
			if err := a.Valid(); err != nil {
				say("valid", "%v", err)
			}
			// A program that needs more than usual says why in its note, which is shown first.
			if n := a.Risks(); len(n) > 0 && a.Network != "host" && e.Note == "" {
				say("risks", "it shouldn't need this: %v", n)
			}
			// Only the server's own ports can't be taken by anybody.
			for _, p := range a.Ports {
				if e.App.Home { // on its own address
					break
				}
				if by := reserved[p.Protocol+" "+strconv.Itoa(p.Outside)]; by != "" {
					say("reserved", "it wants %s %d, which the server keeps for %s", p.Protocol, p.Outside, by)
				}
			}
		}
		for _, n := range slices.Sorted(maps.Keys(used)) {
			if p := used[n]; !lone[n] && (len(p) > 1 || p["command"] || p["value"] || p["password"]) {
				say("secret-shared", "the secret #%s has to stand alone as one of its values, so that it can be kept", n)
			}
		}

	}
	return out
}

func envNames(env string) []string {
	var out []string
	for _, m := range envLine.FindAllStringSubmatch(env, -1) {
		out = append(out, m[1])
	}
	return out
}

// manyLines says whether a secret's part is several lines.
func manyLines(form, part string) bool {
	switch kind(form) {
	case "rsa2048", "rsa4096", "ec256":
		return part == "" || part == "public"
	case "cert":
		return part != "p12"
	}
	return false
}

var serviceLine = regexp.MustCompile(`^  ([A-Za-z0-9._-]+):`)

// services are those of a Compose file, as far as they can be told without reading it all.
func services(compose string) []string {
	var out []string
	in := false
	for l := range strings.Lines(compose) {
		l = strings.TrimRight(l, "\r\n")
		switch {
		case strings.HasPrefix(l, "services:"):
			in = true
		case l != "" && l[0] != ' ' && l[0] != '#':
			in = false
		case in:
			if m := serviceLine.FindStringSubmatch(l); m != nil {
				out = append(out, m[1])
			}
		}
	}
	return out
}
