package takeover

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"arrayinspect/internal/array"
	"arrayinspect/internal/docker"
	"arrayinspect/internal/mover"
	"arrayinspect/internal/network"
	"arrayinspect/internal/superblock"
	"arrayinspect/internal/unraidcfg"
	"arrayinspect/internal/ups"
)

// Found is what a copy of Unraid's settings says about the server itself.
type Found struct {
	*unraidcfg.Config
	dir     string
	ident   unraidcfg.KV
	share   unraidcfg.KV
	net     unraidcfg.KV
	dynamix map[string]unraidcfg.KV
}

// Open reads a copy.
func Load(dir string) (*Found, error) {
	root, err := Root(dir)
	if err != nil {
		return nil, err
	}
	c, err := unraidcfg.Read(dir)
	if err != nil {
		return nil, err
	}
	f := &Found{Config: c, dir: root}
	kv := func(n string) unraidcfg.KV {
		v, err := unraidcfg.ReadKV(filepath.Join(root, n))
		if err != nil {
			return unraidcfg.KV{}
		}
		return v
	}
	f.ident, f.share, f.net = kv("ident.cfg"), kv("share.cfg"), kv("network.cfg")
	f.dynamix = sections(filepath.Join(root, "plugins", "dynamix", "dynamix.cfg"))
	return f, nil
}

// Dir is the folder with the copy of Unraid's own settings.
func (f *Found) Dir() string { return f.dir }

// HasArray reports whether Unraid had an array with disks.
func (f *Found) HasArray() bool {
	b, err := read(f.file("super.dat"), mostFile)
	if err != nil {
		return false
	}
	s, err := superblock.Parse(b)
	return err == nil && slices.ContainsFunc(s.Disks[:], func(d superblock.Disk) bool { return d.ID != "" })
}

func (f *Found) file(p ...string) string { return filepath.Join(append([]string{f.dir}, p...)...) }

func (f *Found) text(p ...string) string {
	b, _ := read(f.file(p...), mostFile)
	return strings.ReplaceAll(string(b), "\r\n", "\n")
}

// HasVPN says whether there was a tunnel of WireGuard. Only its presence was copied.
func (f *Found) HasVPN() bool { return f.there("wireguard", "wg0.conf") }

func (f *Found) there(p ...string) bool {
	m, _ := filepath.Glob(f.file(p...))
	return len(m) > 0
}

func sections(file string) map[string]unraidcfg.KV {
	out := map[string]unraidcfg.KV{}
	b, _ := read(file, mostFile)
	at := ""
	for _, l := range strings.Split(string(b), "\n") {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "[") && strings.HasSuffix(l, "]") {
			at = l[1 : len(l)-1]
			continue
		}
		if k, v, ok := strings.Cut(l, "="); ok && !strings.HasPrefix(l, "#") && !strings.HasPrefix(l, ";") {
			if out[at] == nil {
				out[at] = unraidcfg.KV{}
			}
			out[at][strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"`)
		}
	}
	return out
}

// ---- the server itself

// Name is how the server is called in the network.
func (f *Found) Name() string { return strings.ToLower(f.ident["NAME"]) }

func (f *Found) Workgroup() string { return f.ident["WORKGROUP"] }
func (f *Found) Zone() string      { return f.ident["timeZone"] }

// TimeServers are the owner's own ones.
func (f *Found) TimeServers() []string {
	out := []string{}
	for i := 1; i <= 4; i++ {
		if s := f.ident[fmt.Sprintf("NTP_SERVER%d", i)]; s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

// Parity is the plan for checks. The note says what is different here.
func (f *Found) Parity() (s array.Schedule, note string) {
	p := f.dynamix["parity"]
	num := func(k string, low, high, other int) int {
		if n, err := strconv.Atoi(strings.Split(strings.Split(p[k], "-")[0], ",")[0]); err == nil && n >= low && n <= high {
			return n
		}
		return other
	}
	s = array.Schedule{Every: "off", Correct: p["write"] == "" && p["mode"] != ""}
	if t := strings.Fields(p["hour"]); len(t) == 2 { // minute and hour
		m, e1 := strconv.Atoi(t[0])
		h, e2 := strconv.Atoi(t[1])
		if e1 == nil && e2 == nil && m >= 0 && m < 60 && h >= 0 && h < 24 {
			s.From, s.To = h*60+m, h*60+m
		}
	}
	day := num("dotm", 1, 31, 1)
	if strings.HasPrefix(p["dotm"], "28-31") { // the last one
		day = 31
	}
	switch p["mode"] {
	case "", "0":
	case "1":
		s.Every, note = "week", "Unraid checked parity every day. Here once a week is the most"
	case "2":
		s.Every, s.Weekday = "week", time.Weekday(num("day", 0, 6, 0))
	case "3":
		s.Every, s.Day = "month", day
	case "4":
		s.Every, s.Day, s.Month = "year", day, time.Month(num("month", 1, 12, 1))
	default:
		s.Every, s.Day, note = "month", 1, "Unraid checked parity by a plan of your own, which can't be taken over. Here it's the first of every month"
	}
	return s, note
}

// Mover is when files are moved. It's nil if Unraid had no plan.
func (f *Found) Mover(was mover.Care) (c mover.Care, note string, ok bool) {
	c = was
	t := strings.Fields(f.share["shareMoverSchedule"])
	if len(t) != 5 {
		return c, "", false
	}
	minute, e1 := strconv.Atoi(t[0])
	hour, e2 := strconv.Atoi(t[1])
	odd := fmt.Sprintf("The plan of the mover, %q, can't be taken over exactly", strings.Join(t, " "))
	if e1 != nil || minute < 0 || minute > 59 {
		minute = 0
	}
	switch {
	case e1 == nil && e2 == nil && hour >= 0 && hour < 24 && t[2] == "*" && t[3] == "*":
		c.Every, c.At = "day", fmt.Sprintf("%02d:%02d", hour, minute)
		if d, err := strconv.Atoi(t[4]); err == nil && d >= 0 && d <= 7 {
			c.Every, c.Weekday = "week", strings.ToLower(time.Weekday(d%7).String())
		} else if t[4] != "*" {
			note = odd + ". Here it's every day"
		}
	case strings.HasPrefix(t[1], "*"):
		c.Every, c.At = "hour", fmt.Sprintf("00:%02d", minute)
		if t[1] != "*" {
			note = odd + ". Here it's every hour"
		}
	case e2 == nil && hour >= 0 && hour < 24:
		c.Every, c.At, note = "day", fmt.Sprintf("%02d:%02d", hour, minute), odd+". Here it's every day"
	default:
		return c, odd, false
	}
	return c, note, true
}

// ---- network

var ruled = regexp.MustCompile(`ATTR\{address\}=="([0-9A-Fa-f:]{17})".*NAME="(eth\d+)"`)

// Network is how the server was connected. sure is false if it isn't certain which card is which.
func (f *Found) Network(cards []network.Card) (c network.Config, notes []string, sure bool) {
	c = network.Config{Links: []network.Link{}, DNS: []string{}, Search: []string{}, Routes: []network.Route{}}
	if len(f.net) == 0 {
		return c, nil, false
	}
	macs := map[string]string{}
	for _, m := range ruled.FindAllStringSubmatch(f.text("network-rules.cfg"), -1) {
		macs[m[2]] = strings.ToLower(m[1])
	}
	sure = true
	for i, k := range cards { // Unraid counts them in the kernel's order, as long as there are no rules
		n := fmt.Sprintf("eth%d", i)
		if macs[n] == "" && len(macs) == 0 {
			macs[n] = k.MAC
			sure = sure && len(cards) == 1
		}
	}
	// Old systems have the first connection without a number.
	get := func(k string, at string) string {
		v, ok := f.net[k+"["+at+"]"]
		if !ok && at == "0" {
			v = f.net[k]
		}
		return v
	}
	count, _ := strconv.Atoi(f.net["SYSNICS"])
	count = min(max(count, 1), 16)
	for i := range count {
		at := strconv.Itoa(i)
		nics := strings.FieldsFunc(cmp.Or(get("BONDNICS", at), get("BRNICS", at), get("IFNAME", at), "eth"+at), func(r rune) bool { return r == ' ' || r == ',' })
		l := network.Link{Bridge: get("BRNAME", at) != "", Cards: []string{}, VLANs: []network.VLAN{}}
		for _, n := range nics {
			if strings.HasPrefix(n, "bond") || strings.HasPrefix(n, "br") {
				n = "eth" + at
			}
			if m := macs[n]; m != "" && slices.ContainsFunc(cards, func(k network.Card) bool { return strings.EqualFold(k.MAC, m) }) {
				l.Cards = append(l.Cards, m)
			} else if len(nics) == 1 || m != "" {
				notes = append(notes, "The network card "+n+" isn't in this server")
			}
		}
		if len(l.Cards) == 0 {
			continue
		}
		if len(l.Cards) > 1 {
			modes := []string{"balance-rr", "active-backup", "balance-xor", "broadcast", "802.3ad", "balance-tlb", "balance-alb"}
			l.Bond = "active-backup"
			if n, err := strconv.Atoi(get("BONDING_MODE", at)); err == nil && n >= 0 && n < len(modes) {
				l.Bond = modes[n]
			}
		}
		l.MTU, _ = strconv.Atoi(get("MTU", at))
		where := func(at string) network.Address {
			a := network.Address{Mode4: "none", Mode6: "none"}
			six := get("PROTOCOL", at)
			switch ip := get("IPADDR", at); {
			case get("USE_DHCP", at) == "yes" && six != "ipv6":
				a.Mode4 = "dhcp"
			case ip != "" && six != "ipv6":
				if bits := width(get("NETMASK", at)); bits > 0 {
					a.Mode4, a.IP4, a.Gateway4 = "static", fmt.Sprintf("%s/%d", ip, bits), get("GATEWAY", at)
				}
			}
			switch ip := get("IPADDR6", at); {
			case six != "ipv6" && six != "ipv4+ipv6":
			case get("USE_DHCP6", at) == "yes":
				a.Mode6 = "auto"
			case ip != "":
				a.Mode6, a.IP6, a.Gateway6 = "static", ip+"/"+cmp.Or(get("NETMASK6", at), "64"), get("GATEWAY6", at)
			}
			return a
		}
		l.At = where(at)
		for k := 1; k < 64; k++ {
			n := fmt.Sprintf("%d,%d", i, k)
			if id, err := strconv.Atoi(get("VLANID", n)); err == nil {
				l.VLANs = append(l.VLANs, network.VLAN{ID: id, Bridge: l.Bridge, At: where(n)})
			}
		}
		c.Links = append(c.Links, l)
	}
	for i := 1; i <= 4; i++ {
		if d := f.net[fmt.Sprintf("DNS_SERVER%d", i)]; d != "" {
			if _, err := netip.ParseAddr(d); err == nil {
				c.DNS = append(c.DNS, d)
			}
		}
	}
	return c, notes, sure
}

func width(mask string) int {
	if n, err := strconv.Atoi(mask); err == nil && n > 0 && n <= 32 {
		return n
	}
	a, err := netip.ParseAddr(mask)
	if err != nil || !a.Is4() {
		return 0
	}
	n, b := 0, a.As4()
	for i := 0; i < 32 && b[i/8]&(0x80>>(i%8)) != 0; i++ {
		n++
	}
	return n
}

// ---- Docker

// Image is the file or folder in which Docker kept everything.
func (f *Found) Image() string { return clean(f.Docker["DOCKER_IMAGE_FILE"]) }

// VMImage is the same for virtual machines.
func (f *Found) VMImage() string { return clean(f.VMs["IMAGE_FILE"]) }

func clean(p string) string {
	if p = filepath.Clean(p); !strings.HasPrefix(p, "/mnt/") {
		return ""
	}
	return p
}

// Template is a container's description, and what Docker itself knew about it.
type Template struct {
	App   docker.App
	Notes []string
	Was   *Box // nil if there was no such container
}

// Apps translates the templates. boxes may be nil if Docker's files can't be read; then it
// isn't known which containers there were.
func (f *Found) Apps(boxes []Box) (out []Template, bad []string) {
	fs, _ := filepath.Glob(f.file("plugins", "dockerMan", "templates-user", "*.xml"))
	seen := map[string]bool{}
	for _, x := range fs {
		b, err := read(x, mostFile)
		if err != nil {
			bad = append(bad, filepath.Base(x)+": "+err.Error())
			continue
		}
		a, notes, err := docker.FromUnraid(b)
		if err != nil || a.Name == "" {
			bad = append(bad, filepath.Base(x)+": it isn't a template")
			continue
		}
		if seen[a.Name] { // Unraid also goes by the name
			continue
		}
		seen[a.Name] = true
		t := Template{App: a, Notes: notes}
		// One of a Compose project whose file Docker doesn't know is made from its template.
		if i := slices.IndexFunc(boxes, func(b Box) bool { return b.Name == a.Name && (b.Group == "" || len(b.Files) == 0) }); i >= 0 {
			t.Was = &boxes[i]
			t.App.Start, t.App.Order, t.App.Wait = t.Was.Start || t.Was.Group != "" && t.Was.Always, t.Was.Order, t.Was.Wait
			if t.Was.Group != "" {
				t.Notes = append(t.Notes, "Made from its template, not as part of the Compose project "+t.Was.Group)
			}
			if t.Was.Local {
				t.App.Renew = "no"
				t.Notes = append(t.Notes, "Its image was made on Unraid, so it isn't updated by itself")
			}
		}
		out = append(out, t)
	}
	return out, bad
}

var direct = regexp.MustCompile(`^(br|bond|eth|wlan)\d+(\.\d+)?$`)

// Networks are those that containers use and that have to be made first. parent translates
// the name of a connection.
func (f *Found) Networks(apps []docker.App, boxes []Box, parent func(string) string) (out []docker.Network, notes []string) {
	names := map[string]bool{}
	for _, a := range apps {
		if n := a.Network; !slices.Contains([]string{"", "bridge", "host", "none"}, n) && !strings.HasPrefix(n, "container:") {
			names[n] = true
		}
	}
	for _, n := range slices.Sorted(maps.Keys(names)) {
		x := docker.Network{Name: n, Driver: "bridge"}
		for _, b := range boxes {
			if j, ok := b.Joined[n]; ok && j.Subnet() != "" {
				x.Subnet, x.Gateway = j.Subnet(), j.Gateway
			}
		}
		if direct.MatchString(n) {
			x.Driver, x.Parent = "macvlan", parent(n)
			if f.Docker["DOCKER_NETWORK_TYPE"] == "1" {
				x.Driver = "ipvlan"
			}
			if x.Subnet == "" && f.net["IPADDR[0]"] != "" && !strings.Contains(n, ".") {
				if p := (Net{f.net["IPADDR[0]"], f.net["GATEWAY[0]"], width(f.net["NETMASK[0]"])}); p.Subnet() != "" {
					x.Subnet, x.Gateway = p.Subnet(), p.Gateway
				}
			}
			if x.Subnet == "" {
				notes = append(notes, "It isn't known which addresses the network "+n+" has. Add it in Docker's settings before its containers")
				continue
			}
		}
		if err := x.Valid(); err != nil {
			x.Gateway = ""
			if err := x.Valid(); err != nil {
				notes = append(notes, "The network "+n+" can't be taken over: "+err.Error())
				continue
			}
		}
		out = append(out, x)
	}
	return out, notes
}

// Groups are the projects of the Compose plugin.
func (f *Found) Groups(boxes []Box) (out []docker.Stack, notes map[string][]string) {
	notes = map[string][]string{}
	fs, _ := filepath.Glob(f.file("plugins", "compose.manager", "projects", "*"))
	for _, d := range fs {
		if s, err := os.Stat(d); err != nil || !s.IsDir() {
			continue
		}
		get := func(dir string, names ...string) string {
			for _, n := range names {
				if b, err := read(filepath.Join(dir, n), 1<<20); err == nil {
					return strings.ReplaceAll(string(b), "\r\n", "\n")
				}
			}
			return ""
		}
		files := []string{"compose.yaml", "compose.yml", "docker-compose.yaml", "docker-compose.yml"}
		title := cmp.Or(strings.TrimSpace(get(d, "name")), filepath.Base(d))
		x := docker.Stack{Name: plainName(title), Compose: get(d, files...), Env: get(d, ".env"), Comment: strings.TrimSpace(get(d, "description")), Start: strings.TrimSpace(get(d, "autostart")) == "true"}
		if at := clean(strings.TrimSpace(get(d, "indirect"))); at != "" && x.Compose == "" { // its files are elsewhere
			x.Compose, x.Env = get(at, files...), cmp.Or(x.Env, get(at, ".env"))
			if x.Compose == "" {
				notes[x.Name] = append(notes[x.Name], "Its files are in "+at+", which can't be read. Start the storage first")
			}
		}
		// The plugin makes one for each project, with no more in it than names and pictures.
		if x.Override = get(d, "compose.override.yaml", "compose.override.yml", "docker-compose.override.yaml", "docker-compose.override.yml"); !says(x.Override) {
			x.Override = ""
		}
		// Docker names what belongs together after the project.
		if i := slices.IndexFunc(boxes, func(b Box) bool { return b.Group != "" && plainName(b.Group) == x.Name }); i >= 0 {
			x.Name = boxes[i].Group
		}
		out = append(out, x)
	}
	// Projects that were started with Compose itself. Their file stays where it is, and ArkNAS
	// keeps a copy of it: paths such as ./data still lead to the project's folder.
	for _, b := range boxes {
		if b.Group == "" || slices.ContainsFunc(out, func(x docker.Stack) bool { return x.Name == b.Group }) || notes[b.Group] != nil {
			continue
		}
		var all []Box
		for _, o := range boxes {
			if o.Group == b.Group {
				all = append(all, o)
			}
		}
		i := slices.IndexFunc(all, func(o Box) bool { return len(o.Files) > 0 })
		if i < 0 {
			continue // its containers may have templates
		}
		x, why := project(all[i])
		if why != "" {
			notes[b.Group] = []string{why}
			continue
		}
		x.Start = slices.ContainsFunc(all, func(o Box) bool { return o.Always || o.Start })
		if slices.ContainsFunc(all, func(o Box) bool { return o.Local }) {
			x.Renew = "no" // what was made there isn't loaded from anywhere
		}
		out = append(out, x)
	}
	return out, notes
}

// under is put before the paths of pools. Tests have their own.
var under = "/"

// project makes a group of a Compose project from the files that Docker says it had.
func project(b Box) (x docker.Stack, why string) {
	x.Name = b.Group
	if len(b.Files) > 2 {
		return x, "Its containers were made from " + strings.Join(b.Files, ", ") + ". A group can have two files"
	}
	home := clean(cmp.Or(b.Home, filepath.Dir(b.Files[0])))
	if home == "" || strings.Count(home, "/") < 3 {
		return x, "Its folder " + cmp.Or(b.Home, filepath.Dir(b.Files[0])) + " isn't on a pool or in a share"
	}
	get := func(p string) (string, string) {
		at := clean(p)
		if !filepath.IsAbs(p) {
			at = clean(filepath.Join(home, p))
		}
		if at == "" {
			return "", "Its file " + p + " isn't on a pool or in a share"
		}
		f, err := read(filepath.Join(under, at), 1<<18)
		if err != nil {
			return "", "Its file " + at + " can't be read. Start the storage first"
		}
		return strings.ReplaceAll(string(f), "\r\n", "\n"), ""
	}
	if x.Compose, why = get(b.Files[0]); why != "" {
		return x, why
	}
	if len(b.Files) == 2 {
		if x.Override, why = get(b.Files[1]); why != "" {
			return x, why
		}
	}
	switch {
	case len(b.EnvFiles) > 1:
		return x, "It used the values of " + strings.Join(b.EnvFiles, ", ") + ". A group can have one such file"
	case len(b.EnvFiles) == 1:
		if x.Env, why = get(b.EnvFiles[0]); why != "" {
			return x, why
		}
	default:
		x.Env, _ = get(filepath.Join(home, ".env"))
	}
	x.Home = home
	if strings.Contains(x.Compose, "build:") || strings.Contains(x.Override, "build:") {
		x.Renew = "no" // what was made here isn't loaded from anywhere
	}
	return x, ""
}

// says tells whether there is anything but comments in a file.
func says(s string) bool {
	for _, l := range strings.Split(s, "\n") {
		l, _, _ = strings.Cut(l, "#")
		if l = strings.TrimSpace(l); l != "" && l != "---" && l != "services:" && l != "services: {}" && l != "{}" {
			return true
		}
	}
	return false
}

var odd = regexp.MustCompile(`[^a-z0-9_-]+`)

// plainName is what Compose makes of a project's name.
func plainName(s string) string {
	return strings.TrimLeft(odd.ReplaceAllString(strings.ToLower(s), ""), "_-")
}

// ---- what only the owner can decide about

// Script is one of the User Scripts plugin.
type Script struct {
	Name   string `json:"name"`
	Says   string `json:"says,omitempty"`
	When   string `json:"when"`
	Text   string `json:"text"`
	Plan   string `json:"plan"`   // the same here, or empty if there is nothing like it
	Unraid bool   `json:"unraid"` // it uses commands that only Unraid has
}

// Scripts lists them, and the lines that were added to the file that Unraid runs at its start.
func (f *Found) ScriptList() []Script {
	var plans map[string]struct {
		Script    string `json:"script"`
		Frequency string `json:"frequency"`
		Custom    string `json:"custom"`
	}
	json.Unmarshal([]byte(f.text("plugins", "user.scripts", "schedule.json")), &plans)
	out := []Script{}
	fs, _ := filepath.Glob(f.file("plugins", "user.scripts", "scripts", "*", "script"))
	for _, x := range fs {
		d := filepath.Base(filepath.Dir(x))
		s := Script{Name: cmp.Or(strings.TrimSpace(f.text("plugins", "user.scripts", "scripts", d, "name")), d), Says: strings.TrimSpace(f.text("plugins", "user.scripts", "scripts", d, "description")), When: "by hand", Plan: "hand", Text: f.text("plugins", "user.scripts", "scripts", d, "script")}
		for _, p := range plans {
			if filepath.Base(filepath.Dir(p.Script)) == d && p.Frequency != "" && p.Frequency != "disabled" {
				s.When = p.Frequency
				s.Plan = map[string]string{"hourly": "47 * * * *", "daily": "40 4 * * *", "weekly": "30 4 * * 0", "monthly": "20 4 1 * *", "start": "storage", "boot": "first", "stop": "close", "custom": p.Custom}[p.Frequency] // Unraid's times
				s.When = cmp.Or(map[string]string{"start": "when the array starts", "boot": "when the array starts for the first time", "stop": "when the array stops"}[p.Frequency], p.Frequency)
				if p.Frequency == "custom" {
					s.When = "custom: " + p.Custom
				}
			}
		}
		s.Unraid = unraidcfg.Only(s.Text)
		out = append(out, s)
	}
	var more []string
	for _, l := range strings.Split(f.text("go"), "\n") {
		if t := strings.TrimSpace(l); t != "" && !strings.HasPrefix(t, "#") && !strings.Contains(t, "/usr/local/sbin/emhttp") {
			more = append(more, l)
		}
	}
	if len(more) > 0 {
		t := strings.Join(more, "\n")
		out = append(out, Script{Name: "go", Says: "Lines that were added to the file that Unraid runs when it starts", When: "at the start", Plan: "boot", Text: t, Unraid: unraidcfg.Only(t)})
	}
	return out
}

// apcupsd is what Unraid's settings for its UPS say, if it watched one.
func (f *Found) apcupsd() unraidcfg.KV {
	u, err := unraidcfg.ReadKV(f.file("plugins", "dynamix.apcupsd", "dynamix.apcupsd.cfg"))
	if err != nil || u["SERVICE"] != "enable" {
		return nil
	}
	return u
}

// serialUPS says whether Unraid watched a UPS at a serial port.
func (f *Found) serialUPS() bool {
	u := f.apcupsd()
	if u == nil {
		return false
	}
	return slices.Contains([]string{"smart", "simple", "custom"}, strings.ToLower(u["UPSCABLE"])) || slices.Contains([]string{"apcsmart", "dumb"}, strings.ToLower(u["UPSTYPE"])) || strings.Contains(u["DEVICE"], "tty")
}

// UPS is Unraid's UPS as this server's settings: one at USB, or one that another computer
// watches with apcupsd. One at a serial port, or one that Unraid asked another way (SNMP, for
// example), isn't taken over, and neither is none.
func (f *Found) UPS() (ups.Settings, bool) {
	u := f.apcupsd()
	if u == nil || f.serialUPS() {
		return ups.Settings{}, false
	}
	number := func(k string, most int) int {
		n, _ := strconv.Atoi(strings.TrimSpace(u[k]))
		return min(max(n, 0), most)
	}
	s := ups.Usual()
	s.Charge, s.Minutes = number("BATTERYLEVEL", 95), number("MINUTES", 600)
	s.After = (number("TIMEOUT", 1440*60) + 59) / 60 // Unraid counts seconds
	cable, kind := strings.ToLower(u["UPSCABLE"]), strings.ToLower(u["UPSTYPE"])
	switch {
	case kind == "usb" || kind == "modbus" && cable == "usb":
		s.Mode, s.Cut = "usb", strings.EqualFold(u["KILLUPS"], "yes") // not shared, until the owner says so
	case kind == "net":
		host, port := strings.TrimSpace(u["DEVICE"]), ups.PortAPC
		if h, p, err := net.SplitHostPort(host); err == nil {
			n, err := strconv.Atoi(p)
			if err != nil {
				return ups.Settings{}, false
			}
			host, port = h, n
		}
		if host == "" {
			return ups.Settings{}, false
		}
		s.Mode, s.Host, s.Port = "apcupsd", host, port
	default:
		return ups.Settings{}, false
	}
	if s.Valid() != nil {
		return ups.Settings{}, false
	}
	return s, true
}

// UPSText says in a few words what is set for a UPS.
func UPSText(s ups.Settings) string {
	var where string
	switch s.Mode {
	case "usb":
		where = "by USB"
	case "apcupsd":
		where = fmt.Sprintf("at %s:%d (apcupsd)", s.Host, s.Port)
	case "network":
		where = fmt.Sprintf("at %s:%d (NUT)", s.Host, s.Port)
	default:
		return "none"
	}
	var off []string
	if s.Charge > 0 {
		off = append(off, fmt.Sprintf("%d%% charge", s.Charge))
	}
	if s.Minutes > 0 {
		off = append(off, fmt.Sprintf("%d minutes left", s.Minutes))
	}
	if s.After > 0 {
		off = append(off, fmt.Sprintf("%d minutes on battery", s.After))
	}
	t := where + ", off at " + strings.Join(off, " or ")
	if s.Cut {
		t += ", then the UPS switches off"
	}
	if s.Share {
		t += ", shared with other computers"
	}
	return t
}

// Others says what else was set up there and isn't taken over.
func (f *Found) Others() (out []string) {
	for _, x := range []struct {
		there bool
		says  string
	}{
		{f.there("wireguard", "wg[1-9]*.conf"), "A WireGuard VPN is set up on Unraid, with more than one tunnel. Only the first one can be taken over"},
		{f.there("ssl", "certs", "*.pem"), "Unraid's certificate isn't taken over. This server has one of its own, and you can add yours in the settings"},
		{f.there("ssh", "root", "authorized_keys"), "SSH keys aren't taken over. Add them under \"Management access\" in the settings"},
		{f.there("modprobe.d", "*.conf"), "There are settings for the kernel's drivers, such as for passing a graphics card to a machine"},
		{f.Passthrough, "Some devices were kept for virtual machines. Here that happens by itself when a machine uses one"},
		{f.Domain || f.ident["SECURITY"] == "ads", "The server was in a Windows domain (Active Directory). Join it again in the settings, because the password for that isn't on the stick. Its people then keep their files"},
		{strings.TrimSpace(f.text("smb-extra.conf")) != "", "There are extra settings for Samba (smb-extra.conf). Look through them, and add what you still need on the page for sharing"},
		{len(f.dynamix["notify"]) > 0, "Ways of getting messages have to be set up again, because their passwords aren't read"},
		{f.serialUPS(), "The UPS at a serial port isn't taken over. Only one at USB or in the network works here"},
	} {
		if x.there {
			out = append(out, x.says)
		}
	}
	return out
}
