package manage

import (
	"arrayinspect/internal/graphics"
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"arrayinspect/internal/about"
	"arrayinspect/internal/clock"
	"arrayinspect/internal/zone"
)

// Linux is the real computer.
type Linux struct {
	Config  string // "/etc/arknas"
	Persist func() error
	// Renamed is called after the server got another name. It may be nil.
	Renamed func()

	mu sync.Mutex
}

func text(f string) string {
	b, _ := os.ReadFile(f)
	return strings.TrimSpace(strings.ReplaceAll(string(b), "\x00", ""))
}

func (l *Linux) Name() string {
	n, err := os.Hostname()
	if err != nil {
		return "arknas"
	}
	return n
}

func (l *Linux) Rename(name string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	f := filepath.Join(l.Config, "hostname")
	old, had := os.ReadFile(f)
	if err := put(f, name+"\n", 0o600); err != nil {
		return err
	}
	if err := l.Persist(); err != nil {
		if had == nil {
			err = errors.Join(err, put(f, string(old), 0o600))
		}
		return err
	}
	if err := syscall.Sethostname([]byte(name)); err != nil {
		return err
	}
	err := errors.Join(put("/etc/hostname", name+"\n", 0o644), put("/etc/hosts", "127.0.0.1 localhost\n127.0.1.1 "+name+"\n::1 localhost\n", 0o644))
	exec.Command("systemctl", "--no-block", "try-restart", "avahi-daemon.service").Run() // it announces the name
	if l.Renamed != nil {
		l.Renamed()
	}
	return err
}

func (l *Linux) Power(what string) error {
	out, err := exec.Command("systemctl", "--no-block", what).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w: %s", err, bytes.TrimSpace(out))
	}
	return nil
}

var openssl = sync.OnceValue(func() string {
	b, _ := exec.Command("openssl", "version").Output()
	f := strings.Fields(string(b))
	if len(f) < 2 {
		return ""
	}
	return f[1]
})

// About says what the computer is made of.
func (l *Linux) About() about.Info {
	x := about.Look("")
	x.OpenSSL = openssl()
	return x
}

func (l *Linux) Traffic() []Traffic { return traffic(text("/proc/diskstats")) }

func smbStatus(ctx context.Context) (b []byte) {
	if conf := "/run/arknas/lan/smb.conf"; text(conf) != "" {
		c := exec.CommandContext(ctx, "smbstatus", "--json", "--configfile="+conf)
		c.WaitDelay = time.Second
		b, _ = c.Output()
	}
	return b
}

func (l *Linux) Sharing(ctx context.Context) (v Sharing) {
	on := func(unit string) bool {
		return exec.CommandContext(ctx, "systemctl", "is-active", "--quiet", unit).Run() == nil
	}
	v.SMB.Running, v.NFS.Running = on("arknas-smb.service"), on("nfs-server.service")
	v.SMB.Clients, v.NFS.Clients = []Client{}, []Client{}
	if v.SMB.Running {
		v.SMB.Clients = smbClients(smbStatus(ctx))
	}
	if v.NFS.Running {
		v.NFS.Clients, v.NFS.Busy = nfsClients("/proc", "/var/lib/nfs/rmtab"), lacking(text("/proc/fs/nfsd/pool_stats"))
	}
	return v
}

func (l *Linux) Opened(ctx context.Context) []Opened {
	return append(smbOpen(smbStatus(ctx)), nfsOpen("/proc/fs/nfsd/clients")...)
}

func (l *Linux) System(version string) (System, error) {
	s := System{Name: l.Name(), Version: version, Now: time.Now().UTC().Truncate(time.Second), Kernel: text("/proc/sys/kernel/osrelease")}
	d := "/sys/class/dmi/id/"
	s.Board = Board{text(d + "board_vendor"), text(d + "board_name"), text(d + "bios_version"), text(d + "bios_date")}
	if f := strings.Fields(text("/proc/uptime")); len(f) > 0 {
		up, _ := strconv.ParseFloat(f[0], 64)
		s.Booted = s.Now.Add(-time.Duration(up * float64(time.Second))).Truncate(time.Second)
	}
	cores := map[string]bool{}
	chip := ""
	for _, line := range strings.Split(text("/proc/cpuinfo"), "\n") {
		k, v, _ := strings.Cut(line, ":")
		v = strings.TrimSpace(v)
		switch strings.TrimSpace(k) {
		case "model name":
			s.CPU.Model = v
		case "processor":
			s.CPU.Threads++
		case "physical id":
			chip = v
		case "core id":
			cores[chip+"/"+v] = true
		}
	}
	s.CPU.Cores = max(len(cores), 1)
	s.CPU.Load = load(text("/proc/stat"))
	s.CPU.List, s.CPU.Energy = chipCores(), energyOf("/")
	m := map[string]uint64{}
	for _, line := range strings.Split(text("/proc/meminfo"), "\n") {
		k, v, _ := strings.Cut(line, ":")
		n, _ := strconv.ParseUint(strings.TrimSuffix(strings.TrimSpace(v), " kB"), 10, 64)
		m[k] = n << 10
	}
	s.Memory = Memory{Total: m["MemTotal"], Available: m["MemAvailable"], Cache: m["Cached"] + m["Buffers"] + m["SReclaimable"]}
	for _, line := range strings.Split(text("/proc/spl/kstat/zfs/arcstats"), "\n") {
		if f := strings.Fields(line); len(f) == 3 && f[0] == "size" {
			s.Memory.ZFS, _ = strconv.ParseUint(f[2], 10, 64)
		}
	}
	s.Nets = nets()
	s.Graphics = cards.Look()
	return s, nil
}

func init() { cards.Open = graphics.Open }

func load(stat string) []Busy {
	out := []Busy{}
	for _, line := range strings.Split(stat, "\n") {
		f := strings.Fields(line)
		if len(f) < 9 || !strings.HasPrefix(f[0], "cpu") {
			continue
		}
		var b Busy
		for i, x := range f[1:9] { // the time of virtual machines is in the first two already
			n, _ := strconv.ParseUint(x, 10, 64)
			b.Total += n
			if i != 3 && i != 4 { // idle, and waiting for a drive
				b.Busy += n
			}
		}
		out = append(out, b)
	}
	return out
}

func nets() []Net {
	out := []Net{}
	is, _ := net.Interfaces()
	for _, i := range is {
		at := "/sys/class/net/" + i.Name
		_, real := os.Stat(at + "/device")
		_, bridge := os.Stat(at + "/bridge")
		if i.Flags&net.FlagLoopback != 0 || real != nil && bridge != nil {
			continue
		}
		n := Net{Name: i.Name, Up: text(at+"/operstate") == "up", MAC: i.HardwareAddr.String(), Addresses: []string{}}
		n.Mbit, _ = strconv.Atoi(text(at + "/speed"))
		n.Mbit = max(n.Mbit, 0)
		n.Received, _ = strconv.ParseUint(text(at+"/statistics/rx_bytes"), 10, 64)
		n.Sent, _ = strconv.ParseUint(text(at+"/statistics/tx_bytes"), 10, 64)
		as, _ := i.Addrs()
		for _, a := range as {
			if p, ok := a.(*net.IPNet); ok && !p.IP.IsLinkLocalUnicast() {
				n.Addresses = append(n.Addresses, p.IP.String())
			}
		}
		out = append(out, n)
	}
	slices.SortStableFunc(out, func(a, b Net) int { return len(b.Addresses) - len(a.Addresses) })
	return out
}

// uidOf says which user of the system is at the other end.
func uidOf(c net.Conn) int {
	u, ok := c.(*net.UnixConn)
	if !ok {
		return -1
	}
	r, err := u.SyscallConn()
	if err != nil {
		return -1
	}
	uid := -1
	r.Control(func(fd uintptr) {
		if p, err := syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED); err == nil {
			uid = int(p.Uid)
		}
	})
	return uid
}

// Screen shows how to set up a new server, on its own screen. at is the address of its pages.
func Screen(new bool, at, fingerprint string) {
	text := ""
	if new {
		text = "This server is new. Open  " + at + "  in a browser, and choose its administrator.\n"
		if fingerprint != "" {
			text += "The fingerprint (SHA-256) of its certificate is " + fingerprint + "\n"
		}
		text += "\n"
	}
	Issue("arknas", text)
}

// Issue shows a text above the place for signing in, on the server's own screen.
func Issue(name, text string) {
	f := "/etc/issue.d/" + name + ".issue"
	if text == "" {
		os.Remove(f)
	} else {
		os.MkdirAll("/etc/issue.d", 0o755)
		put(f, text, 0o644)
	}
	exec.Command("agetty", "--reload").Run()
}

// Free reports whether a port could be used.
func (l *Linux) Free(port int) error {
	c, err := net.Listen("tcp", ":"+strconv.Itoa(port))
	if err != nil {
		return errors.New("another program uses it")
	}
	return c.Close()
}

// Apply puts settings into effect. old are those from before, or the zero value at the start.
const cpus = "/sys/devices/system/cpu"

func (l *Linux) Clocks() Clocks {
	p := processor(cpus)
	c := p.look()
	c.Own = p.own(was)
	return c
}

func (l *Linux) Clock(ctx context.Context, x Machine) clock.Seen {
	return clock.See(ctx, x.Zone, x.Hand, x.Time)
}
func (l *Linux) SetClock(t time.Time) error { return clock.Set(t) }

func (l *Linux) Apply(old, x Machine) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	var bad []error
	if old.Zone != x.Zone {
		const at = "/etc/localtime"
		os.Remove(at + ".new")
		err := os.Symlink(zones+x.Zone, at+".new")
		if err == nil {
			err = os.Rename(at+".new", at)
		}
		bad = append(bad, err, put("/etc/timezone", x.Zone+"\n", 0o644))
		zone.Follow()
	}
	if !slices.Equal(old.Time, x.Time) {
		const dir = "/run/systemd/timesyncd.conf.d"
		file, err := dir+"/arknas.conf", os.MkdirAll(dir, 0o755)
		if len(x.Time) == 0 {
			os.Remove(file)
		} else if err == nil {
			err = put(file, "[Time]\nNTP="+strings.Join(x.Time, " ")+"\n", 0o644)
		}
		bad = append(bad, err)
		exec.Command("systemctl", "--no-block", "try-restart", "systemd-timesyncd.service").Run()
	}
	if old.Hand != x.Hand {
		bad = append(bad, clock.Serve(!x.Hand))
	}
	if old.HTTPS != 0 && old.Keyboard != x.Keyboard { // at the start it's done already
		a := []string{"-q", "-C", "/dev/tty1", "-d"}
		if x.Keyboard != "" {
			a[3] = keyboards + x.Keyboard
		}
		if out, err := exec.Command("loadkeys", a...).CombinedOutput(); err != nil {
			bad = append(bad, fmt.Errorf("the keyboard can't be changed: %s", strings.TrimSpace(string(out))))
		}
	}
	if old.HTTPS != 0 && old.Dark != x.Dark {
		bad = append(bad, os.WriteFile("/dev/tty1", fmt.Appendf(nil, "\033[9;%d]", x.Dark), 0o600))
	}
	if flag := "/run/arknas/keep-commands"; x.Past {
		bad = append(bad, put(flag, "", 0o644))
	} else {
		os.Remove(flag)
	}
	if cpu := processor(cpus); old.HTTPS == 0 || old.Speed != x.Speed || old.Calm != x.Calm {
		if old.HTTPS != 0 || x.Speed != "" || x.Calm {
			bad = append(bad, cpu.choose(x.Speed, x.Calm, was))
		}
	}
	if old.HTTPS == 0 && x.Button != "shutdown" || old.HTTPS != 0 && old.Button != x.Button {
		const dir = "/run/systemd/logind.conf.d"
		file, err := dir+"/arknas.conf", os.MkdirAll(dir, 0o755)
		if x.Button == "shutdown" {
			os.Remove(file)
		} else if err == nil {
			err = put(file, "[Login]\nHandlePowerKey="+map[string]string{"nothing": "ignore", "sleep": "suspend", "restart": "reboot"}[x.Button]+"\nHandlePowerKeyLongPress=ignore\n", 0o644)
		}
		// Only its settings are read again. A restart would end sign-ins at the screen.
		bad = append(bad, err, exec.Command("systemctl", "kill", "-s", "HUP", "systemd-logind.service").Run())
	}
	if old.HTTPS != 0 && (old.Secure != x.Secure || old.HTTPS != x.HTTPS || old.HTTP != x.HTTP) {
		// The answer goes out over the present port first.
		time.AfterFunc(time.Second, func() { exec.Command("systemctl", "restart", "arknas-web.service").Run() })
	}
	return errors.Join(bad...)
}
