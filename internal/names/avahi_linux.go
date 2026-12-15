package names

import (
	"bufio"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Avahi announces names through the service that also announces the server. Each name and
// address has a small program of its own, and is forgotten by other devices when that ends.
type Avahi struct {
	Log func(string)

	mu   sync.Mutex
	runs map[[2]string]*publisher
}

type publisher struct {
	cmd   *exec.Cmd
	ready bool
	why   string
	ended time.Time
}

func (a *Avahi) Announce(names []string, at []netip.Addr) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.runs == nil {
		a.runs = map[[2]string]*publisher{}
	}
	want := map[[2]string]bool{}
	for _, n := range names {
		for _, x := range at {
			want[[2]string{n, x.String()}] = true
		}
	}
	for k, p := range a.runs {
		if !want[k] {
			if p.cmd != nil {
				p.cmd.Process.Signal(syscall.SIGTERM)
			}
			delete(a.runs, k)
		}
	}
	started := false
	for k := range want {
		p := a.runs[k]
		if p != nil && (p.cmd != nil || time.Since(p.ended) < 20*time.Second) {
			continue
		}
		if !started { // the shares' settings may have switched it off
			started = true
			if exec.Command("systemctl", "is-active", "--quiet", "avahi-daemon.service").Run() != nil {
				exec.Command("systemctl", "start", "avahi-daemon.service").Run()
			}
		}
		a.start(k, p)
	}
}

// start is called with the lock held.
func (a *Avahi) start(k [2]string, old *publisher) {
	p := &publisher{}
	a.runs[k] = p
	// Without -R the address would belong to two names, which isn't allowed.
	c := exec.Command("avahi-publish", "-a", "-R", k[0], k[1])
	c.Env = append(os.Environ(), "LC_ALL=C")
	c.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
	out, err := c.StderrPipe()
	if err == nil {
		c.Stdout = c.Stderr
		err = c.Start()
	}
	if err != nil {
		p.why, p.ended = "it can't be announced: "+err.Error(), time.Now()
		return
	}
	p.cmd = c
	if old != nil {
		p.why = old.why // until it's clear that it works now
	}
	go func() {
		last := ""
		for s := bufio.NewScanner(out); s.Scan(); {
			last = s.Text()
			a.mu.Lock()
			if strings.Contains(last, "Established under name") {
				p.ready, p.why = true, ""
				if !strings.Contains(last, "'"+k[0]+"'") {
					p.ready, p.why = false, taken(k[0])
				}
			}
			a.mu.Unlock()
		}
		c.Wait()
		a.mu.Lock()
		defer a.mu.Unlock()
		p.cmd, p.ready, p.ended = nil, false, time.Now()
		if strings.Contains(strings.ToLower(last), "collision") || strings.Contains(strings.ToLower(last), "conflict") {
			p.why = taken(k[0])
		} else if p.why == "" {
			p.why = "it can't be announced now"
			if a.runs[k] == p && a.Log != nil {
				a.Log("the name " + k[0] + " isn't announced any more: " + last)
			}
		}
	}()
}

func taken(n string) string { return "another device at home is called " + n }

func (a *Avahi) Heard() map[string]string {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := map[string]string{}
	for k, p := range a.runs {
		was, ok := out[k[0]]
		switch {
		case p.ready:
			out[k[0]] = ""
		case !ok || was != "" && p.why != "":
			if p.why == "" {
				p.why = "" // it has just begun
				if !ok {
					continue
				}
			}
			out[k[0]] = p.why
		}
	}
	return out
}

// Addresses are those by which the server is reached at home: of the card that leads to the
// router. Containers' networks have others.
func (*Avahi) Addresses() []netip.Addr {
	var out []netip.Addr
	var card string
	// No packet is sent. The kernel only says which of its addresses it would use.
	if c, err := net.Dial("udp4", "192.0.2.1:9"); err == nil {
		if x, err := netip.ParseAddrPort(c.LocalAddr().String()); err == nil {
			out = append(out, x.Addr())
			is, _ := net.Interfaces()
			for _, i := range is {
				as, _ := i.Addrs()
				if slices.ContainsFunc(as, func(a net.Addr) bool { return strings.HasPrefix(a.String(), x.Addr().String()+"/") }) {
					card = i.Name
				}
			}
		}
		c.Close()
	}
	if i, err := net.InterfaceByName(card); err == nil {
		as, _ := i.Addrs()
		for _, a := range as {
			// Temporary addresses change, so one that is only valid at home is best.
			if p, err := netip.ParsePrefix(a.String()); err == nil && p.Addr().Is6() && p.Addr().IsPrivate() {
				out = append(out, p.Addr())
				break
			}
		}
	}
	return out
}
