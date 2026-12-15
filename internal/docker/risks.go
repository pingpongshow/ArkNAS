package docker

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
)

// powers is what a container gets that others don't. Both kinds of description, our own and
// Compose files, are judged by it.
type powers struct {
	Full     bool
	PID, IPC string
	Network  string
	Caps     []string
	Security []string
	Devices  []string
	Rules    []string // which devices it may make itself
	Runtime  string
	Mounts   []Mount
}

var (
	usual = strings.Fields("AUDIT_WRITE CHOWN DAC_OVERRIDE FOWNER FSETID KILL MKNOD NET_BIND_SERVICE NET_RAW SETFCAP SETGID SETPCAP SETUID SYS_CHROOT IPC_LOCK SYS_NICE NET_BROADCAST")
	// With these, a container can't do more than use that one device.
	tame = regexp.MustCompile(`^/dev/(dri|snd|net/tun|fuse|kfd|tty(USB|ACM)\d+|serial|video\d+|media\d+|nvidia[a-z0-9-]*|apex_\d+|rtc\d*|hidraw\d+|null|zero|random|urandom)(/|$)`)
	// Nothing there is secret.
	harmless = regexp.MustCompile(`^(/etc/(localtime|timezone|os-release|hostname|machine-id)|/usr/(share|lib/os-release|lib/modules)|/lib/modules|/boot|/dev|/proc|/sys|/run/udev|/tmp)(/|$)`)
	// Each process has a way to all files of the system there.
	process = regexp.MustCompile(`^/proc/(self|thread-self|\d+)(/|$)`)
)

// banned says why a folder of the server isn't given to any container.
func banned(p string) error {
	p = path.Clean(p)
	for _, l := range [][2]string{{"/var/run", "/run"}, {"/var/lock", "/run/lock"}} { // links that every system has
		if within(p, l[0]) {
			p = l[1] + strings.TrimPrefix(p, l[0])
		}
	}
	if p == "/mnt" || p == "/" || within(p, "/etc/arknas") || within(p, "/run/arknas") || p == "/etc" || p == "/run" || p == "/var" || process.MatchString(p) {
		return fmt.Errorf("%s isn't given to containers, because the server's own settings and drives are there", p)
	}
	if within(p, "/mnt") && strings.Contains(p, "/.arknas-") {
		return fmt.Errorf("%s isn't given to containers, because the server keeps its own files there", p)
	}
	return nil
}

func (p powers) risks() (out []string) {
	add := func(f string, a ...any) {
		if s := fmt.Sprintf(f, a...); !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	if p.Full {
		add("It has full access to the server's hardware and can change anything on it")
	}
	if p.PID == "host" {
		add("It can see and end the server's own programs")
	}
	if p.IPC == "host" {
		add("It shares memory with the server's own programs")
	}
	for _, c := range p.Caps {
		c = strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(c)), "CAP_")
		if c == "ALL" {
			add("It has all of the server's own rights")
		} else if !slices.Contains(usual, c) && (c != "NET_ADMIN" || p.Network == "host") {
			add("It has the right %s, with which it may be able to change the server itself", c)
		}
	}
	for _, s := range p.Security {
		if k, v, _ := strings.Cut(strings.Replace(s, ":", "=", 1), "="); v == "unconfined" || v == "disable" || k == "systempaths" {
			add("A protection of the server is switched off for it (%s)", s)
		}
	}
	for _, d := range p.Devices {
		if d = path.Clean(d); !tame.MatchString(d) {
			add("It can read and change the device %s directly", d)
		}
	}
	if len(p.Rules) > 0 {
		add("It can use devices of the server (%s)", strings.Join(p.Rules, ", "))
	}
	for _, m := range p.Mounts {
		src := path.Clean(m.Source)
		if m.Type != "bind" {
			continue
		}
		switch {
		case src == "/var/run/docker.sock" || src == "/run/docker.sock":
			add("It controls Docker, and with that the whole server")
		case !within(src, "/mnt") && (within(src, "/run") || within(src, "/var/run")) && !within(src, "/run/udev"):
			add("It can talk to the system's own services through %s", src) // a socket can be written to all the same
		case m.ReadOnly && !within(src, "/mnt") && !harmless.MatchString(src):
			add("It can read %s, which belongs to the system", src)
		case m.ReadOnly:
		case within(src, "/mnt/user") && strings.Count(src, "/") == 2:
			add("It can change and delete the files of all shares")
		case within(src, "/mnt") && strings.Count(src, "/") == 2:
			add("It can change everything on %s, also what the server itself keeps there, and with that the whole server", strings.TrimPrefix(src, "/mnt/"))
		case !within(src, "/mnt") && !slices.Contains([]string{"/dev", "/etc/localtime", "/tmp", "/dev/shm", "/dev/dri"}, src):
			add("It can change %s, which belongs to the system", src)
		}
	}
	return out
}

// Risks says in plain words what a container could do to the server.
func (a App) Risks() []string {
	s, _ := a.spec()
	h := s.HostConfig
	p := powers{Full: h.Privileged, PID: h.PidMode, IPC: h.IpcMode, Network: h.NetworkMode, Caps: h.CapAdd, Security: h.SecurityOpt, Rules: h.DeviceCgroup, Mounts: h.Mounts}
	for _, d := range h.Devices {
		p.Devices = append(p.Devices, d.PathOnHost)
	}
	out := p.risks()
	if a.TailOpen {
		out = append(out, "Everybody on the internet can open its page, so it needs a good password of its own")
	}
	return out
}
