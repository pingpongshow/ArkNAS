package appstore

import (
	"arrayinspect/internal/firewall"
	"bytes"
	"image/png"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"arrayinspect/internal/docker"
)

func TestAll(t *testing.T) {
	kept := firewall.Reserved(firewall.World{})
	useProject(t)
	a := Around{Images: []string{"docker.io/gotson/komga:1.2"}, Names: []string{"immich"}}
	v, err := List(a, Want{})
	for err == nil && len(v.Apps) < v.Total {
		var more View
		more, err = List(a, Want{From: len(v.Apps)})
		v.Apps = append(v.Apps, more.Apps...)
	}
	if err != nil || len(v.Apps) < 50 || len(v.Apps) != v.Total {
		t.Fatal(len(v.Apps), err)
	}
	ports := map[string]string{}
	for _, i := range v.Apps {
		if i.Have != (i.ID == "komga" || i.ID == "immich") {
			t.Error(i.ID, "is it there?", i.Have)
		}
		if !slices.Contains(Kinds, i.Kind) || i.About == "" || !strings.HasPrefix(i.Page, "https://") || !strings.HasPrefix(i.Source, "https://") || i.Recipe == "" || !i.Many && i.Image == "" {
			t.Errorf("%+v", i)
		}
		r, err := Prepare(i.ID, Around{Zone: "Europe/Berlin", Host: "10.0.0.5"})
		if err != nil || (r.App == nil) == (r.Stack == nil) || len(r.Taken) != 0 {
			t.Fatal(i.ID, err, r)
		}
		for _, q := range r.Asks {
			if !strings.Contains("\n"+r.Stack.Env, "\n"+q.Name+"=") || q.Title == "" || q.Kind != "folder" && q.Kind != "text" {
				t.Error(i.ID, q)
			}
		}
		if _, err := png.Decode(bytes.NewReader(Picture(Ours+"/"+i.ID, ""))); err != nil {
			t.Error(i.ID, "has no picture", err)
		}
		if i.Many {
			if strings.ContainsAny(r.Stack.Env, "{}") || !strings.Contains(r.Stack.Env, "TZ=Europe/Berlin\n") || strings.Contains(r.Stack.Compose, "{data}") {
				t.Error(i.ID, r.Stack.Env)
			}
			if !regexp.MustCompile(`org\.arknas\.webui: "http://\[IP\]:\[PORT:(\d+|\$\{PORT\})\]/"`).MatchString(r.Stack.Compose) {
				t.Error(i.ID, "has no link to its page")
			}
			continue
		}
		a := *r.App
		for k := range a.Folders {
			if strings.Contains(a.Folders[k].Outside, "{") {
				t.Error(i.ID, a.Folders[k])
			}
			if a.Folders[k].Outside == "" {
				if !a.Folders[k].Required {
					t.Error(i.ID, "a folder that is chosen has to be required")
				}
				a.Folders[k].Outside = "/mnt/user/Films"
			}
		}
		for _, x := range a.Vars {
			if strings.Contains(x.Value, "{") || x.Secret && x.Required && len(x.Value) < 20 {
				t.Error(i.ID, x)
			}
		}
		if err := a.Valid(); err != nil {
			t.Error(i.ID, err)
		}
		// A program that needs more than usual says why in its note, which is shown first.
		if n := a.Risks(); len(n) > 0 && a.Network != "host" && i.Note == "" {
			t.Error(i.ID, "shouldn't need this:", n)
		}
		// Programs keep their usual ports, even if two of them have the same; whoever installs the
		// second one is told. Only the server's own ports can't be taken by anybody.
		for _, p := range a.Ports {
			k := p.Protocol + " " + strconv.Itoa(p.Outside)
			if by := kept[k]; by != "" {
				t.Errorf("%s wants %s, which the server keeps for %s", i.ID, k, by)
			}
			ports[k] = i.ID
		}
	}
}

func TestPrepare(t *testing.T) {
	useProject(t)
	r, err := Prepare("metube", Around{Names: []string{"metube", "metube-2"}, Ports: map[string]bool{"tcp 8081": true, "tcp 8082": true}, By: map[string]string{"tcp 8081": "calibre"}})
	if err != nil {
		t.Fatal(err)
	}
	a := r.App
	// A port that is taken stays, and says who has it and which one is free.
	if a.Name != "metube-3" || a.Folders[0].Outside != "/mnt/user/appdata/metube-3" || a.Ports[0].Outside != 8081 || a.Ports[0].Inside != 8081 ||
		len(r.Taken) != 1 || r.Taken[0].Outside != 8081 || r.Taken[0].By != "calibre" || r.Taken[0].Free != 8083 || r.Taken[0].Protocol != "tcp" {
		t.Errorf("%+v %+v", a, r.Taken)
	}
	if s, _ := Prepare("metube", Around{}); s.App.Ports[0].Outside != 8081 || len(s.Taken) != 0 {
		t.Error("the list itself was changed")
	}
	if _, err := Prepare("../x", Around{}); err == nil {
		t.Error("an unknown one")
	}
	if g, err := Prepare("immich", Around{Ports: map[string]bool{"tcp 2283": true}}); err != nil || !strings.Contains(g.Stack.Env, "PORT=2283\n") || len(g.Taken) != 1 || g.Taken[0].Free != 2284 || g.Taken[0].By != "another program" {
		t.Error(g, err)
	}
	// A name server: both of its ports are named.
	for used, said := range map[string]int{"udp 53": 1, "udp 54": 0} {
		p, err := Prepare("pihole", Around{Ports: map[string]bool{used: true}})
		if err != nil || p.App.Ports[0].Outside != 53 || p.App.Ports[1].Outside != 53 || len(p.Taken) != said {
			t.Error(used, p, err)
		}
	}
	g, err := Prepare("bookorbit", Around{Host: "10.0.0.5", Ports: map[string]bool{"tcp 3000": true}})
	if err != nil || !strings.Contains(g.Stack.Env, "ADDRESS=http://10.0.0.5\n") || !strings.Contains(g.Stack.Env, "PORT=3000\n") || len(g.Taken) != 1 {
		t.Error(g, err)
	}
	if o, err := Prepare("open-webui", Around{Host: "10.0.0.5"}); err != nil || o.App.Vars[0].Value != "http://10.0.0.5:11434" {
		t.Error(o, err)
	}
}

func TestWant(t *testing.T) {
	useProject(t)
	ids := func(w Want) string {
		v, err := List(Around{}, w)
		if err != nil || v.Total < len(v.Apps) || len(slices.Collect(maps.Keys(v.Counts))) != 6 {
			t.Error(v, err)
		}
		var out []string
		for _, i := range v.Apps {
			out = append(out, i.ID)
		}
		return strings.Join(out, " ")
	}
	for want, w := range map[string]Want{
		"sonarr":          {Find: "SONARR"},
		"emby immich":     {Find: "photos phones"},
		"komga nextcloud": {IDs: []string{"nextcloud", "komga", "nothing"}},
		"":                {Find: "nothing at all"},
		"minecraft":       {Kind: "Games"},
	} {
		got := ids(w)
		if want == "sonarr" { // others name it too
			got, _, _ = strings.Cut(got, " ")
		}
		if got != want {
			t.Errorf("%+v: %s", w, got)
		}
	}
	if n := len(strings.Fields(ids(Want{Good: true}))); n < 5 || n > 10 {
		t.Error(n)
	}
	if ids(Want{From: 1000}) != "" || len(strings.Fields(ids(Want{From: 30}))) != len(entries())-30 {
		t.Error("its pages")
	}
}

func TestNewer(t *testing.T) {
	useProject(t)
	r, _ := Prepare("komga", Around{Data: "/mnt/cache/programs"})
	a := *r.App
	if !strings.HasPrefix(a.Folders[0].Outside, "/mnt/cache/programs/komga") || a.From != "arknas/komga" || a.Recipe == "" {
		t.Errorf("%+v", a)
	}
	now := a
	now.Image, now.Recipe = "other/komga", "new"
	now.Ports = append(slices.Clone(a.Ports), docker.Port{Outside: 1, Inside: 1, Protocol: "tcp", Help: docker.Help{Title: "For tests"}})
	a.Ports[0].Outside = 999
	b, says := Newer(a, now)
	if len(says) != 2 || says[1] != "The port 1 is new (For tests)." || b.Ports[0].Outside != 999 || b.Recipe != "new" || b.Image != "other/komga" || len(a.Ports) == len(b.Ports) {
		t.Errorf("%v %+v", says, b)
	}
	x, says := NewerStack(docker.Stack{Compose: "a", Env: "A=1"}, docker.Stack{Compose: "b", Env: "A=2\nB=3\n", Recipe: "r"})
	if len(says) != 2 || x.Env != "A=1\nB=3\n" || x.Compose != "b" || x.Recipe != "r" {
		t.Errorf("%v %+v", says, x)
	}
	if _, ok := Find("arknas/komga"); !ok {
		t.Error("it's in the list")
	}
	if _, ok := Find("other/komga"); ok {
		t.Error("it's of another list")
	}
	for i, o := range old {
		if x, ok := Ended("docker.io/" + i + ":latest"); !strings.Contains(i, ".io/") && (!ok || x.Text == "") {
			t.Error(i)
		}
		if o.Instead != "" {
			if _, ok := Find("arknas/" + o.Instead); !ok {
				t.Error(i, "isn't in the list:", o.Instead)
			}
		}
	}
}

func entries() []entry { es, _ := all(); return es }
