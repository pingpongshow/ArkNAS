package docker

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// App is a container that was set up on the server's pages. This description is kept with
// the settings, and the container is made from it, again after each change.
type App struct {
	Name     string            `toml:"name" json:"name"`
	Image    string            `toml:"image" json:"image"`
	Comment  string            `toml:"comment,omitempty" json:"comment,omitempty"`
	Icon     string            `toml:"icon,omitempty" json:"icon,omitempty"` // where its picture is
	Web      string            `toml:"web,omitempty" json:"web,omitempty"`   // its own page, such as "http://[IP]:[PORT:8080]/"
	Pages    Pages             `toml:"pages,omitempty" json:"pages,omitzero"`
	Category string            `toml:"category,omitempty" json:"category,omitempty"` // such as "Media"
	Network  string            `toml:"network" json:"network"`                       // "bridge", "host", "none", "container:NAME" or one's own
	Address  string            `toml:"address,omitempty" json:"address,omitempty"`
	Links    []Link            `toml:"more_networks,omitempty" json:"more_networks,omitempty"`
	Ports    []Port            `toml:"ports,omitempty" json:"ports,omitempty"`
	Folders  []Folder          `toml:"folders,omitempty" json:"folders,omitempty"`
	Vars     []Variable        `toml:"variables,omitempty" json:"variables,omitempty"`
	Devices  []Device          `toml:"devices,omitempty" json:"devices,omitempty"`
	Labels   map[string]string `toml:"labels,omitempty" json:"labels,omitempty"`
	Full     bool              `toml:"privileged,omitempty" json:"privileged,omitempty"`     // it may do everything that the server may
	CPUs     string            `toml:"cpus,omitempty" json:"cpus,omitempty"`                 // which threads it may use, such as "0-3,8"
	Memory   int               `toml:"memory_mb,omitempty" json:"memory_mb,omitempty"`       // at most
	Options  string            `toml:"options,omitempty" json:"options,omitempty"`           // others, as for "docker run"
	Command  string            `toml:"command,omitempty" json:"command,omitempty"`           // instead of the image's own
	Shell    string            `toml:"shell,omitempty" json:"shell,omitempty"`               // for its console
	Restart  string            `toml:"restart" json:"restart"`                               // "crash", "always" or "never"
	Start    bool              `toml:"start" json:"start"`                                   // with the server
	Wait     int               `toml:"wait_seconds,omitempty" json:"wait_seconds,omitempty"` // before the next one is started
	Order    int               `toml:"order,omitempty" json:"order,omitempty"`               // smaller ones start first
	StopTime int               `toml:"stop_seconds,omitempty" json:"stop_seconds,omitempty"` // it gets to end by itself
	Renew    string            `toml:"updates,omitempty" json:"updates,omitempty"`           // by itself: "yes", "no", or as the settings say
	Group    string            `toml:"group,omitempty" json:"group,omitempty"`               // it's shown together with the others of this group
	MAC      string            `toml:"mac,omitempty" json:"mac,omitempty"`                   // a fixed one
	// Tail makes it a device of its own in the owner's Tailscale network, under this name. Others
	// reach the port TailWeb of it at https://.
	Tail    string `toml:"tailscale,omitempty" json:"tailscale,omitempty"`
	TailWeb int    `toml:"tailscale_web,omitempty" json:"tailscale_web,omitempty"`
	// Its page can also be open to the whole internet, by Tailscale's "Funnel". It can go out through
	// another device, and use the networks that others offer.
	TailOpen  bool   `toml:"tailscale_open,omitempty" json:"tailscale_open,omitempty"`
	TailExit  string `toml:"tailscale_exit,omitempty" json:"tailscale_exit,omitempty"`           // the address of that device
	TailHome  bool   `toml:"tailscale_exit_home,omitempty" json:"tailscale_exit_home,omitempty"` // but networks nearby are reached directly
	TailTakes bool   `toml:"tailscale_accept,omitempty" json:"tailscale_accept,omitempty"`
	Pids      int    `toml:"processes,omitempty" json:"processes,omitempty"` // at most. 0 is as the settings say, and -1 has no limit
	Needs     string `toml:"needs,omitempty" json:"needs,omitempty"`         // what its author says that it needs
	From      string `toml:"from,omitempty" json:"from,omitempty"`           // the list and the entry that it was made from, such as "arknas/jellyfin"
	Recipe    string `toml:"recipe,omitempty" json:"recipe,omitempty"`       // and the version of that entry
	// GPU is the graphics card that it was set up for. Without one, only what is said above counts.
	GPU *GPU `toml:"gpu,omitempty" json:"gpu,omitempty"`
}

// Link is another network of the same container.
type Link struct {
	Network string `toml:"network" json:"network"`
	Address string `toml:"address,omitempty" json:"address,omitempty"`
}

// Port leads from the server into the container.
type Port struct {
	Outside  int    `toml:"outside" json:"outside"`
	Inside   int    `toml:"inside" json:"inside"`
	Protocol string `toml:"protocol" json:"protocol"`
	Help
	// Local puts it only at 127.0.0.1, for the server's own programs, such as one before
	// which another program stands.
	Local bool `toml:"local,omitempty" json:"local,omitempty"`
}

// Folder is one of the server's, or a file, that the container sees too.
type Folder struct {
	Outside  string `toml:"outside" json:"outside"`
	Inside   string `toml:"inside" json:"inside"`
	ReadOnly bool   `toml:"read_only,omitempty" json:"read_only,omitempty"`
	Follow   bool   `toml:"follow,omitempty" json:"follow,omitempty"` // also shows what is mounted below it later
	Share    bool   `toml:"share,omitempty" json:"share,omitempty"`   // and the server sees what the container mounts there
	Help
}

// Variable is a setting that the program in the container reads.
type Variable struct {
	Name    string   `toml:"name" json:"name"`
	Value   string   `toml:"value" json:"value"`
	Secret  bool     `toml:"secret,omitempty" json:"secret,omitempty"`   // isn't shown
	Choices []string `toml:"choices,omitempty" json:"choices,omitempty"` // the values that make sense, if there are only a few
	// Empty passes it to a container from a list even when it's empty. Without it, an empty value
	// of such a container isn't passed at all, since many programs take "NAME=" as a wrong value.
	Empty bool `toml:"empty,omitempty" json:"empty,omitempty"`
	Help
}

// Device is hardware.
type Device struct {
	Outside string `toml:"outside" json:"outside"`
	Inside  string `toml:"inside,omitempty" json:"inside,omitempty"`
	Help
}

// Help is what the app's author says about a setting.
type Help struct {
	Title    string `toml:"title,omitempty" json:"title,omitempty"`
	Text     string `toml:"help,omitempty" json:"help,omitempty"`
	Required bool   `toml:"required,omitempty" json:"required,omitempty"`
	Advanced bool   `toml:"advanced,omitempty" json:"advanced,omitempty"`
	Usual    string `toml:"usual,omitempty" json:"usual,omitempty"` // the value that the author proposes
}

// Hidden stands for the value of a secret variable that isn't shown.
const Hidden = "••••••••"

// The labels by which containers are recognised again.
const (
	ours    = "org.arknas.app"
	content = "org.arknas.version" // of the description
	project = "com.docker.compose.project"
	service = "com.docker.compose.service"
)

var (
	names    = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)
	images   = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:/@-]{0,254}$`)
	varName  = regexp.MustCompile(`^[^=\x00\s][^=\x00\n]*$`)
	cpuList  = regexp.MustCompile(`^\d+(-\d+)?(,\d+(-\d+)?)*$`)
	restarts = []string{"crash", "always", "never"}
)

// New is an app with the usual settings.
func New(name string) App { return App{Name: name, Network: "bridge", Restart: "crash"} }

// clean brings what was typed into its usual form.
func (a *App) clean() {
	a.Name, a.Image, a.Network = strings.TrimSpace(a.Name), strings.TrimSpace(a.Image), cmp.Or(strings.TrimSpace(a.Network), "bridge")
	a.Restart = cmp.Or(a.Restart, "crash")
	a.MAC = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(a.MAC), "-", ":"))
	for i := range a.Ports {
		a.Ports[i].Protocol = cmp.Or(strings.ToLower(a.Ports[i].Protocol), "tcp")
	}
	for i := range a.Folders {
		f := &a.Folders[i]
		if strings.HasPrefix(f.Outside, "/") {
			f.Outside = path.Clean(f.Outside)
		}
		if f.Inside != "" {
			f.Inside = path.Clean(f.Inside)
		}
	}
}

// Valid says what is wrong with a description.
func (a App) Valid() error {
	if !names.MatchString(a.Name) || len(a.Name) < 2 {
		return fmt.Errorf("%q can't be a container's name. It may have letters, digits, and _ . -", a.Name)
	}
	if !slices.Contains(renewals, a.Renew) {
		return fmt.Errorf("updates can't be %q", a.Renew)
	}
	if !images.MatchString(a.Image) {
		return fmt.Errorf("%q isn't the name of an image", a.Image)
	}
	if !slices.Contains(restarts, a.Restart) {
		return fmt.Errorf("it can restart after a crash, always or never, not %q", a.Restart)
	}
	if a.CPUs != "" && !cpuList.MatchString(a.CPUs) {
		return fmt.Errorf("%q isn't a list of processor threads, such as 0-3,8", a.CPUs)
	}
	if a.Memory < 0 || a.Memory > 0 && a.Memory < 6 {
		return fmt.Errorf("it needs at least 6 MB of memory")
	}
	if a.Wait < 0 || a.Wait > 3600 || a.StopTime < 0 || a.StopTime > 3600 {
		return fmt.Errorf("waiting times can be up to an hour")
	}
	special := a.Network == "host" || a.Network == "none" || strings.HasPrefix(a.Network, "container:")
	if n, ok := strings.CutPrefix(a.Network, "container:"); !names.MatchString(n) && (ok || !names.MatchString(a.Network)) {
		return fmt.Errorf("%q can't be a network", a.Network)
	}
	if a.Address != "" && (special || a.Network == "bridge") {
		return fmt.Errorf("a fixed address is only possible in a network of your own")
	}
	if len(a.Links) > 0 && special {
		return fmt.Errorf("more networks aren't possible together with %q", a.Network)
	}
	if a.Tail == "" && a.TailWeb != 0 || a.TailWeb < 0 || a.TailWeb > 65535 {
		return fmt.Errorf("%d can't be the port of its page at Tailscale", a.TailWeb)
	}
	if a.Tail != "" && !tailName.MatchString(a.Tail) {
		return fmt.Errorf("%q can't be the name of a device. Use small letters, digits and -", a.Tail)
	}
	if a.Tail == "" && (a.TailOpen || a.TailExit != "" || a.TailTakes) || a.TailExit == "" && a.TailHome {
		return errors.New("these Tailscale settings are only for a container that is a device of its own")
	}
	if a.TailOpen && a.TailWeb == 0 {
		return errors.New("say which port its page has, before it's opened to the internet")
	}
	if ip, err := netip.ParseAddr(a.TailExit); a.TailExit != "" && (err != nil || ip.Zone() != "") {
		return fmt.Errorf("%q isn't the address of a Tailscale device", a.TailExit)
	}
	if a.Tail != "" && special {
		return fmt.Errorf("a Tailscale device of its own needs a network of its own, so it isn't possible together with %q", a.Network)
	}
	if a.MAC != "" {
		if h, err := net.ParseMAC(a.MAC); err != nil || len(h) != 6 || h[0]&1 != 0 {
			return fmt.Errorf("%q can't be a hardware address. It looks like 02:42:ac:11:00:02", a.MAC)
		}
		if special {
			return fmt.Errorf("a hardware address isn't possible together with %q", a.Network)
		}
	}
	if !limit(a.Pids) && a.Pids != -1 {
		return errPids
	}
	for _, l := range append([]Link{{a.Network, a.Address}}, a.Links...) {
		if l.Address != "" {
			if ip, err := netip.ParseAddr(l.Address); err != nil || !ip.Is4() {
				return fmt.Errorf("%q isn't an address such as 192.168.1.50", l.Address)
			}
		}
	}
	if !groupName(a.Group) {
		return fmt.Errorf("%q can't be the name of a group", a.Group)
	}
	seen := map[string]bool{}
	for _, p := range a.Ports {
		if p.Inside < 1 || p.Inside > 65535 || p.Outside < 0 || p.Outside > 65535 {
			return fmt.Errorf("ports are numbers from 1 to 65535")
		}
		if p.Protocol != "tcp" && p.Protocol != "udp" {
			return fmt.Errorf("a port is for tcp or udp, not %q", p.Protocol)
		}
		k := fmt.Sprintf("%d/%s", p.Outside, p.Protocol)
		if p.Outside != 0 && seen[k] {
			return fmt.Errorf("the port %s is in it twice", k)
		}
		seen[k] = true
	}
	for _, f := range a.Folders {
		if !path.IsAbs(f.Inside) || f.Inside == "/" {
			return fmt.Errorf("%q can't be a folder in the container", f.Inside)
		}
		if f.Outside == "" {
			return fmt.Errorf("say which folder of the server is to be %s", f.Inside)
		}
		if !path.IsAbs(f.Outside) && !names.MatchString(f.Outside) {
			return fmt.Errorf("%q isn't a folder on the server", f.Outside)
		}
		if path.IsAbs(f.Outside) {
			if err := banned(f.Outside); err != nil {
				return err
			}
		}
		if seen[f.Inside] {
			return fmt.Errorf("%s is in it twice", f.Inside)
		}
		seen[f.Inside] = true
	}
	for _, v := range a.Vars {
		if !varName.MatchString(v.Name) || strings.Contains(v.Value, "\x00") {
			return fmt.Errorf("%q can't be a variable", v.Name)
		}
	}
	for _, d := range a.Devices {
		if !strings.HasPrefix(path.Clean(d.Outside), "/dev/") {
			return fmt.Errorf("%q isn't a device", d.Outside)
		}
	}
	if err := a.GPU.Valid(); err != nil {
		return err
	}
	_, err := a.spec()
	return err
}

var errPids = errors.New("a container can have from 20 to 4194304 processes at most")

// limit reports whether so many processes can be the most for a container. 0 says nothing about it.
func limit(n int) bool { return n == 0 || n >= 20 && n <= 1<<22 }

// groupName allows ordinary words, because it's only shown.
func groupName(s string) bool {
	return utf8.ValidString(s) && utf8.RuneCountInString(s) <= 60 && strings.TrimSpace(s) == s && !strings.ContainsFunc(s, unicode.IsControl)
}

func within(p, dir string) bool { return p == dir || strings.HasPrefix(p, dir+"/") }

// Uses lists the folders below /mnt that have to be there before it starts.
func (a App) Uses() (out []string) {
	for _, f := range a.Folders {
		if strings.HasPrefix(f.Outside, "/mnt/") {
			out = append(out, f.Outside)
		}
	}
	return out
}

// Version changes with everything that the container is made from.
func (a App) Version() string {
	a.Pages = Pages{}
	a.Needs, a.From, a.Recipe, a.Category = "", "", "", ""
	a.TailOpen, a.TailExit, a.TailHome, a.TailTakes = false, "", false, false // Tailscale is told, and the container stays
	a.Start, a.Wait, a.Order, a.Comment, a.Icon, a.Web, a.Shell, a.Restart, a.Group, a.Renew = false, 0, 0, "", "", "", "", "", "", ""
	no := Help{}
	a.Ports, a.Folders, a.Vars, a.Devices = slices.Clone(a.Ports), slices.Clone(a.Folders), slices.Clone(a.Vars), slices.Clone(a.Devices)
	for i := range a.Ports {
		a.Ports[i].Help = no
	}
	for i := range a.Folders {
		a.Folders[i].Help = no
	}
	for i := range a.Vars {
		a.Vars[i].Help, a.Vars[i].Choices = no, nil
	}
	for i := range a.Devices {
		a.Devices[i].Help = no
	}
	b, _ := json.Marshal(a)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:8])
}

// env are the variables that the container gets. Those of a container from a list that are
// empty are left out, unless they say Empty. Those of one made by hand are all passed.
func (a App) env() []string {
	var out []string
	for _, v := range a.Vars {
		if v.Value == "" && !v.Empty && a.From != "" {
			continue
		}
		out = append(out, v.Name+"="+v.Value)
	}
	return out
}

// Spec is what Docker wants to know about a new container.
type Spec struct {
	Image        string
	Hostname     string              `json:",omitempty"`
	Domainname   string              `json:",omitempty"`
	User         string              `json:",omitempty"`
	Env          []string            `json:",omitempty"`
	Cmd          []string            `json:",omitempty"`
	Entrypoint   []string            `json:",omitempty"`
	WorkingDir   string              `json:",omitempty"`
	Labels       map[string]string   `json:",omitempty"`
	ExposedPorts map[string]struct{} `json:",omitempty"`
	StopSignal   string              `json:",omitempty"`
	StopTimeout  *int                `json:",omitempty"`
	Tty          bool                `json:",omitempty"`
	OpenStdin    bool                `json:",omitempty"`
	MacAddress   string              `json:",omitempty"`
	Healthcheck  *Health             `json:",omitempty"`

	HostConfig       HostConfig
	NetworkingConfig struct {
		EndpointsConfig map[string]Endpoint `json:",omitempty"`
	}
}

type Health struct {
	Test                           []string `json:",omitempty"`
	Interval, Timeout, StartPeriod int64    `json:",omitempty"`
	Retries                        int      `json:",omitempty"`
}

type Endpoint struct {
	IPAMConfig *struct{ IPv4Address string } `json:",omitempty"`
	MacAddress string                        `json:",omitempty"`
	Aliases    []string                      `json:",omitempty"`
}

type Mount struct {
	Type, Source, Target string
	ReadOnly             bool                          `json:",omitempty"`
	BindOptions          *struct{ Propagation string } `json:",omitempty"`
}

type Binding struct {
	HostIp   string `json:",omitempty"`
	HostPort string
}

type HostDevice struct{ PathOnHost, PathInContainer, CgroupPermissions string }

type DeviceRequest struct {
	Driver       string     `json:",omitempty"`
	Count        int        `json:",omitempty"`
	DeviceIDs    []string   `json:",omitempty"`
	Capabilities [][]string `json:",omitempty"`
}

type Ulimit struct {
	Name       string
	Soft, Hard int64
}

type HostConfig struct {
	NetworkMode    string
	PortBindings   map[string][]Binding `json:",omitempty"`
	Mounts         []Mount              `json:",omitempty"`
	Privileged     bool                 `json:",omitempty"`
	Devices        []HostDevice         `json:",omitempty"`
	DeviceRequests []DeviceRequest      `json:",omitempty"`
	RestartPolicy  struct{ Name string }
	CpusetCpus     string            `json:",omitempty"`
	NanoCpus       int64             `json:",omitempty"`
	CpuShares      int64             `json:",omitempty"`
	Memory         int64             `json:",omitempty"`
	MemorySwap     int64             `json:",omitempty"`
	PidsLimit      *int64            `json:",omitempty"`
	ShmSize        int64             `json:",omitempty"`
	CapAdd         []string          `json:",omitempty"`
	CapDrop        []string          `json:",omitempty"`
	GroupAdd       []string          `json:",omitempty"`
	Dns            []string          `json:",omitempty"`
	DnsSearch      []string          `json:",omitempty"`
	ExtraHosts     []string          `json:",omitempty"`
	SecurityOpt    []string          `json:",omitempty"`
	Sysctls        map[string]string `json:",omitempty"`
	Tmpfs          map[string]string `json:",omitempty"`
	Ulimits        []Ulimit          `json:",omitempty"`
	IpcMode        string            `json:",omitempty"`
	PidMode        string            `json:",omitempty"`
	UTSMode        string            `json:",omitempty"`
	Runtime        string            `json:",omitempty"`
	Init           *bool             `json:",omitempty"`
	ReadonlyRootfs bool              `json:",omitempty"`
	DeviceCgroup   []string          `json:"DeviceCgroupRules,omitempty"`
	LogConfig      *struct {
		Type   string            `json:",omitempty"`
		Config map[string]string `json:",omitempty"`
	} `json:",omitempty"`
}

// spec translates the description for Docker.
func (a App) spec() (Spec, error) {
	version := a.Version()
	a = a.plain()
	s := Spec{Image: a.Image, Labels: map[string]string{}}
	for k, v := range a.Labels {
		s.Labels[k] = v
	}
	s.Labels[ours], s.Labels[content] = a.Name, version
	h := &s.HostConfig
	h.NetworkMode, h.Privileged, h.CpusetCpus, h.Memory = a.Network, a.Full, a.CPUs, int64(a.Memory)<<20
	// We start it again ourselves after a crash. Docker would also do it on its own when
	// the server starts, before the files are there.
	h.RestartPolicy.Name = "no"
	if a.Pids != 0 {
		n := int64(a.Pids)
		h.PidsLimit = &n
	}
	s.MacAddress = a.MAC
	if a.StopTime > 0 {
		s.StopTimeout = &a.StopTime
	}
	s.Env = append(s.Env, a.env()...)
	if a.Network != "host" && a.Network != "none" && !strings.HasPrefix(a.Network, "container:") {
		for _, p := range a.Ports {
			if p.Outside != 0 {
				b := Binding{HostPort: strconv.Itoa(p.Outside)}
				if p.Local {
					b.HostIp = "127.0.0.1"
				}
				s.publish(b, p.Inside, p.Protocol)
			}
		}
	}
	for _, f := range a.Folders {
		// Docker doesn't make a missing folder for this kind, but says that it's missing.
		m := Mount{Type: "bind", Source: f.Outside, Target: f.Inside, ReadOnly: f.ReadOnly}
		if !path.IsAbs(f.Outside) {
			m.Type = "volume"
		} else if f.Share {
			m.BindOptions = &struct{ Propagation string }{"rshared"}
		} else if f.Follow {
			m.BindOptions = &struct{ Propagation string }{"rslave"}
		}
		h.Mounts = append(h.Mounts, m)
	}
	for _, d := range a.Devices {
		h.Devices = append(h.Devices, HostDevice{path.Clean(d.Outside), cmp.Or(d.Inside, path.Clean(d.Outside)), "rwm"})
	}
	if a.Network != "bridge" && a.Address != "" {
		s.NetworkingConfig.EndpointsConfig = map[string]Endpoint{a.Network: {IPAMConfig: &struct{ IPv4Address string }{a.Address}}}
	}
	if err := s.options(a.Options); err != nil {
		return s, err
	}
	c, err := words(a.Command)
	if err != nil {
		return s, fmt.Errorf("the command: %w", err)
	}
	s.Cmd = c
	return s, nil
}

func (s *Spec) publish(b Binding, inside int, protocol string) {
	k := fmt.Sprintf("%d/%s", inside, protocol)
	if s.ExposedPorts == nil {
		s.ExposedPorts = map[string]struct{}{}
	}
	if s.HostConfig.PortBindings == nil {
		s.HostConfig.PortBindings = map[string][]Binding{}
	}
	s.ExposedPorts[k] = struct{}{}
	s.HostConfig.PortBindings[k] = append(s.HostConfig.PortBindings[k], b)
}

// nameServer puts port 53 only at the server's addresses at home. At 127.0.0.53 and in the
// network of the machines, the system has name servers of its own, so Docker couldn't use it
// everywhere.
func (s *Spec) nameServer(home []string) {
	for k, bs := range s.HostConfig.PortBindings {
		var out []Binding
		for _, b := range bs {
			if b.HostPort != "53" || b.HostIp != "" || len(home) == 0 {
				out = append(out, b)
				continue
			}
			for _, ip := range home {
				out = append(out, Binding{ip, "53"})
			}
		}
		s.HostConfig.PortBindings[k] = out
	}
}

// Page is the address of the app's own page. host is how the server was reached.
func (a App) Page(host, ip string) string {
	if a.Web == "" {
		return ""
	}
	at := host
	if ip != "" { // it has an address of its own in the network
		at = ip
	}
	w := strings.ReplaceAll(a.Web, "[IP]", at)
	for {
		i := strings.Index(w, "[PORT:")
		j := strings.Index(w[max(i, 0):], "]")
		if i < 0 || j < 0 {
			return w
		}
		n := w[i+6 : i+j]
		out := n
		if ip == "" && a.Network != "host" {
			for _, p := range a.Ports {
				if strconv.Itoa(p.Inside) == n && p.Outside != 0 && p.Protocol == "tcp" {
					out = strconv.Itoa(p.Outside)
				}
			}
		}
		w = w[:i] + out + w[i+j+1:]
	}
}

// hide replaces secret values, and unhide puts the old ones back into what comes back.
func (a App) hide() App {
	a.Vars = slices.Clone(a.Vars)
	for i, v := range a.Vars {
		if v.Secret && v.Value != "" {
			a.Vars[i].Value = Hidden
		}
	}
	return a
}

func (a *App) unhide(old App) {
	for i, v := range a.Vars {
		if v.Value != Hidden {
			continue
		}
		a.Vars[i].Value = ""
		for _, o := range old.Vars {
			if o.Name == v.Name {
				a.Vars[i].Value = o.Value
			}
		}
	}
}
