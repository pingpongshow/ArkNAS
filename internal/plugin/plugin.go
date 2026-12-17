// Package plugin runs additions that others have written. Each one says what it needs, a
// person agrees to that, and then it runs in a container that gets this and nothing else. It
// talks to the server through a socket of its own, on which it may do only what was agreed.
package plugin

import (
	"errors"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/BurntSushi/toml"

	"arrayinspect/internal/access"
	"arrayinspect/internal/docker"
)

// Manifest is the file with which an author describes a plugin.
type Manifest struct {
	Schema  int    `toml:"schema" json:"schema"` // 1
	ID      string `toml:"id" json:"id"`         // such as "weather"
	Name    string `toml:"name" json:"name"`
	Version string `toml:"version" json:"version"`
	Author  string `toml:"author" json:"author"`
	About   string `toml:"about" json:"about"`
	Home    string `toml:"home,omitempty" json:"home,omitempty"` // where its source and help are
	Image   string `toml:"image" json:"image"`                   // the container's
	Command string `toml:"command,omitempty" json:"command,omitempty"`
	Needs   Needs  `toml:"needs" json:"needs"`
	Page    int    `toml:"page,omitempty" json:"page,omitempty"`           // the port in the container where it has a page of its own
	Tile    string `toml:"tile,omitempty" json:"tile,omitempty"`           // the title of its tile on the dashboard
	Ask     []Ask  `toml:"settings,omitempty" json:"settings"`             // what the owner can set
	Memory  int    `toml:"memory_mb,omitempty" json:"memory_mb,omitempty"` // at most. Without it, 512
}

// Needs is what a person agrees to.
type Needs struct {
	API     []string `toml:"api,omitempty" json:"api"`                   // such as "storage:read"
	Network bool     `toml:"network,omitempty" json:"network,omitempty"` // the internet and the home network
	Notices bool     `toml:"notices,omitempty" json:"notices,omitempty"` // may tell the owner something
	Keep    bool     `toml:"keep,omitempty" json:"keep,omitempty"`       // a folder of its own, at /data
	Folders []Folder `toml:"folders,omitempty" json:"folders"`
	Devices []Device `toml:"devices,omitempty" json:"devices"`
	Host    string   `toml:"host,omitempty" json:"host,omitempty"` // why it needs full control of the server, if it does
}

// Folder is one of the server's. The owner chooses which.
type Folder struct {
	Inside string `toml:"inside" json:"inside"`
	Why    string `toml:"why" json:"why"`
	Write  bool   `toml:"write,omitempty" json:"write,omitempty"`
}

// Device is hardware, such as /dev/ttyUSB0.
type Device struct {
	Path string `toml:"path" json:"path"`
	Why  string `toml:"why" json:"why"`
}

// Ask is a setting. The program gets it as a variable.
type Ask struct {
	Key   string   `toml:"key" json:"key"` // such as "CITY"
	Title string   `toml:"title" json:"title"`
	Help  string   `toml:"help,omitempty" json:"help,omitempty"`
	Kind  string   `toml:"kind,omitempty" json:"kind,omitempty"` // "text", "number", "yes", "secret" or "choice"
	Of    []string `toml:"of,omitempty" json:"of,omitempty"`     // for a choice
	Usual string   `toml:"usual,omitempty" json:"usual,omitempty"`
	Must  bool     `toml:"must,omitempty" json:"must,omitempty"`
}

// Size is how long a manifest may be.
const Size = 64 << 10

var (
	ids  = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,38}[a-z0-9])?$`)
	keys = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,60}$`)
	devs = regexp.MustCompile(`^/dev/[A-Za-z0-9][A-Za-z0-9/_.-]{0,100}$`)
)

// ErrNewer is in the error of a manifest with fields this version doesn't know.
var ErrNewer = errors.New("needs a newer ArkNAS")

// Parse reads a manifest. What it doesn't know is a mistake, because it might be a need.
func Parse(text string) (Manifest, error) {
	var x Manifest
	if len(text) > Size {
		return x, errors.New("the description is too long")
	}
	m, err := toml.Decode(text, &x)
	if err != nil {
		return x, fmt.Errorf("this isn't the description of a plugin: %w", err)
	}
	if u := m.Undecoded(); len(u) > 0 {
		return x, fmt.Errorf("%w: the description has %q, which this version doesn't know", ErrNewer, u[0].String())
	}
	return x, x.Valid()
}

func line(s string, least, most int) bool {
	n := utf8.RuneCountInString(s)
	return utf8.ValidString(s) && n >= least && n <= most && !strings.ContainsFunc(s, unicode.IsControl) && strings.TrimSpace(s) == s
}

// Valid checks a manifest.
func (x Manifest) Valid() error {
	if x.Schema != 1 {
		return fmt.Errorf("the description is for another version of ArkNAS (schema %d)", x.Schema)
	}
	if !ids.MatchString(x.ID) {
		return errors.New("the plugin's id has to be small letters, digits and hyphens")
	}
	for what, s := range map[string]string{"name": x.Name, "version": x.Version, "author": x.Author} {
		if !line(s, 1, 60) {
			return fmt.Errorf("the plugin has no %s of up to 60 letters", what)
		}
	}
	if !line(x.About, 1, 500) {
		return errors.New("the plugin has to say in up to 500 letters what it does")
	}
	if u, err := url.Parse(x.Home); x.Home != "" && (err != nil || u.Scheme != "https" || u.Host == "") {
		return errors.New("the plugin's home has to be an address with https://")
	}
	if x.Page < 0 || x.Page > 65535 || x.Page != 0 && !x.Needs.Network {
		return errors.New("a plugin with a page of its own needs the network")
	}
	if x.Tile != "" && !line(x.Tile, 1, 40) {
		return errors.New("the tile's title can have 40 letters")
	}
	if x.Memory != 0 && (x.Memory < 16 || x.Memory > 16384) {
		return errors.New("a plugin can have 16 MB to 16 GB of memory")
	}
	for _, r := range x.Needs.API {
		g, what, _ := strings.Cut(r, ":")
		if !slices.Contains(access.Groups, g) || what != "read" && what != "change" {
			return fmt.Errorf("%q isn't a right", r)
		}
		if g == "users" && what == "change" {
			return errors.New("a plugin can't change users, because it could make itself an administrator")
		}
	}
	if x.Needs.Host != "" && !line(x.Needs.Host, 10, 300) {
		return errors.New("the plugin has to say in one line why it needs full control")
	}
	taken := map[string]bool{"/data": true, socketInside: true}
	for _, f := range x.Needs.Folders {
		if f.Inside != path.Clean(f.Inside) || !strings.HasPrefix(f.Inside, "/") || f.Inside == "/" || !line(f.Inside, 2, 100) || taken[f.Inside] {
			return fmt.Errorf("%q can't be a folder in the plugin", f.Inside)
		}
		if taken[f.Inside] = true; !line(f.Why, 3, 200) {
			return fmt.Errorf("the plugin doesn't say why it needs the folder %s", f.Inside)
		}
	}
	for _, d := range x.Needs.Devices {
		if !devs.MatchString(d.Path) || path.Clean(d.Path) != d.Path || !line(d.Why, 3, 200) {
			return fmt.Errorf("the plugin doesn't say properly why it needs the device %q", d.Path)
		}
	}
	seen := map[string]bool{"TZ": true}
	for _, a := range x.Ask {
		if !keys.MatchString(a.Key) || seen[a.Key] || strings.HasPrefix(a.Key, "ARKNAS_") {
			return fmt.Errorf("%q can't be the name of a setting", a.Key)
		}
		if seen[a.Key] = true; !line(a.Title, 1, 100) || a.Help != "" && !line(a.Help, 1, 400) {
			return fmt.Errorf("the setting %s has no title", a.Key)
		}
		if !slices.Contains([]string{"", "text", "number", "yes", "secret", "choice"}, a.Kind) || (a.Kind == "choice") != (len(a.Of) > 0) {
			return fmt.Errorf("the setting %s isn't of a known kind", a.Key)
		}
		if a.Usual != "" {
			if err := a.fits(a.Usual); err != nil {
				return err
			}
		}
	}
	return x.app(Installed{}, "/x", "/x").Valid()
}

// fits checks the value of a setting.
func (a Ask) fits(v string) error {
	if v == "" {
		if a.Must {
			return fmt.Errorf("%s is missing", a.Title)
		}
		return nil
	}
	bad := !line(v, 1, 2000)
	switch a.Kind {
	case "number":
		_, err := strconv.ParseFloat(v, 64)
		bad = err != nil
	case "yes":
		bad = v != "yes" && v != "no"
	case "choice":
		bad = !slices.Contains(a.Of, v)
	}
	if bad {
		return fmt.Errorf("%q doesn't fit to %s", v, a.Title)
	}
	return nil
}

// Wants says in plain words what a person agrees to. The second list is what could harm the
// server.
func (x Manifest) Wants() (plain, grave []string) {
	parts := map[string]string{"system": "the server itself", "settings": "settings", "storage": "disks, the array and pools", "shares": "shares", "users": "users", "network": "the network", "docker": "containers", "vms": "virtual machines", "backup": "backups"}
	if x.Needs.Host != "" {
		grave = append(grave, "It gets full control of the server, and can read and change everything on it. Its reason: "+x.Needs.Host)
	}
	for _, r := range x.Needs.API {
		g, what, _ := strings.Cut(r, ":")
		p := parts[g]
		if p == "" {
			p = g
		}
		switch {
		case what == "read":
			plain = append(plain, "It may see everything about "+p)
		case g == "docker", g == "vms", g == "system":
			grave = append(grave, "It may change "+p+". With that it could get full control of the server")
		case g == "storage":
			grave = append(grave, "It may change "+p+". With that it could delete everything there")
		default:
			grave = append(grave, "It may change "+p)
		}
	}
	for _, f := range x.Needs.Folders {
		if f.Write {
			plain = append(plain, "It reads and changes files in a folder that you choose: "+f.Why)
		} else {
			plain = append(plain, "It reads files in a folder that you choose: "+f.Why)
		}
	}
	for _, d := range x.Needs.Devices {
		plain = append(plain, "It uses the device "+d.Path+": "+d.Why)
	}
	if x.Needs.Network {
		plain = append(plain, "It may use the internet and your home network")
	}
	if x.Needs.Notices {
		plain = append(plain, "It may send you notices")
	}
	if x.Page != 0 {
		plain = append(plain, "It has a page of its own")
	}
	if x.Tile != "" {
		plain = append(plain, "It has a tile on the dashboard")
	}
	if x.Needs.Keep {
		plain = append(plain, "It keeps data in a folder of its own")
	}
	if len(plain)+len(grave) == 0 {
		plain = []string{nothing}
	}
	return plain, grave
}

const nothing = "It needs nothing"

// more says whether a newer version wants anything that the owner hasn't agreed to.
func (x Manifest) more(old Manifest) bool {
	a, b := x.Wants()
	c, d := old.Wants()
	for _, w := range append(a, b...) {
		if w != nothing && !slices.Contains(append(c, d...), w) {
			return true
		}
	}
	return x.Image != old.Image && repository(x.Image) != repository(old.Image)
}

// repository is an image's name without its version.
func repository(image string) string {
	image, _, _ = strings.Cut(image, "@")
	if i := strings.LastIndex(image, ":"); i > strings.LastIndex(image, "/") {
		image = image[:i]
	}
	return image
}

const (
	socketInside = "/run/arknas"
	// Prefix is how the containers of plugins are called.
	Prefix = "plugin-"
)

// app is the container for a plugin. at has the socket, and keep is the folder of its own.
func (x Manifest) app(i Installed, at, keep string) docker.App {
	a := docker.New(Prefix + x.ID)
	a.Image, a.Command, a.Comment, a.Start = x.Image, x.Command, x.About[:min(len(x.About), 200)], true
	a.Comment = strings.ToValidUTF8(a.Comment, "")
	a.Group, a.Network, a.Full = "Plugins", "none", x.Needs.Host != ""
	a.Memory, a.Renew = x.Memory, "no" // it's updated with its description
	if a.Memory == 0 {
		a.Memory = 512
	}
	a.Labels = map[string]string{docker.PluginLabel: x.ID}
	if x.Needs.Network {
		a.Network = "bridge"
	}
	if a.Full {
		a.Options = ""
	} else {
		a.Options = "--cap-drop=ALL --security-opt=no-new-privileges"
	}
	a.Folders = []docker.Folder{{Outside: at, Inside: socketInside}}
	if x.Needs.Keep {
		a.Folders = append(a.Folders, docker.Folder{Outside: keep, Inside: "/data"})
	}
	for _, f := range x.Needs.Folders {
		out := i.Folders[f.Inside]
		if out == "" {
			out = "/mnt/user/x" // only to check the rest
		}
		a.Folders = append(a.Folders, docker.Folder{Outside: out, Inside: f.Inside, ReadOnly: !f.Write})
	}
	for _, d := range x.Needs.Devices {
		a.Devices = append(a.Devices, docker.Device{Outside: d.Path})
	}
	a.Vars = []docker.Variable{{Name: "ARKNAS_API", Value: socketInside + "/api.sock"}, {Name: "ARKNAS_PLUGIN", Value: x.ID}}
	for _, s := range x.Ask {
		v, ok := i.Values[s.Key]
		if !ok {
			v = s.Usual
		}
		a.Vars = append(a.Vars, docker.Variable{Name: s.Key, Value: v, Secret: s.Kind == "secret"})
	}
	if x.Page != 0 {
		p := i.Port
		if p == 0 {
			p = x.Page
		}
		a.Ports = []docker.Port{{Outside: p, Inside: x.Page, Protocol: "tcp"}}
		a.Web = fmt.Sprintf("http://[IP]:[PORT:%d]/", x.Page)
	}
	return a
}
