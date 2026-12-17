package docker

import (
	"cmp"
	"encoding/xml"
	"fmt"
	"html"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// template is a container's description for Unraid. There are an old and a new form, and
// many files have both.
type template struct {
	XMLName     xml.Name `xml:"Container"`
	Version     string   `xml:"version,attr"`
	Name        string
	Repository  string
	Network     string
	MyIP        string
	MyMAC       string
	Shell       string
	Privileged  string
	Overview    string
	Requires    string
	Icon        string
	WebUI       string
	Project     string
	Support     string
	Registry    string
	ReadMe      string
	DonateLink  string
	Extra       string `xml:"ExtraParams"`
	Post        string `xml:"PostArgs"`
	CPUset      string
	Description string
	Category    string
	Tailscale   string `xml:"TailscaleEnabled"`
	TailName    string `xml:"TailscaleHostname"`
	TailServe   string `xml:"TailscaleServe"`
	TailPort    string `xml:"TailscaleServePort"`
	TailExit    string `xml:"TailscaleExitNodeIP"`
	TailHome    string `xml:"TailscaleLANAccess"`
	Config      []struct {
		Name        string `xml:",attr"`
		Target      string `xml:",attr"`
		Default     string `xml:",attr"`
		Mode        string `xml:",attr"`
		Description string `xml:",attr"`
		Type        string `xml:",attr"`
		Display     string `xml:",attr"`
		Required    string `xml:",attr"`
		Mask        string `xml:",attr"`
		Value       string `xml:",chardata"`
	}
	Networking struct {
		Mode    string
		Publish struct {
			Port []struct{ HostPort, ContainerPort, Protocol string }
		}
	}
	Data struct {
		Volume []struct{ HostDir, ContainerDir, Mode string }
	}
	Environment struct {
		Variable []struct{ Name, Value string }
	}
}

var (
	markup  = regexp.MustCompile(`(?s)<[^>]*>|\[/?(b|u|i|br|span[^\]]*|color[^\]]*|font[^\]]*)\]`)
	connect = regexp.MustCompile(`^docker network connect (?:--ip[= ](\S+) )?(\S+) (\S+)$`)
)

// prose takes the formatting out of a text. It's shown as it is, and never as a web page.
func prose(s string) string {
	s = html.UnescapeString(markup.ReplaceAllString(html.UnescapeString(s), " "))
	return strings.Join(strings.Fields(s), " ")
}

// FromUnraid translates a template. The notes say what can't be taken over, or what the
// owner should look at.
func FromUnraid(b []byte) (a App, notes []string, err error) {
	var t template
	d := xml.NewDecoder(strings.NewReader(string(b)))
	d.Strict = false
	d.Entity = xml.HTMLEntity
	if err := d.Decode(&t); err != nil {
		return a, nil, fmt.Errorf("this isn't a container's template: %w", err)
	}
	note := func(f string, x ...any) { notes = append(notes, fmt.Sprintf(f, x...)) }
	trim := strings.TrimSpace
	a = New(trim(t.Name))
	a.Image = trim(t.Repository)
	a.Comment = prose(cmp.Or(t.Overview, t.Description))
	if r := []rune(a.Comment); len(r) > 600 {
		a.Comment = string(r[:600]) + " \u2026"
	}
	if i := trim(t.Icon); strings.HasPrefix(i, "http://") || strings.HasPrefix(i, "https://") {
		a.Icon = i
	}
	a.Pages = Pages{Project: page(t.Project), Support: page(t.Support), More: page(t.ReadMe), Registry: page(t.Registry), Donate: page(t.DonateLink)}
	if w := trim(t.WebUI); strings.HasPrefix(w, "http://") || strings.HasPrefix(w, "https://") {
		a.Web = w
	} else if w != "" {
		note("The address of its page, %q, isn't a web address", w)
	}
	a.Category = category(t.Category)
	a.Full = strings.EqualFold(trim(t.Privileged), "true")
	a.Restart = "never" // what Docker does if nothing is said
	a.Network = strings.ToLower(trim(cmp.Or(t.Network, t.Networking.Mode, "bridge")))
	if n := trim(t.Network); n != "" && !slices.Contains([]string{"bridge", "host", "none"}, a.Network) {
		a.Network = n // others have capitals that count
	}
	for _, ip := range strings.FieldsFunc(t.MyIP, func(r rune) bool { return r == ' ' || r == ',' }) {
		if x, err := netip.ParseAddr(ip); err == nil && x.Is4() && a.Address == "" {
			a.Address = ip
		} else {
			note("The address %s isn't taken over. Only one of the older kind is possible", ip)
		}
	}
	if a.Network == "bridge" && a.Address != "" {
		a.Address = ""
	}
	if s := trim(t.Shell); s != "" && s != "sh" && regexp.MustCompile(`^[a-z/]+$`).MatchString(s) {
		a.Shell = s
	}
	a.CPUs = trim(t.CPUset)
	if strings.EqualFold(trim(t.Tailscale), "true") {
		// There it runs inside the container, and here on the server. So it's a new device.
		a.Tail = strings.ToLower(cmp.Or(trim(t.TailName), a.Name))
		a.Tail = strings.Trim(regexp.MustCompile(`[^a-z0-9]+`).ReplaceAllString(a.Tail, "-"), "-")
		if p, err := strconv.Atoi(trim(t.TailPort)); err == nil && p > 0 && p < 65536 && slices.Contains([]string{"serve", "funnel"}, trim(t.TailServe)) {
			a.TailWeb = p
		}
		if special := a.Network == "host" || a.Network == "none" || strings.HasPrefix(a.Network, "container:"); special || !tailName.MatchString(a.Tail) {
			a.Tail, a.TailWeb = "", 0
			note("It can't be a Tailscale device of its own here, because of its network or its name")
		} else {
			if ip, err := netip.ParseAddr(trim(t.TailExit)); err == nil {
				a.TailExit, a.TailHome = ip.String(), strings.EqualFold(trim(t.TailHome), "true")
			}
			note("It's a device of its own at Tailscale. Sign in once more under Settings, Tailscale, Containers, and remove the old device in your Tailscale account")
			if trim(t.TailServe) == "funnel" {
				note("Its page was open to the whole internet by Tailscale. That isn't switched on by itself here. You can do it under Network and ports")
			}
		}
	}
	if r := prose(t.Requires); r != "" {
		a.Needs = r
		note("Its author says that it needs: %s", r)
	}
	a.MAC = trim(t.MyMAC)

	for _, c := range t.Config {
		value, target := trim(c.Value), trim(c.Target)
		var choices []string
		if def := trim(c.Default); strings.EqualFold(trim(c.Type), "variable") && strings.Contains(def, "|") { // several to choose from
			for _, x := range strings.Split(def, "|") {
				choices = append(choices, trim(x))
			}
			c.Default = choices[0]
			if value != "" && !slices.Contains(choices, value) {
				choices = append(choices, value)
			}
		}
		if value == "" {
			value = trim(c.Default)
		}
		h := Help{Title: prose(c.Name), Text: prose(c.Description), Required: strings.EqualFold(c.Required, "true"), Advanced: strings.HasPrefix(c.Display, "advanced"), Usual: trim(c.Default)}
		if strings.HasPrefix(h.Text, "Container ") && strings.HasSuffix(h.Text, target) || h.Title == target {
			h.Text = strings.TrimPrefix(h.Text, "Container Variable: "+target) // it says nothing new
		}
		switch strings.ToLower(trim(c.Type)) {
		case "port":
			in, e := strconv.Atoi(cmp.Or(target, value))
			out, e2 := strconv.Atoi(cmp.Or(value, "0"))
			if e != nil || e2 != nil {
				if f, g, e := ports(target); e == nil {
					if x, y, e := ports(value); e == nil && y-x == g-f && g-f < 200 {
						for n := 0; n <= g-f; n++ {
							a.Ports = append(a.Ports, Port{x + n, f + n, cmp.Or(strings.ToLower(trim(c.Mode)), "tcp"), h, false})
						}
						continue
					}
				}
				if value != "" {
					note("The port %s to %s isn't a number", value, target)
				}
				continue
			}
			a.Ports = append(a.Ports, Port{out, in, cmp.Or(strings.ToLower(trim(c.Mode)), "tcp"), h, false})
		case "path":
			if value == "" || target == "" {
				if h.Required {
					note("The folder for %s isn't given, but it's needed", cmp.Or(h.Title, target))
				}
				continue
			}
			a.folder(value, target, c.Mode, h)
		case "variable":
			if target == "" {
				continue
			}
			a.Vars = append(a.Vars, Variable{Name: target, Value: value, Secret: strings.EqualFold(c.Mask, "true"), Choices: choices, Help: h})
		case "label":
			if target != "" {
				if a.Labels == nil {
					a.Labels = map[string]string{}
				}
				a.Labels[target] = value
			}
		case "device":
			if value != "" {
				out, in, _ := strings.Cut(value, ":")
				a.Devices = append(a.Devices, Device{out, in, h})
			}
		default:
			note("The setting %q has the unknown type %q", c.Name, c.Type)
		}
	}
	if len(t.Config) == 0 { // the old form
		for _, p := range t.Networking.Publish.Port {
			in, e := strconv.Atoi(trim(p.ContainerPort))
			out, _ := strconv.Atoi(trim(p.HostPort))
			if e == nil {
				a.Ports = append(a.Ports, Port{out, in, cmp.Or(strings.ToLower(trim(p.Protocol)), "tcp"), Help{}, false})
			}
		}
		for _, v := range t.Data.Volume {
			if trim(v.HostDir) != "" && trim(v.ContainerDir) != "" {
				a.folder(trim(v.HostDir), trim(v.ContainerDir), v.Mode, Help{})
			}
		}
		for _, v := range t.Environment.Variable {
			if trim(v.Name) != "" {
				a.Vars = append(a.Vars, Variable{Name: trim(v.Name), Value: trim(v.Value)})
			}
		}
	}
	a.extra(trim(t.Extra), note)
	a.post(trim(t.Post), note)
	a.clean()
	a.look(note)
	if err := a.Valid(); err != nil {
		note("This has to be corrected before it can be used: %v", err)
	}
	return a, notes, nil
}

// category is the first of those that a template names, such as "MediaServer:Video Productivity:".
func category(s string) string {
	f := strings.Fields(s)
	if len(f) == 0 {
		return ""
	}
	c, _, _ := strings.Cut(f[0], ":")
	for _, x := range [][2]string{{"MediaServer", "Media"}, {"MediaApp", "Media"}, {"HomeAutomation", "Home automation"}, {"GameServers", "Games"}} {
		if c == x[0] {
			return x[1]
		}
	}
	return c
}

func (a *App) folder(out, in, mode string, h Help) {
	m := strings.Split(strings.ToLower(mode), ",")
	f := Folder{Outside: out, Inside: in, Help: h}
	for _, x := range m {
		switch strings.TrimSpace(x) {
		case "ro":
			f.ReadOnly = true
		case "slave", "rslave":
			f.Follow = true
		case "shared", "rshared":
			f.Share = true
		}
	}
	a.Folders = append(a.Folders, f)
}

// extra takes those options out that have a setting of their own.
func (a *App) extra(line string, note func(string, ...any)) {
	ws, err := words(line)
	if err != nil {
		a.Options = line
		return
	}
	var keep []string
	for i := 0; i < len(ws); i++ {
		k, v, has := strings.Cut(ws[i], "=")
		switch k {
		case "--restart", "--net", "--network", "--ip", "--name", "--hostname", "-h", "--memory", "-m", "--mac-address", "--pids-limit":
		default:
			keep = append(keep, ws[i])
			continue
		}
		if !has && i+1 < len(ws) {
			i++
			v = ws[i]
		}
		switch k {
		case "--restart":
			a.Restart = map[string]string{"no": "never", "always": "always", "unless-stopped": "always"}[v]
			a.Restart = cmp.Or(a.Restart, "crash")
		case "--net", "--network":
			a.Network = v
		case "--ip":
			a.Address = v
		case "--name":
		case "--mac-address":
			a.MAC = v
		case "--pids-limit":
			a.Pids, _ = strconv.Atoi(v)
		case "--hostname", "-h":
			keep = append(keep, "--hostname="+v)
		case "--memory", "-m":
			if n, err := amount(v); err == nil {
				a.Memory = int(n >> 20)
			} else {
				note("The memory limit %q can't be read", v)
			}
		}
	}
	for i, w := range keep {
		keep[i] = quote(w)
	}
	a.Options = strings.Join(keep, " ")
}

func quote(w string) string {
	if w != "" && !strings.ContainsAny(w, " \t\n\"'\\") {
		return w
	}
	return "'" + strings.ReplaceAll(w, "'", `'\''`) + "'"
}

// post is for what comes after the image's name. It's the command in the container, but
// Unraid gives the line to a shell, and some people write other commands behind it.
func (a *App) post(line string, note func(string, ...any)) {
	rest := regexp.MustCompile(`\s*(&&|;)\s*`).Split(line, -1)
	if len(rest) > 1 {
		line = rest[0]
		for _, c := range rest[1:] {
			c = strings.Join(strings.Fields(c), " ")
			if m := connect.FindStringSubmatch(c); m != nil && strings.EqualFold(strings.Trim(m[3], `"'`), a.Name) {
				a.Links = append(a.Links, Link{m[2], m[1]})
			} else if c != "" {
				note("This command after its start isn't taken over: %s", c)
			}
		}
	}
	a.Command = strings.TrimSpace(line)
}

// look finds what works differently here.
func (a App) look(note func(string, ...any)) {
	for _, f := range a.Folders {
		switch {
		case within(f.Outside, "/boot"):
			note("It wants %s, the boot stick of another system, which isn't there", f.Outside)
		case within(f.Outside, "/var/lib/docker"):
			note("It wants %s. Docker keeps its own files somewhere else on this system", f.Outside)
		case within(f.Outside, "/mnt/remotes"):
			note("It wants %s, a share of another computer. This system doesn't open those. Choose a folder on this server", f.Outside)
		case within(f.Outside, "/mnt/disks") || within(f.Outside, "/mnt/addons"):
			note("It wants %s, a place that isn't there by itself. Open the drive as a pool here, and change the folder", f.Outside)
		case within(f.Outside, "/usr/local/emhttp"):
			note("It wants %s, which only another system has", f.Outside)
		}
	}
	if n := a.Network; n != "bridge" && n != "host" && n != "none" && !strings.HasPrefix(n, "container:") {
		note("It's in the network %s. That network has to be made first, if it isn't there", n)
	}
	for _, l := range a.Links {
		note("It's also in the network %s. That network has to be made first, if it isn't there", l.Network)
	}
}
