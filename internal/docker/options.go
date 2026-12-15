package docker

import (
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"
	"time"
)

// words splits a line like a shell does, but runs and replaces nothing.
func words(s string) (out []string, err error) {
	var b strings.Builder
	in, quote := false, rune(0)
	rs := []rune(s)
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		switch {
		case quote == '\'' && r != '\'', quote == '"' && r != '"' && r != '\\':
			b.WriteRune(r)
		case quote != 0 && r == quote:
			quote = 0
		case r == '\\':
			if i++; i == len(rs) {
				return nil, errors.New("there is nothing after the last \\")
			}
			if rs[i] != '\n' {
				b.WriteRune(rs[i])
				in = true
			}
		case r == '\'' || r == '"':
			quote, in = r, true
		case r == ' ' || r == '\t' || r == '\n':
			if in {
				out = append(out, b.String())
				b.Reset()
				in = false
			}
		default:
			b.WriteRune(r)
			in = true
		}
	}
	if quote != 0 {
		return nil, fmt.Errorf("a %c is missing", quote)
	}
	if in {
		out = append(out, b.String())
	}
	return out, nil
}

// amount understands 512m and 2g.
func amount(s string) (int64, error) {
	s = strings.TrimSuffix(strings.ToLower(s), "b")
	m := int64(1)
	if s != "" {
		if i := strings.IndexByte("kmgt", s[len(s)-1]); i >= 0 {
			m, s = 1<<(10*(i+1)), s[:len(s)-1]
		}
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || f < 0 {
		return 0, fmt.Errorf("%q isn't a size", s)
	}
	return int64(f * float64(m)), nil
}

// short are the options with one letter.
var short = map[string]string{"-e": "--env", "-v": "--volume", "-p": "--publish", "-l": "--label", "-u": "--user", "-h": "--hostname", "-m": "--memory", "-c": "--cpu-shares", "-w": "--workdir", "-t": "--tty", "-i": "--interactive"}

// alone are options without a value.
var alone = map[string]bool{"--privileged": true, "--init": true, "--read-only": true, "--tty": true, "--interactive": true, "--no-healthcheck": true, "--oom-kill-disable": true, "--publish-all": true}

// options adds what "docker run" would understand. What it doesn't know is an error: a
// setting that silently has no effect might be one that keeps something safe.
func (s *Spec) options(line string) error {
	ws, err := words(line)
	if err != nil {
		return fmt.Errorf("the other options: %w", err)
	}
	h := &s.HostConfig
	for i := 0; i < len(ws); i++ {
		k, v, has := strings.Cut(ws[i], "=")
		if !strings.HasPrefix(k, "-") {
			return fmt.Errorf("the other options: %q isn't one. Each begins with --", ws[i])
		}
		if !strings.HasPrefix(k, "--") {
			k, v, has = ws[i], "", false
			if len(k) > 2 && short[k[:2]] != "" && !alone[short[k[:2]]] { // -eTZ=UTC
				k, v, has = k[:2], strings.TrimPrefix(k[2:], "="), true
			}
			if short[k] == "" {
				return fmt.Errorf("the option %s isn't supported", k)
			}
			k = short[k]
		}
		if alone[k] {
			if has && v != "true" {
				if v == "false" {
					continue
				}
				return fmt.Errorf("the option %s has no value", k)
			}
		} else if !has {
			if i++; i == len(ws) {
				return fmt.Errorf("the option %s needs a value", k)
			}
			v = ws[i]
		}
		num := func() (n int64) {
			if n, err = strconv.ParseInt(v, 10, 64); err != nil {
				err = fmt.Errorf("the option %s needs a number", k)
			}
			return n
		}
		size := func() (n int64) {
			if n, err = amount(v); err != nil {
				err = fmt.Errorf("the option %s: %w", k, err)
			}
			return n
		}
		span := func() int64 {
			d, e := time.ParseDuration(v)
			if e != nil {
				err = fmt.Errorf("the option %s needs a time such as 30s", k)
			}
			return int64(d)
		}
		health := func() *Health {
			if s.Healthcheck == nil {
				s.Healthcheck = &Health{}
			}
			return s.Healthcheck
		}
		switch k {
		case "--env":
			if !strings.Contains(v, "=") {
				return fmt.Errorf("the variable %s has no value", v)
			}
			s.Env = append(s.Env, v)
		case "--label":
			n, x, _ := strings.Cut(v, "=")
			if n == ours || n == content {
				return fmt.Errorf("the label %s is our own", n)
			}
			s.Labels[n] = x
		case "--volume":
			err = s.volume(v)
		case "--mount":
			err = s.mount(v)
		case "--tmpfs":
			at, o, _ := strings.Cut(v, ":")
			if h.Tmpfs == nil {
				h.Tmpfs = map[string]string{}
			}
			h.Tmpfs[at] = o
		case "--publish":
			err = s.port(v)
		case "--expose":
			if !strings.Contains(v, "/") {
				v += "/tcp"
			}
			if s.ExposedPorts == nil {
				s.ExposedPorts = map[string]struct{}{}
			}
			s.ExposedPorts[v] = struct{}{}
		case "--user":
			s.User = v
		case "--hostname":
			s.Hostname = v
		case "--domainname":
			s.Domainname = v
		case "--workdir":
			s.WorkingDir = v
		case "--entrypoint":
			s.Entrypoint = []string{v}
		case "--tty":
			s.Tty = true
		case "--interactive":
			s.OpenStdin = true
		case "--mac-address":
			s.MacAddress = v
		case "--stop-signal":
			s.StopSignal = v
		case "--stop-timeout", "--time":
			n := int(num())
			s.StopTimeout = &n
		case "--memory":
			h.Memory = size()
		case "--memory-swap":
			if v == "-1" {
				h.MemorySwap = -1
			} else {
				h.MemorySwap = size()
			}
		case "--shm-size":
			h.ShmSize = size()
		case "--cpus":
			f, e := strconv.ParseFloat(v, 64)
			if e != nil || f <= 0 {
				return fmt.Errorf("the option --cpus needs a number")
			}
			h.NanoCpus = int64(f * 1e9)
		case "--cpuset-cpus":
			if !cpuList.MatchString(v) {
				return fmt.Errorf("the option --cpuset-cpus needs a list such as 0-3")
			}
			h.CpusetCpus = v
		case "--cpu-shares":
			h.CpuShares = num()
		case "--pids-limit":
			n := num()
			h.PidsLimit = &n
		case "--privileged":
			h.Privileged = true
		case "--init":
			t := true
			h.Init = &t
		case "--read-only":
			h.ReadonlyRootfs = true
		case "--cap-add":
			h.CapAdd = append(h.CapAdd, v)
		case "--cap-drop":
			h.CapDrop = append(h.CapDrop, v)
		case "--group-add":
			h.GroupAdd = append(h.GroupAdd, v)
		case "--dns":
			h.Dns = append(h.Dns, v)
		case "--dns-search":
			h.DnsSearch = append(h.DnsSearch, v)
		case "--add-host":
			h.ExtraHosts = append(h.ExtraHosts, strings.Replace(v, "=", ":", 1))
		case "--security-opt":
			if strings.HasPrefix(v, "seccomp=") && v != "seccomp=unconfined" {
				return errors.New("the option --security-opt can't name a file here")
			}
			h.SecurityOpt = append(h.SecurityOpt, v)
		case "--sysctl":
			n, x, ok := strings.Cut(v, "=")
			if !ok {
				return errors.New("the option --sysctl needs a name and a value")
			}
			if h.Sysctls == nil {
				h.Sysctls = map[string]string{}
			}
			h.Sysctls[n] = x
		case "--ulimit":
			n, x, _ := strings.Cut(v, "=")
			a, b, two := strings.Cut(x, ":")
			if !two {
				b = a
			}
			soft, e1 := strconv.ParseInt(a, 10, 64)
			hard, e2 := strconv.ParseInt(b, 10, 64)
			if e1 != nil || e2 != nil {
				return errors.New("the option --ulimit looks like nofile=1024:2048")
			}
			h.Ulimits = append(h.Ulimits, Ulimit{n, soft, hard})
		case "--ipc":
			h.IpcMode = v
		case "--pid":
			h.PidMode = v
		case "--uts":
			h.UTSMode = v
		case "--runtime":
			if v != "nvidia" { // the usual one doesn't look whether the container's folders are there
				return fmt.Errorf("the runtime %s can't be used here", v)
			}
			h.Runtime = v
		case "--gpus":
			err = s.gpus(v)
		case "--device":
			d := strings.Split(v, ":")
			x := HostDevice{d[0], d[0], "rwm"}
			if len(d) > 1 {
				x.PathInContainer = d[1]
			}
			if len(d) > 2 {
				x.CgroupPermissions = d[2]
			}
			if !strings.HasPrefix(path.Clean(d[0]), "/dev/") || len(d) > 3 {
				return fmt.Errorf("%q isn't a device", v)
			}
			h.Devices = append(h.Devices, x)
		case "--device-cgroup-rule":
			h.DeviceCgroup = append(h.DeviceCgroup, v)
		case "--log-driver":
			s.log().Type = v
		case "--log-opt":
			n, x, _ := strings.Cut(v, "=")
			s.log().Config[n] = x
		case "--health-cmd":
			health().Test = []string{"CMD-SHELL", v}
		case "--health-interval":
			health().Interval = span()
		case "--health-timeout":
			health().Timeout = span()
		case "--health-start-period":
			health().StartPeriod = span()
		case "--health-retries":
			health().Retries = int(num())
		case "--no-healthcheck":
			health().Test = []string{"NONE"}
		case "--network", "--net", "--ip", "--name", "--restart":
			return fmt.Errorf("%s has a setting of its own, so it can't be among the other options", k)
		default:
			return fmt.Errorf("the option %s isn't supported", k)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *Spec) log() *struct {
	Type   string            `json:",omitempty"`
	Config map[string]string `json:",omitempty"`
} {
	if s.HostConfig.LogConfig == nil {
		s.HostConfig.LogConfig = &struct {
			Type   string            `json:",omitempty"`
			Config map[string]string `json:",omitempty"`
		}{Config: map[string]string{}}
	}
	return s.HostConfig.LogConfig
}

func (s *Spec) bind(m Mount) error {
	if m.Target == "" || !path.IsAbs(m.Target) {
		return fmt.Errorf("%q can't be a folder in the container", m.Target)
	}
	if path.IsAbs(m.Source) {
		// The same limits as for folders that have a setting of their own.
		a := App{Name: "xx", Image: "x", Restart: "never", Network: "none", Folders: []Folder{{Outside: path.Clean(m.Source), Inside: path.Clean(m.Target)}}}
		if err := a.Valid(); err != nil {
			return err
		}
	} else if !names.MatchString(m.Source) {
		return fmt.Errorf("%q isn't a folder on the server", m.Source)
	}
	s.HostConfig.Mounts = append(s.HostConfig.Mounts, m)
	return nil
}

func (s *Spec) volume(v string) error {
	p := strings.Split(v, ":")
	if len(p) < 2 || len(p) > 3 {
		return fmt.Errorf("%q needs a folder on the server and one in the container", v)
	}
	m := Mount{Type: "bind", Source: p[0], Target: p[1]}
	if !path.IsAbs(m.Source) {
		m.Type = "volume"
	}
	if len(p) == 3 {
		for _, o := range strings.Split(p[2], ",") {
			switch o {
			case "ro":
				m.ReadOnly = true
			case "rw", "z", "Z", "cached", "delegated", "consistent":
			case "shared", "rshared", "slave", "rslave", "private", "rprivate":
				m.BindOptions = &struct{ Propagation string }{o}
			default:
				return fmt.Errorf("%q in %q isn't supported", o, v)
			}
		}
	}
	return s.bind(m)
}

func (s *Spec) mount(v string) error {
	m := Mount{Type: "volume"}
	for _, f := range strings.Split(v, ",") {
		k, x, _ := strings.Cut(f, "=")
		switch k {
		case "type":
			m.Type = x
		case "source", "src":
			m.Source = x
		case "target", "destination", "dst":
			m.Target = x
		case "readonly", "ro":
			m.ReadOnly = x != "false"
		case "bind-propagation":
			m.BindOptions = &struct{ Propagation string }{x}
		default:
			return fmt.Errorf("%q in %q isn't supported", k, v)
		}
	}
	if m.Type == "tmpfs" {
		if s.HostConfig.Tmpfs == nil {
			s.HostConfig.Tmpfs = map[string]string{}
		}
		s.HostConfig.Tmpfs[m.Target] = ""
		return nil
	}
	if m.Type != "bind" && m.Type != "volume" {
		return fmt.Errorf("the type %q isn't supported", m.Type)
	}
	return s.bind(m)
}

func (s *Spec) port(v string) error {
	bad := fmt.Errorf("%q isn't a port such as 8080:80", v)
	p, proto, has := strings.Cut(v, "/")
	if !has {
		proto = "tcp"
	}
	i := strings.LastIndex(p, ":")
	if i < 0 || proto != "tcp" && proto != "udp" {
		return bad
	}
	out, in := p[:i], p[i+1:]
	b := Binding{HostPort: out}
	if j := strings.LastIndex(out, ":"); j >= 0 {
		b.HostIp, b.HostPort = strings.Trim(out[:j], "[]"), out[j+1:]
	}
	a1, a2, e1 := ports(in)
	b1, b2, e2 := ports(b.HostPort)
	if e1 != nil || e2 != nil || a2-a1 != b2-b1 || a2-a1 > 1000 {
		return bad
	}
	for n := 0; n <= a2-a1; n++ {
		s.publish(Binding{b.HostIp, strconv.Itoa(b1 + n)}, a1+n, proto)
	}
	return nil
}

// ports understands 80 and 8000-8010.
func ports(s string) (from, to int, err error) {
	a, b, two := strings.Cut(s, "-")
	if !two {
		b = a
	}
	from, e1 := strconv.Atoi(a)
	to, e2 := strconv.Atoi(b)
	if e1 != nil || e2 != nil || from < 1 || to > 65535 || to < from {
		return 0, 0, fmt.Errorf("%q isn't a port", s)
	}
	return from, to, nil
}

func (s *Spec) gpus(v string) error {
	r := DeviceRequest{Capabilities: [][]string{{"gpu"}}}
	v = strings.Trim(v, `"`)
	switch n, e := strconv.Atoi(v); {
	case v == "all":
		r.Count = -1
	case e == nil && n > 0:
		r.Count = n
	case strings.HasPrefix(v, "device="):
		r.DeviceIDs = strings.Split(strings.TrimPrefix(v, "device="), ",")
	default:
		return fmt.Errorf("--gpus %q isn't supported", v)
	}
	s.HostConfig.DeviceRequests = append(s.HostConfig.DeviceRequests, r)
	return nil
}
