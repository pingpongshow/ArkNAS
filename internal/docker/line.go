package docker

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// flags are options of "docker run" that have no value.
var flags = map[string]string{"-d": "--detach", "--detach": "", "--rm": "", "-i": "", "-t": "", "--interactive": "", "--tty": "", "-P": "", "--publish-all": "", "--init": "", "--privileged": "", "--read-only": "", "--no-healthcheck": "", "--oom-kill-disable": "", "--sig-proxy": "", "--disable-content-trust": "", "-q": "", "--quiet": ""}

var (
	shell  = regexp.MustCompile(`\$\(pwd\)|\$\{?PWD\}?|\$\{?HOME\}?|^~`)
	dollar = regexp.MustCompile(`\$\{?[A-Za-z_]`)
)

// FromLine translates a "docker run" line, as many programs have it in their instructions. data
// is where programs keep their own files. The notes say what the owner should look at.
func FromLine(line, data string) (a App, notes []string, err error) {
	note := func(f string, x ...any) {
		if s := fmt.Sprintf(f, x...); !slices.Contains(notes, s) {
			notes = append(notes, s)
		}
	}
	line = strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(line), "\r", ""), " \\ \n", " \\\n")
	ws, err := words(line)
	if err != nil {
		return a, nil, fmt.Errorf("this line can't be read: %w", err)
	}
	if i := slices.Index(ws, "docker"); i >= 0 && i < 4 { // "$ sudo docker run"
		ws = ws[i+1:]
	} else if len(ws) > 0 && ws[0] == "podman" {
		ws = ws[1:]
	}
	if len(ws) > 0 && ws[0] == "container" {
		ws = ws[1:]
	}
	if len(ws) == 0 || ws[0] != "run" && ws[0] != "create" {
		return a, nil, errors.New("this isn't a line with “docker run”")
	}
	ws = ws[1:]
	a = New("")
	a.Restart = "never" // what Docker does if nothing is said
	var keep []string
	var volumes []string
	i := 0
	for ; i < len(ws) && strings.HasPrefix(ws[i], "-") && ws[i] != "-"; i++ {
		if ws[i] == "--" {
			i++
			break
		}
		k, v, has := strings.Cut(ws[i], "=")
		if !strings.HasPrefix(k, "--") && len(k) > 2 { // -dit, -p80:80 or -eTZ=UTC
			if strings.Trim(k[1:], "ditPq") == "" && !has {
				continue // none of them changes anything for a container that works on its own
			}
			k, v, has = ws[i][:2], strings.TrimPrefix(ws[i][2:], "="), true
		}
		_, flag := flags[k]
		if !flag && !has {
			if i++; i == len(ws) {
				return a, nil, fmt.Errorf("the option %s needs a value", k)
			}
			v = ws[i]
		}
		if l := short[k]; l != "" {
			k = l
		}
		switch k {
		case "--detach", "-d", "--sig-proxy", "--disable-content-trust", "-q", "--quiet", "--pull", "--platform", "--cidfile", "--attach", "-a", "--detach-keys", "--interactive", "--tty", "-i", "-t":
		case "--rm":
			note("The container stays when it ends. “--rm” isn't taken over")
		case "-P", "--publish-all":
			note("“%s” isn't taken over. Add the ports that you need", k)
		case "--name":
			a.Name = v
		case "--network", "--net":
			n, _, _ := strings.Cut(v, ",")
			n = strings.TrimPrefix(n, "name=")
			if n == "default" {
				n = "bridge"
			}
			if a.Network == "bridge" {
				a.Network = n
			} else {
				a.Links = append(a.Links, Link{Network: n})
			}
		case "--ip":
			a.Address = v
		case "--mac-address":
			a.MAC = v
		case "--restart":
			v, _, _ = strings.Cut(v, ":")
			a.Restart = map[string]string{"no": "never", "on-failure": "crash"}[v]
			if a.Restart == "" {
				a.Restart = "always"
			}
		case "--publish":
			a.publish(v, &keep, note)
		case "--volume":
			volumes = append(volumes, v)
		case "--mount":
			if f, ok := mounted(v); ok {
				volumes = append(volumes, f)
			} else {
				keep = append(keep, "--mount="+v)
			}
		case "--env":
			n, x, ok := strings.Cut(v, "=")
			if !ok {
				note("The variable %s has no value in this line", n)
			}
			a.Vars = append(a.Vars, Variable{Name: n, Value: x, Secret: Secretly(n)})
		case "--env-file", "--label-file":
			note("The file %s isn't read. Add what is in it here", v)
		case "--label":
			n, x, _ := strings.Cut(v, "=")
			if a.Labels == nil {
				a.Labels = map[string]string{}
			}
			a.Labels[n] = x
		case "--device":
			if p := strings.Split(v, ":"); len(p) <= 2 || len(p) == 3 && p[2] == "rwm" {
				d := Device{Outside: p[0]}
				if len(p) > 1 && p[1] != p[0] {
					d.Inside = p[1]
				}
				a.Devices = append(a.Devices, d)
			} else {
				keep = append(keep, "--device="+v)
			}
		case "--privileged":
			a.Full = !has || v != "false"
		case "--memory":
			if n, err := amount(v); err == nil {
				a.Memory = int(n >> 20)
			} else {
				note("The memory limit %q can't be read", v)
			}
		case "--cpuset-cpus":
			a.CPUs = v
		case "--pids-limit":
			a.Pids, _ = strconv.Atoi(v)
		case "--stop-timeout":
			a.StopTime, _ = strconv.Atoi(v)
		default:
			o := k
			if !flag || has {
				o += "=" + v
			}
			var s Spec
			s.Labels = map[string]string{}
			if err := s.options(quote(o)); err != nil {
				note("“%s” isn't taken over: %v", o, err)
				continue
			}
			keep = append(keep, o)
		}
	}
	if i >= len(ws) {
		return a, nil, errors.New("there is no image in this line")
	}
	a.Image = ws[i]
	if a.Name == "" {
		r, _ := split(a.Image)
		a.Name = path.Base(r)
	}
	for _, v := range volumes {
		a.volume(v, data, note)
	}
	for j, w := range keep {
		keep[j] = quote(w)
	}
	a.Options = strings.Join(keep, " ")
	var cmd []string
	for _, w := range ws[i+1:] {
		cmd = append(cmd, quote(w))
	}
	a.Command = strings.Join(cmd, " ")
	for _, v := range a.Vars {
		if dollar.MatchString(v.Value) {
			note("%s has the value %s, which a command line would have replaced. Write what it should be", v.Name, v.Value)
		}
	}
	a.clean()
	a.look(note)
	if err := a.Valid(); err != nil {
		note("This has to be corrected before it can be used: %v", err)
	}
	return a, notes, nil
}

func (a *App) publish(v string, keep *[]string, note func(string, ...any)) {
	if !strings.Contains(v, ":") { // Docker would take any port
		if n, _, err := ports(strings.TrimSuffix(strings.TrimSuffix(v, "/tcp"), "/udp")); err == nil {
			p, _, _ := strings.Cut(v, "/")
			v = p + ":" + v
			note("The port %d has the same number outside now, because the line says no other", n)
		}
	}
	var s Spec
	if err := s.port(v); err != nil {
		note("The port %s isn't taken over: %v", v, err)
		return
	}
	for _, k := range slices.Sorted(maps.Keys(s.HostConfig.PortBindings)) {
		for _, b := range s.HostConfig.PortBindings[k] {
			if b.HostIp != "" && b.HostIp != "0.0.0.0" && b.HostIp != "::" && b.HostIp != "127.0.0.1" { // only at one address
				*keep = append(*keep, "--publish="+v)
				return
			}
		}
	}
	for _, k := range slices.Sorted(maps.Keys(s.HostConfig.PortBindings)) {
		in, proto, _ := strings.Cut(k, "/")
		for _, b := range s.HostConfig.PortBindings[k] {
			i, _ := strconv.Atoi(in)
			o, _ := strconv.Atoi(b.HostPort)
			a.Ports = append(a.Ports, Port{Outside: o, Inside: i, Protocol: proto, Local: b.HostIp == "127.0.0.1"})
		}
	}
}

// mounted writes the long form of a folder as the short one.
func mounted(v string) (string, bool) {
	m := map[string]string{}
	for _, f := range strings.Split(v, ",") {
		k, x, _ := strings.Cut(f, "=")
		m[k] = x
	}
	src, to := m["source"]+m["src"], m["target"]+m["destination"]+m["dst"]
	if t := m["type"]; t != "bind" && t != "volume" && t != "" || src == "" || to == "" {
		return "", false
	}
	s := src + ":" + to
	for _, k := range []string{"readonly", "ro"} {
		if x, ok := m[k]; ok && x != "false" {
			return s + ":ro", true
		}
	}
	return s, true
}

func (a *App) volume(v, data string, note func(string, ...any)) {
	p := strings.Split(v, ":")
	if len(p) == 1 {
		note("Docker would keep %s in a place without a name. It's the folder of its own files now", v)
		p = []string{"./" + path.Base(v), v}
	}
	out, mode := p[0], ""
	if len(p) > 2 {
		mode = p[2]
	}
	if strings.HasPrefix(out, ".") || shell.MatchString(out) || dollar.MatchString(out) || strings.HasPrefix(out, "/path/") {
		at := path.Join(data, a.Name, path.Clean("/"+strings.TrimPrefix(dollar.ReplaceAllString(shell.ReplaceAllString(out, ""), ""), "/path/to")))
		note("The folder %s depends on where the line is typed. It's %s now", out, at)
		out = at
	}
	a.folder(out, p[1], mode, Help{})
}

// inShell writes a word so that a shell takes it as it is.
func inShell(w string) string {
	if harmlessWord.MatchString(w) {
		return w
	}
	return "'" + strings.ReplaceAll(w, "'", `'\''`) + "'"
}

var harmlessWord = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`)

// Line writes it as a "docker run" line.
func (a App) Line() string {
	out := []string{"docker run -d", "--name=" + inShell(a.Name)}
	add := func(k, v string) { out = append(out, k+"="+inShell(v)) }
	if a.Network != "bridge" {
		add("--network", a.Network)
	}
	if a.Address != "" {
		add("--ip", a.Address)
	}
	if a.MAC != "" {
		add("--mac-address", a.MAC)
	}
	if r := restartOf(a); r != "no" {
		add("--restart", r)
	}
	if a.Full {
		out = append(out, "--privileged")
	}
	if a.CPUs != "" {
		add("--cpuset-cpus", a.CPUs)
	}
	if a.Memory > 0 {
		add("--memory", fmt.Sprintf("%dm", a.Memory))
	}
	if a.Pids != 0 {
		add("--pids-limit", strconv.Itoa(a.Pids))
	}
	if a.StopTime > 0 {
		add("--stop-timeout", strconv.Itoa(a.StopTime))
	}
	if !a.alone() {
		for _, p := range a.Ports {
			if p.Outside != 0 {
				out = append(out, fmt.Sprintf("-p %s%d:%d%s", map[bool]string{true: "127.0.0.1:"}[p.Local], p.Outside, p.Inside, map[bool]string{true: "/udp"}[p.Protocol == "udp"]))
			}
		}
	}
	for _, f := range a.Folders {
		out = append(out, "-v "+inShell(f.Outside+":"+f.Inside+f.mode()))
	}
	for _, v := range a.Vars {
		out = append(out, "-e "+inShell(v.Name+"="+v.Value))
	}
	for _, d := range a.Devices {
		s := path.Clean(d.Outside)
		if d.Inside != "" && d.Inside != s {
			s += ":" + d.Inside
		}
		add("--device", s)
	}
	for _, k := range slices.Sorted(maps.Keys(a.Labels)) {
		out = append(out, "-l "+inShell(k+"="+a.Labels[k]))
	}
	if ws, err := words(a.Options); err == nil {
		for _, w := range ws {
			out = append(out, inShell(w))
		}
	}
	end := inShell(a.Image)
	if ws, err := words(a.Command); err == nil {
		for _, w := range ws {
			end += " " + inShell(w)
		}
	}
	s := strings.Join(append(out, end), " \\\n  ")
	for _, l := range a.Links {
		s += "\ndocker network connect "
		if l.Address != "" {
			s += "--ip=" + l.Address + " "
		}
		s += inShell(l.Network) + " " + inShell(a.Name)
	}
	return s + "\n"
}

func (f Folder) mode() string {
	var m []string
	if f.ReadOnly {
		m = append(m, "ro")
	}
	if f.Share {
		m = append(m, "rshared")
	} else if f.Follow {
		m = append(m, "rslave")
	}
	if len(m) == 0 {
		return ""
	}
	return ":" + strings.Join(m, ",")
}

// alone reports whether it can't have ports of its own.
func (a App) alone() bool {
	return a.Network == "host" || a.Network == "none" || strings.HasPrefix(a.Network, "container:")
}

func restartOf(a App) string {
	return map[string]string{"crash": "on-failure", "always": "unless-stopped"}[a.Restart] + map[bool]string{true: "no"}[a.Restart == "never" || a.Restart == ""]
}

// plainWord needs no quotes in a Compose file.
var plainWord = regexp.MustCompile(`^[A-Za-z/][A-Za-z0-9_./-]*(:[A-Za-z0-9_./-]+)*$`)

func yaml(s string) string {
	if plainWord.MatchString(s) && !slices.Contains([]string{"yes", "no", "on", "off", "true", "false", "null", "y", "n"}, strings.ToLower(s)) {
		return s
	}
	b, _ := json.Marshal(strings.ReplaceAll(s, "$", "$$"))
	return strings.NewReplacer(`<`, "<", `>`, ">", `&`, "&").Replace(string(b))
}

// File writes it as a Compose file.
func (a App) File() (string, error) {
	s, err := a.spec()
	if err != nil {
		return "", err
	}
	h := s.HostConfig
	var b strings.Builder
	put := func(n int, f string, x ...any) { fmt.Fprintf(&b, strings.Repeat("  ", n)+f+"\n", x...) }
	one := func(k, v string) {
		if v != "" {
			put(2, "%s: %s", k, yaml(v))
		}
	}
	list := func(k string, l []string) {
		if len(l) > 0 {
			put(2, "%s:", k)
			for _, v := range l {
				put(3, "- %s", yaml(v))
			}
		}
	}
	dict := func(k string, m map[string]string) {
		if len(m) > 0 {
			put(2, "%s:", k)
			for _, n := range slices.Sorted(maps.Keys(m)) {
				put(3, "%s: %s", yaml(n), yaml(m[n]))
			}
		}
	}
	size := func(k string, n int64) {
		if n > 0 {
			put(2, "%s: %d", k, n)
		}
	}
	put(0, "services:")
	put(1, "%s:", strings.ToLower(a.Name))
	one("image", a.Image)
	one("container_name", a.Name)
	one("hostname", s.Hostname)
	one("domainname", s.Domainname)
	one("user", s.User)
	one("working_dir", s.WorkingDir)
	one("mac_address", s.MacAddress)
	one("restart", restartOf(a))
	if len(s.Entrypoint) > 0 {
		list("entrypoint", s.Entrypoint)
	}
	list("command", s.Cmd)
	more := a.Links
	mine := a.Network != "bridge" && !a.alone()
	switch {
	case !mine && len(more) == 0:
		one("network_mode", a.Network)
	default:
		put(2, "networks:")
		if !mine {
			put(3, "default:")
		}
		for _, l := range append([]Link{{a.Network, a.Address}}, more...) {
			if l.Network == "bridge" {
				continue
			}
			put(3, "%s:", yaml(l.Network))
			if l.Address != "" {
				put(4, "ipv4_address: %s", l.Address)
			}
		}
	}
	var l []string
	for _, k := range slices.Sorted(maps.Keys(h.PortBindings)) {
		for _, p := range h.PortBindings[k] {
			v := p.HostPort + ":" + strings.TrimSuffix(k, "/tcp")
			if p.HostIp != "" {
				v = p.HostIp + ":" + v
			}
			l = append(l, v)
		}
	}
	if !a.alone() {
		list("ports", l)
	}
	l = nil
	volumes := map[string]bool{}
	for _, m := range h.Mounts {
		v := m.Source + ":" + m.Target
		f := Folder{ReadOnly: m.ReadOnly, Follow: m.BindOptions != nil}
		l = append(l, v+f.mode())
		if m.Type == "volume" {
			volumes[m.Source] = true
		}
	}
	list("volumes", l)
	list("environment", s.Env)
	ls := maps.Clone(s.Labels)
	delete(ls, ours)
	delete(ls, content)
	dict("labels", ls)
	l = nil
	for _, d := range h.Devices {
		l = append(l, d.PathOnHost+":"+d.PathInContainer)
	}
	list("devices", l)
	if h.Privileged {
		put(2, "privileged: true")
	}
	if h.Init != nil && *h.Init {
		put(2, "init: true")
	}
	if h.ReadonlyRootfs {
		put(2, "read_only: true")
	}
	one("cpuset", h.CpusetCpus)
	if h.NanoCpus > 0 {
		put(2, "cpus: %g", float64(h.NanoCpus)/1e9)
	}
	size("mem_limit", h.Memory)
	size("shm_size", h.ShmSize)
	if h.PidsLimit != nil {
		put(2, "pids_limit: %d", *h.PidsLimit)
	}
	list("cap_add", h.CapAdd)
	list("cap_drop", h.CapDrop)
	list("group_add", h.GroupAdd)
	list("security_opt", h.SecurityOpt)
	list("dns", h.Dns)
	list("extra_hosts", h.ExtraHosts)
	list("device_cgroup_rules", h.DeviceCgroup)
	list("tmpfs", slices.Sorted(maps.Keys(h.Tmpfs)))
	dict("sysctls", h.Sysctls)
	one("ipc", h.IpcMode)
	one("pid", h.PidMode)
	one("runtime", h.Runtime)
	one("stop_signal", s.StopSignal)
	if s.StopTimeout != nil {
		put(2, "stop_grace_period: %ds", *s.StopTimeout)
	}
	for _, r := range h.DeviceRequests {
		put(2, "deploy:")
		put(3, "resources:")
		put(4, "reservations:")
		put(5, "devices:")
		put(6, "- driver: nvidia")
		put(6, "  capabilities: [gpu]")
		if len(r.DeviceIDs) > 0 {
			b, _ := json.Marshal(r.DeviceIDs)
			put(6, "  device_ids: %s", b)
		} else if r.Count > 0 {
			put(6, "  count: %d", r.Count)
		} else {
			put(6, "  count: all")
		}
		break
	}
	if len(volumes) > 0 {
		put(0, "volumes:")
		for _, v := range slices.Sorted(maps.Keys(volumes)) {
			put(1, "%s:", yaml(v))
			put(2, "external: true")
		}
	}
	var nets []string
	for _, l := range append([]Link{{a.Network, ""}}, more...) {
		if l.Network != "bridge" && (mine || len(more) > 0) && !slices.Contains(nets, l.Network) {
			nets = append(nets, l.Network)
		}
	}
	if len(nets) > 0 {
		put(0, "networks:")
		for _, n := range nets {
			put(1, "%s:", yaml(n))
			put(2, "external: true")
		}
	}
	return b.String(), nil
}
