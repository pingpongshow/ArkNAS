// Package appstore has the lists of programs and plugins that can be installed. They come
// from sources on the internet, such as the project's own list on GitHub.
package appstore

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"

	"arrayinspect/internal/docker"
)

// Kinds are the groups in which programs are shown.
var Kinds = []string{"Media", "Files", "Home", "Downloads", "Server", "Games"}

// Item is a program as it's shown in the list.
type Item struct {
	ID    string `toml:"-" json:"id"`   // unique in all lists
	Name  string `toml:"-" json:"name"` // in its own list
	Title string `toml:"title" json:"title"`
	Kind  string `toml:"kind" json:"kind"`
	About string `toml:"about" json:"about"`
	Note  string `toml:"note,omitempty" json:"note,omitempty"` // what one should know before
	// Finish is what one does in its console afterwards, such as signing in.
	Finish string `toml:"finish,omitempty" json:"finish,omitempty"`
	// Show are the values that the person needs, such as a password that was made up for its
	// administrator: they're shown after it's installed, and on its page.
	Show  []string `toml:"show,omitempty" json:"show,omitempty"`
	Image string   `toml:"-" json:"image,omitempty"`
	Page  string   `toml:"-" json:"page,omitempty"` // of the people who make it
	Many  bool     `toml:"-" json:"group"`          // several containers that belong together
	Have  bool     `toml:"-" json:"have"`           // there is one already

	Maker   string   `toml:"maker,omitempty" json:"maker,omitempty"`   // of the program
	Packer  string   `toml:"packer,omitempty" json:"packer,omitempty"` // of the image
	Licence string   `toml:"licence,omitempty" json:"licence,omitempty"`
	Source  string   `toml:"source,omitempty" json:"source,omitempty"` // where its code is
	Docs    string   `toml:"docs,omitempty" json:"docs,omitempty"`
	Help    string   `toml:"help,omitempty" json:"help,omitempty"`
	Good    bool     `toml:"good,omitempty" json:"good,omitempty"` // to begin with
	Needs   []string `toml:"needs,omitempty" json:"needs,omitempty"`
	ArkNAS  string   `toml:"arknas,omitempty" json:"-"` // the lowest version of ArkNAS it needs
	List    string   `toml:"-" json:"list"`             // that it's from
	Recipe  string   `toml:"-" json:"recipe"`           // changes with its description
}

// Ours is the list of the project, which a new server has. Containers made from a list are
// noted as "list/name".
const Ours = "arknas"

type entry struct {
	Item
	App   appEntry `toml:"app"`
	Group group    `toml:"group"`
	// Files are put into its own folder when it's installed, if they aren't there.
	Files []File `toml:"files"`
	// Owners are of its own folder (".") and those below it, such as "db" = "999:999". They're
	// set when a folder is made.
	Owners map[string]string `toml:"owners"`
	// Setup is run once in its container after it has started for the first time.
	Setup []Step `toml:"setup"`

	// goodAt and kindAt are its place in the list's featured.toml, from 1, or 0.
	goodAt, kindAt int
	// gpus are the graphics cards that it can use, from the list's gpu.toml.
	gpus      []GPUOption
	needsCard bool
}

type group struct {
	Project string `toml:"project"`
	Env     string `toml:"env"`
	Compose string `toml:"compose"`
	Asks    []Ask  `toml:"asks"`
	// NoPage says that it has no web page, such as a database or a sync server, so that it needs
	// no org.arknas.webui label.
	NoPage bool `toml:"no_page"`
	// Icons are the pictures of single containers, if they have others than the group.
	Icons map[string]string `toml:"icons"`
}

// Ask is a value of a group that can't be guessed.
type Ask struct {
	Name  string `toml:"name" json:"name"`
	Title string `toml:"title" json:"title"`
	Help  string `toml:"help,omitempty" json:"help,omitempty"`
	Kind  string `toml:"kind" json:"kind"` // "folder", "text" or "secret", which isn't shown
	// Optional ones may stay empty.
	Optional bool `toml:"optional,omitempty" json:"optional,omitempty"`
}

// AskKinds are the kinds of values that a group can ask for.
var AskKinds = []string{"folder", "text", "secret"}

// Ready is a program that only needs the owner's choices. One of both is there.
type Ready struct {
	Item
	App   *docker.App   `json:"app,omitempty"`
	Stack *docker.Stack `json:"stack,omitempty"`
	// Taken are its ports that somebody else has, with a free one for each. It can't be
	// installed before they're changed.
	Taken []docker.LookPort `json:"taken"`
	Asks  []Ask             `json:"asks"` // of a group
	Home  *HomeAt           `json:"home,omitempty"`
	// GPUs are the graphics cards that it can be set up for. The one that fits this server is
	// chosen already.
	GPUs *GPUChoice `json:"gpus,omitempty"`
}

// View is a part of the list.
type View struct {
	Kinds  []string       `json:"kinds"`
	Counts map[string]int `json:"counts"` // of each kind that has some
	Apps   []Item         `json:"apps"`
	Total  int            `json:"total"` // that fit what was asked for
	// Data is the usual place for the programs' own settings.
	Data string `json:"appdata"`
	// Share is whether there is a place for the programs' own settings.
	Share bool `json:"share"`
	// Lists are the titles of the lists that are on, by their short names.
	Lists map[string]string `json:"lists"`
}

// Around is what has to be known about the server.
type Around struct {
	Zone   string
	Host   string   // an address at which containers reach the server
	Names  []string // of containers and groups
	Images []string
	Ports  map[string]bool   // in use, such as "tcp 80"
	By     map[string]string // who has them, if that is known
	Data   string            // where programs keep their settings
	// Self is the name of one that is installed already, and Was its description, when a newer
	// one is looked for. Its own folder and the secrets that it has stay the same.
	Self string
	Was  *docker.App
	// Cards are the server's graphics cards, and GPU is what one that is installed was set up for.
	Cards []docker.Graphics
	GPU   *docker.GPU
	// Dry is for one that is only looked at: keys aren't made, only named.
	Dry bool
	// Home is the network in which containers get an address of their own at home, if there
	// is one, with a free address in it, its addresses, and whether the server reaches them.
	Home, HomeAddress, HomeSubnet string
	HomeReach                     bool
}

// HomeAt is the address of its own that a program wants at home. Without a Network, there is no
// such network yet.
type HomeAt struct {
	Network string `json:"network,omitempty"`
	Address string `json:"address,omitempty"`
	Subnet  string `json:"subnet,omitempty"`
	Reach   bool   `json:"reach"` // the server reaches it
}

// Want is what somebody looks for.
type Want struct {
	Find string   // words that all have to be somewhere
	Kind string   // one of Kinds
	IDs  []string // only these
	Good bool     // only those to begin with
	From int      // after so many
}

// Page is how many are shown at once.
const Page = 48

// Data is where programs usually keep their settings.
const Data = docker.Data

// dns is the port of name servers, which can only be reached there.
const dns = 53

// version changes when the description does in a way that counts.
func (e entry) version() string {
	if !e.Many {
		v := e.App.Version()
		if e.App.User != "" || len(e.App.Ranges) > 0 || len(e.Files) > 0 || len(e.Owners) > 0 || len(e.Setup) > 0 {
			s := sha256.Sum256(fmt.Appendf(nil, "%s %q %v %v %v%s", v, e.App.User, e.App.Ranges, e.Files, e.Owners, steps(e.Setup)))
			v = hex.EncodeToString(s[:8])
		}
		return v
	}
	s := sha256.Sum256([]byte(e.Group.Compose + "\x00" + e.Group.Env))
	if len(e.Files) > 0 || len(e.Owners) > 0 || len(e.Setup) > 0 {
		s = sha256.Sum256(fmt.Appendf(s[:], "%v %v%s", e.Files, e.Owners, steps(e.Setup)))
	}
	return hex.EncodeToString(s[:8])
}

// fits says how well a program fits some words. 0 is not at all.
func (i Item) fits(words []string) int {
	title, rest := strings.ToLower(i.Title+" "+i.ID), strings.ToLower(strings.Join([]string{i.About, i.Kind, i.Maker, i.Image}, " "))
	n := 1
	for _, w := range words {
		switch {
		case strings.HasPrefix(title, w):
			n += 3
		case strings.Contains(title, w):
			n += 2
		case !strings.Contains(rest, w):
			return 0
		}
	}
	return n
}

// Picture is that of a program in the lists, such as "arknas/immich". part is one container
// of a group, which may have a picture of its own.
func Picture(from, part string) []byte {
	src, name, _ := strings.Cut(from, "/")
	c := current.Load()
	if c == nil {
		return nil
	}
	i := slices.IndexFunc(c.apps, func(e entry) bool { return e.List == src && e.Name == name })
	if i < 0 {
		return nil
	}
	return c.icons[src+"/"+cmp.Or(c.apps[i].Group.Icons[part], name)]
}

// Logo is the picture of a program by its ID.
func Logo(id string) []byte {
	es, _ := all()
	if i := slices.IndexFunc(es, func(e entry) bool { return e.ID == id }); i >= 0 {
		return Picture(es[i].From(), "")
	}
	return nil
}

// From is what a container made from it is noted as, such as "arknas/immich".
func (i Item) From() string { return i.List + "/" + i.Name }

// List says what there is.
func List(a Around, w Want) (View, error) {
	v := View{Kinds: Kinds, Counts: map[string]int{}, Apps: []Item{}, Data: a.data(), Lists: map[string]string{}}
	if c := current.Load(); c != nil {
		maps.Copy(v.Lists, c.titles)
	}
	es, err := all()
	words := strings.Fields(strings.ToLower(w.Find))
	type hit struct{ at, n int }
	var hits []hit
	for at, e := range es {
		v.Counts[e.Kind]++
		n := e.fits(words)
		if n == 0 || w.Kind != "" && e.Kind != w.Kind || w.IDs != nil && !slices.Contains(w.IDs, e.ID) || w.Good && !e.Good {
			continue
		}
		hits = append(hits, hit{at, n})
	}
	// Without words, what the list puts first comes first: those that it features, in its order,
	// and among a kind then those to begin with. With words, featured ones only win between equals.
	place := func(e entry) (int, int) {
		at := e.goodAt
		if w.Kind != "" {
			at = e.kindAt
		}
		if at == 0 {
			at = 1 << 20
		}
		if w.Kind != "" && !e.Good {
			return at, 1
		}
		return at, 0
	}
	slices.SortStableFunc(hits, func(a, b hit) int {
		p, q := es[a.at], es[b.at]
		if c := cmp.Compare(b.n, a.n); c != 0 || len(words) > 0 {
			plain := func(e entry) int { return min(1, 1-min(e.goodAt, 1)) } // 0 if featured
			return cmp.Or(c, cmp.Compare(plain(p), plain(q)))
		}
		if w.Kind == "" && !w.Good {
			return 0 // the whole list stays in the order of titles
		}
		i, j := place(p)
		k, l := place(q)
		return cmp.Or(cmp.Compare(i, k), cmp.Compare(j, l))
	})
	v.Total = len(hits)
	from := min(max(0, w.From), len(hits))
	for _, h := range hits[from:min(len(hits), from+Page)] {
		e := es[h.at]
		i := e.Item
		i.Have = slices.Contains(a.Names, i.ID) || i.Image != "" && slices.ContainsFunc(a.Images, func(x string) bool { return bare(x) == bare(i.Image) })
		v.Apps = append(v.Apps, i)
	}
	return v, err
}

// bare is an image without its version.
func bare(s string) string {
	s, _, _ = strings.Cut(s, "@")
	if i := strings.LastIndexByte(s, ':'); i > strings.LastIndexByte(s, '/') {
		s = s[:i]
	}
	return strings.TrimPrefix(strings.TrimPrefix(s, "docker.io/"), "library/")
}

func (a Around) data() string { return cmp.Or(a.Data, Data) }

// Prepare makes a description of it that fits this server: with a free name, free ports, its
// time zone, and passwords that were made up.
func Prepare(id string, a Around) (*Ready, error) {
	es, err := all()
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(es, func(e entry) bool { return e.ID == id })
	if i < 0 {
		return nil, fmt.Errorf("there is no program %s in this list", id)
	}
	e := es[i]
	name := cmp.Or(a.Self, e.Name)
	for n := 2; a.Self == "" && slices.Contains(a.Names, name); n++ {
		name = e.Name + "-" + strconv.Itoa(n)
	}
	r := &Ready{Item: e.Item, Taken: []docker.LookPort{}, Asks: append([]Ask{}, e.Group.Asks...), GPUs: e.choice(a.Cards)}
	gpu := r.GPUs.pick(a)
	// A secret with a name that stands alone in a value is kept from the one installed.
	forms, _ := e.forms()
	made := &secrets{named: map[string]string{}, forms: forms, dry: a.Dry}
	if a.Was != nil {
		for _, v := range e.App.Vars {
			if n := alone(v.Value); n != "" {
				if i := slices.IndexFunc(a.Was.Vars, func(w docker.Variable) bool { return w.Name == v.Name }); i >= 0 && a.Was.Vars[i].Value != "" {
					made.named[n] = a.Was.Vars[i].Value
				}
			}
		}
	}
	fill := func(s string) string {
		s = strings.NewReplacer("{data}", path.Join(a.data(), name), "{zone}", a.Zone, "{host}", cmp.Or(a.Host, "127.0.0.1")).Replace(s)
		return made.fill(s)
	}
	used := maps.Clone(a.Ports)
	if used == nil {
		used = map[string]bool{}
	}
	// A port may be needed for both protocols, and then has to stay the same for both. A port
	// that is taken stays as it is, and is named: whoever installs it chooses another one.
	free := func(p int, protocols ...string) int {
		taken := func(p int) bool {
			return slices.ContainsFunc(protocols, func(x string) bool { return used[x+" "+strconv.Itoa(p)] })
		}
		if taken(p) {
			n := p + 1
			for n < 65535 && taken(n) {
				n++
			}
			for _, x := range protocols {
				if k := x + " " + strconv.Itoa(p); used[k] {
					r.Taken = append(r.Taken, docker.LookPort{Outside: p, Protocol: x, By: cmp.Or(a.By[k], "another program"), Free: n})
				}
			}
		}
		for _, x := range protocols {
			used[x+" "+strconv.Itoa(p)] = true
		}
		return p
	}
	if e.Many {
		s := docker.Stack{Name: name, Compose: e.Group.Compose, Comment: e.About, Start: true, From: e.From(), Recipe: e.Recipe, GPU: gpu}
		for l := range strings.Lines(e.Group.Env) {
			if p, ok := strings.CutPrefix(strings.TrimSpace(l), "PORT="); ok {
				n, _ := strconv.Atoi(p)
				l = fmt.Sprintf("PORT=%d\n", free(n, "tcp"))
			}
			s.Env += fill(l)
		}
		r.Stack = &s
		return r, made.err
	}
	x := e.App.App
	more, err := ranges(e.App.Ranges)
	if err != nil {
		return nil, err
	}
	x.Ports = append(slices.Clone(x.Ports), more...)
	if e.App.User != "" {
		x.Options = strings.TrimSpace("--user " + e.App.User + " " + x.Options)
	}
	x.Name, x.Comment, x.Start = name, e.About, true
	x.From, x.Recipe, x.GPU = e.From(), e.Recipe, gpu
	if gpu != nil && gpu.Image != "" {
		x.Image = gpu.Image
	}
	x.Folders, x.Vars, x.Devices = slices.Clone(x.Folders), slices.Clone(x.Vars), slices.Clone(x.Devices)
	if e.App.Home {
		r.Home = &HomeAt{Network: a.Home, Address: a.HomeAddress, Subnet: a.HomeSubnet, Reach: a.HomeReach}
		if a.Home != "" {
			x.Network, x.Address = a.Home, a.HomeAddress
		}
	}
	moved := map[int]int{}
	for i, p := range x.Ports {
		if e.App.Home { // its ports are on its own address
			break
		}
		if _, done := moved[p.Outside]; !done {
			var ps []string
			for _, q := range x.Ports {
				if q.Outside == p.Outside {
					ps = append(ps, q.Protocol)
				}
			}
			moved[p.Outside] = free(p.Outside, ps...)
		}
		x.Ports[i].Outside = moved[p.Outside]
	}
	for i := range x.Folders {
		x.Folders[i].Outside = fill(x.Folders[i].Outside)
	}
	for i := range x.Vars {
		x.Vars[i].Value = fill(x.Vars[i].Value)
	}
	x.Command, x.Options = fill(x.Command), fill(x.Options)
	r.App = &x
	return r, made.err
}
