package appstore

import (
	"fmt"
	"slices"
	"strings"

	"arrayinspect/internal/docker"
)

// Old is a program that its makers don't look after any more.
type Old struct {
	Text    string
	Instead string // the ID of another one in the list
}

// old are images without their versions.
var old = map[string]Old{
	"containrrr/watchtower":                {"Watchtower isn't looked after any more. ArkNAS itself can update containers at a time that you choose.", ""},
	"sctx/overseerr":                       {"Overseerr has become Seerr, which goes on with it and can take over its settings.", "seerr"},
	"lscr.io/linuxserver/overseerr":        {"Overseerr has become Seerr, which goes on with it and can take over its settings.", "seerr"},
	"fallenbagel/jellyseerr":               {"Jellyseerr has become Seerr, which goes on with it and can take over its settings.", "seerr"},
	"ghcr.io/fallenbagel/jellyseerr":       {"Jellyseerr has become Seerr, which goes on with it and can take over its settings.", "seerr"},
	"lscr.io/linuxserver/readarr":          {"Readarr isn't looked after any more.", ""},
	"ghcr.io/hotio/readarr":                {"Readarr isn't looked after any more.", ""},
	"linuxserver/letsencrypt":              {"This image is called lscr.io/linuxserver/swag now. Under its old name, it isn't updated any more.", ""},
	"bitwardenrs/server":                   {"This program is called Vaultwarden now. Its image is vaultwarden/server, and it goes on with the same files.", ""},
	"linuxserver/unifi-controller":         {"This image isn't updated any more. Its makers have lscr.io/linuxserver/unifi-network-application instead, which needs a database of its own.", ""},
	"lscr.io/linuxserver/unifi-controller": {"This image isn't updated any more. Its makers have lscr.io/linuxserver/unifi-network-application instead, which needs a database of its own.", ""},
}

// Ended says whether a program isn't looked after any more.
func Ended(image string) (Old, bool) {
	o, ok := old[bare(image)]
	return o, ok
}

// Find gives the program of the lists that something was made from, such as "arknas/immich".
func Find(from string) (Item, bool) {
	src, name, ok := strings.Cut(from, "/")
	es, _ := all()
	i := slices.IndexFunc(es, func(e entry) bool { return e.List == src && e.Name == name })
	if !ok || i < 0 {
		return Item{}, false
	}
	return es[i].Item, true
}

// Newer puts what is new in the list's description into an app's own. What its owner chose
// stays. The text says what differs.
func Newer(a docker.App, now docker.App) (docker.App, []string) {
	out := []string{}
	say := func(f string, x ...any) { out = append(out, fmt.Sprintf(f, x...)) }
	if a.Image != now.Image {
		say("The image is %s now, not %s.", now.Image, a.Image)
		a.Image = now.Image
	}
	a.Ports, a.Folders, a.Vars, a.Devices = slices.Clone(a.Ports), slices.Clone(a.Folders), slices.Clone(a.Vars), slices.Clone(a.Devices)
	if a.Network == "bridge" || now.Network != "bridge" {
		for _, p := range now.Ports {
			if !slices.ContainsFunc(a.Ports, func(q docker.Port) bool { return q.Inside == p.Inside && q.Protocol == p.Protocol }) {
				say("The port %d is new%s.", p.Inside, named(p.Title))
				a.Ports = append(a.Ports, p)
			}
		}
	}
	for _, f := range now.Folders {
		if !slices.ContainsFunc(a.Folders, func(g docker.Folder) bool { return g.Inside == f.Inside }) {
			say("The folder %s is new%s.", f.Inside, named(f.Title))
			a.Folders = append(a.Folders, f)
		}
	}
	for _, v := range now.Vars {
		// Whether an empty one is passed is the list's to say.
		if i := slices.IndexFunc(a.Vars, func(w docker.Variable) bool { return w.Name == v.Name }); i >= 0 {
			a.Vars[i].Empty = v.Empty
		}
		if !slices.ContainsFunc(a.Vars, func(w docker.Variable) bool { return w.Name == v.Name }) {
			say("The value %s is new%s.", v.Name, named(v.Title))
			a.Vars = append(a.Vars, v)
		}
	}
	for _, d := range now.Devices {
		if !slices.ContainsFunc(a.Devices, func(e docker.Device) bool { return e.Outside == d.Outside }) {
			say("The device %s is new.", d.Outside)
			a.Devices = append(a.Devices, d)
		}
	}
	if a.Options != now.Options && now.Options != "" {
		say("Its other options are “%s” now.", now.Options)
		a.Options = now.Options
	}
	if a.Command != now.Command && now.Command != "" {
		say("Its command is “%s” now.", now.Command)
		a.Command = now.Command
	}
	if !a.GPU.Same(now.GPU) && a.GPU != nil {
		say("What it needs for the graphics card changed.")
		a.GPU = now.GPU
	}
	if len(out) == 0 {
		say("Only explanations, or something that you have already, changed.")
	}
	a.From, a.Recipe = now.From, now.Recipe
	return a, out
}

func named(title string) string {
	if title == "" {
		return ""
	}
	return " (" + title + ")"
}

// NewerStack does the same for a group. Its file is the list's, and its values stay.
func NewerStack(x docker.Stack, now docker.Stack) (docker.Stack, []string) {
	out := []string{}
	if strings.TrimSpace(x.Compose) != strings.TrimSpace(now.Compose) {
		out = append(out, "Its Compose file is another one. What you changed in it has to be changed again, and belongs into the file for changes.")
		x.Compose = now.Compose
	}
	for l := range strings.Lines(now.Env) {
		n, _, ok := strings.Cut(l, "=")
		if !ok || strings.HasPrefix(x.Env, n+"=") || strings.Contains(x.Env, "\n"+n+"=") {
			continue
		}
		out = append(out, fmt.Sprintf("The value %s is new.", n))
		if x.Env != "" && !strings.HasSuffix(x.Env, "\n") {
			x.Env += "\n"
		}
		x.Env += l
	}
	if !x.GPU.Same(now.GPU) && x.GPU != nil {
		out = append(out, "What it needs for the graphics card changed.")
		x.GPU = now.GPU
	}
	if len(out) == 0 {
		out = append(out, "Only explanations, or something that you have already, changed.")
	}
	x.From, x.Recipe = now.From, now.Recipe
	return x, out
}

// Raw is a program's description as it's in the list, to read about it. What has to be chosen
// is empty.
func Raw(id string, a Around) (*Ready, error) {
	a.Ports, a.Names, a.Dry = nil, nil, true
	r, err := Prepare(id, a)
	if err != nil {
		return nil, err
	}
	if r.App != nil {
		for i, v := range r.App.Vars {
			if v.Secret {
				r.App.Vars[i].Value = ""
			}
		}
	}
	if r.Stack != nil { // passwords that were made up are of no use here
		var ls []string
		for l := range strings.Lines(r.Stack.Env) {
			if n, _, ok := strings.Cut(l, "="); ok && docker.Secretly(n) {
				l = n + "=x\n"
			}
			ls = append(ls, l)
		}
		r.Stack.Env = strings.Join(ls, "")
	}
	return r, nil
}
