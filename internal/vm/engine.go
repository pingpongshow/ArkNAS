package vm

import (
	"errors"
	"fmt"
	"log"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/digitalocean/go-libvirt"
	"github.com/digitalocean/go-libvirt/socket/dialers"
)

// Dom is a machine as libvirt sees it.
type Dom struct {
	ID    string
	Name  string
	State string // "running", "paused", "stopping", "stopped" or "sleeping"
	Bad   string // why it's stopped, if that was a fault
}

// Load is what a machine uses now.
type Load struct {
	CPU     float64 `json:"cpu_percent"` // of one processor, so it can be more than 100
	Memory  int64   `json:"memory_bytes"`
	Read    int64   `json:"read_bytes"` // since it was started
	Written int64   `json:"written_bytes"`
	In      int64   `json:"received_bytes"`
	Out     int64   `json:"sent_bytes"`
	// Given is what the system in it may use now. The others are for each second.
	Given  int64 `json:"given_bytes,omitempty"`
	Reads  int64 `json:"read_rate"`
	Writes int64 `json:"write_rate"`
	Gets   int64 `json:"receive_rate"`
	Sends  int64 `json:"send_rate"`
}

// Engine runs machines.
type Engine interface {
	List() ([]Dom, error)
	// Define takes a description, and returns it with what libvirt added to it.
	Define(text string) (string, error)
	// Forget removes one, but not the settings of its firmware or its security chip.
	Forget(id string) error
	Live(id string) (string, error)
	// Do is start, shutdown, end, reboot, reset, pause or resume.
	Do(id, what string) error
	Use(id string) (Load, error)
}

// Libvirt is the running libvirt service.
type Libvirt struct {
	Socket string
	mu     sync.Mutex
	l      *libvirt.Libvirt
}

// conn connects, or uses the connection that is there.
func (e *Libvirt) conn() (*libvirt.Libvirt, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.l != nil {
		select {
		case <-e.l.Disconnected():
		default:
			return e.l, nil
		}
	}
	e.l = nil
	l := libvirt.NewWithDialer(dialers.NewLocal(dialers.WithSocket(e.Socket), dialers.WithLocalTimeout(5*time.Second)))
	if err := l.Connect(); err != nil {
		return nil, fmt.Errorf("the service for virtual machines doesn't answer: %w", err)
	}
	e.l = l
	return l, nil
}

// Close ends the connection, so that the service can end.
func (e *Libvirt) Close() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.l != nil {
		e.l.Disconnect()
		e.l = nil
	}
}

func idOf(u libvirt.UUID) string {
	return fmt.Sprintf("%x-%x-%x-%x-%x", u[:4], u[4:6], u[6:8], u[8:10], u[10:])
}

func (e *Libvirt) dom(id string) (*libvirt.Libvirt, libvirt.Domain, error) {
	var d libvirt.Domain
	l, err := e.conn()
	if err != nil {
		return nil, d, err
	}
	var u libvirt.UUID
	if n, _ := fmt.Sscanf(strings.ReplaceAll(id, "-", ""), "%32x", (*hex)(&u)); n != 1 {
		return nil, d, fmt.Errorf("%q isn't a machine's number", id)
	}
	d, err = l.DomainLookupByUUID(u)
	return l, d, err
}

// hex reads the 16 bytes of a number.
type hex libvirt.UUID

func (h *hex) Scan(s fmt.ScanState, _ rune) error {
	for i := range h {
		var b [2]rune
		for j := range b {
			r, _, err := s.ReadRune()
			if err != nil {
				return err
			}
			b[j] = r
		}
		if _, err := fmt.Sscanf(string(b[:]), "%02x", &h[i]); err != nil {
			return err
		}
	}
	return nil
}

func (e *Libvirt) List() ([]Dom, error) {
	l, err := e.conn()
	if err != nil {
		return nil, err
	}
	ds, _, err := l.ConnectListAllDomains(1, 0)
	if err != nil {
		return nil, err
	}
	out := []Dom{}
	for _, d := range ds {
		s, why, err := l.DomainGetState(d, 0)
		if err != nil {
			continue // it was removed just now
		}
		x := Dom{ID: idOf(d.UUID), Name: d.Name, State: "stopped"}
		switch libvirt.DomainState(s) {
		case libvirt.DomainRunning, libvirt.DomainBlocked:
			x.State = "running"
		case libvirt.DomainPaused:
			x.State = "paused"
			if libvirt.DomainPausedReason(why) == libvirt.DomainPausedIoerror {
				x.Bad = "it was paused because its disk can't be written. The storage may be full"
			}
		case libvirt.DomainShutdown:
			x.State = "stopping"
		case libvirt.DomainPmsuspended:
			x.State = "sleeping"
		case libvirt.DomainCrashed:
			x.Bad = "its system has crashed"
		case libvirt.DomainShutoff:
			switch libvirt.DomainShutoffReason(why) {
			case libvirt.DomainShutoffCrashed:
				x.Bad = "it has crashed"
			case libvirt.DomainShutoffFailed:
				x.Bad = "it couldn't be started"
			}
		}
		out = append(out, x)
	}
	return out, nil
}

func (e *Libvirt) Define(text string) (string, error) {
	l, err := e.conn()
	if err != nil {
		return "", err
	}
	d, err := l.DomainDefineXMLFlags(text, libvirt.DomainDefineValidate)
	if err != nil {
		return "", err
	}
	return l.DomainGetXMLDesc(d, libvirt.DomainXMLSecure|libvirt.DomainXMLInactive)
}

func (e *Libvirt) Forget(id string) error {
	l, d, err := e.dom(id)
	if err != nil {
		return err
	}
	return l.DomainUndefineFlags(d, libvirt.DomainUndefineManagedSave|libvirt.DomainUndefineSnapshotsMetadata|libvirt.DomainUndefineKeepNvram|libvirt.DomainUndefineKeepTpm)
}

func (e *Libvirt) Live(id string) (string, error) {
	l, d, err := e.dom(id)
	if err != nil {
		return "", err
	}
	return l.DomainGetXMLDesc(d, 0)
}

func (e *Libvirt) Do(id, what string) error {
	l, d, err := e.dom(id)
	if err != nil {
		return err
	}
	switch what {
	case "start":
		return l.DomainCreate(d)
	case "shutdown":
		return l.DomainShutdown(d)
	case "end":
		return l.DomainDestroyFlags(d, libvirt.DomainDestroyGraceful)
	case "reboot":
		return l.DomainReboot(d, 0)
	case "reset":
		return l.DomainReset(d, 0)
	case "pause":
		return l.DomainSuspend(d)
	case "resume":
		return l.DomainResume(d)
	}
	return errors.New("this isn't possible")
}

func (e *Libvirt) Use(id string) (Load, error) {
	l, d, err := e.dom(id)
	if err != nil {
		return Load{}, err
	}
	look := func() (Load, int64, error) {
		var out Load
		var cpu int64
		rs, err := l.ConnectGetAllDomainStats([]libvirt.Domain{d}, uint32(libvirt.DomainStatsCPUTotal|libvirt.DomainStatsBalloon|libvirt.DomainStatsBlock|libvirt.DomainStatsInterface), 0)
		if err != nil {
			return out, 0, err
		}
		for _, r := range rs {
			for _, p := range r.Params {
				v := number(p.Value.I)
				switch {
				case p.Field == "cpu.time":
					cpu = v
				case p.Field == "balloon.rss":
					out.Memory = v * 1024
				case strings.HasSuffix(p.Field, ".rd.bytes"):
					out.Read += v
				case strings.HasSuffix(p.Field, ".wr.bytes"):
					out.Written += v
				case strings.HasSuffix(p.Field, ".rx.bytes"):
					out.In += v
				case strings.HasSuffix(p.Field, ".tx.bytes"):
					out.Out += v
				}
			}
		}
		return out, cpu, nil
	}
	_, a, err := look()
	if err != nil {
		return Load{}, err
	}
	t := time.Now()
	time.Sleep(time.Second)
	out, b, err := look()
	out.CPU = float64(b-a) / float64(time.Since(t)) * 100
	return out, err
}

func number(v any) int64 {
	switch v := v.(type) {
	case int32:
		return int64(v)
	case uint32:
		return int64(v)
	case int64:
		return v
	case uint64:
		return int64(v)
	}
	return 0
}

// Net makes the server's own networks for machines, if they aren't there: one that leads
// outside, and one in which machines only reach each other and the server.
func (e *Libvirt) Net() error {
	l, err := e.conn()
	if err != nil {
		return err
	}
	ensure := func(name, text string) error {
		if n, err := l.NetworkLookupByName(name); err == nil {
			if a, err := l.NetworkIsActive(n); err == nil && a == 0 {
				return l.NetworkCreate(n)
			}
			return nil
		}
		_, err := l.NetworkCreateXML(text)
		return err
	}
	if err := ensure("default", `<network><name>default</name><bridge name="`+nat+`" stp="on" delay="0"/><forward mode="nat"/><ip address="192.168.122.1" netmask="255.255.255.0"><dhcp><range start="192.168.122.2" end="192.168.122.254"/></dhcp></ip></network>`); err != nil {
		return err
	}
	// The others can do without this one, for example if its addresses are taken.
	if err := ensure("inside", `<network><name>inside</name><bridge name="`+inside+`" stp="on" delay="0"/><ip address="192.168.123.1" netmask="255.255.255.0"><dhcp><range start="192.168.123.2" end="192.168.123.254"/></dhcp></ip></network>`); err != nil {
		log.Printf("the network between machines can't be made: %v", err)
	}
	return nil
}

// EndAll ends all machines, and waits until they have. Those that don't end by themselves
// are switched off.
func EndAll(e Engine, wait time.Duration) error {
	return end(e, func(Dom) bool { return true }, wait)
}

func end(e Engine, which func(Dom) bool, wait time.Duration) error {
	began, asked := time.Now(), map[string]time.Time{}
	for {
		ds, err := e.List()
		if err != nil {
			return err
		}
		left := 0
		for _, d := range ds {
			if d.State == "stopped" || !which(d) {
				continue
			}
			left++
			if time.Since(began) >= wait || d.Bad != "" {
				if err := e.Do(d.ID, "end"); err != nil {
					asked[d.ID] = time.Now()
					if time.Since(began) > wait+time.Minute {
						return fmt.Errorf("%s can't be ended: %w", d.Name, err)
					}
				}
				continue
			}
			if time.Since(asked[d.ID]) < 15*time.Second { // a system that is just starting doesn't notice the first time
				continue
			}
			if d.State == "paused" {
				e.Do(d.ID, "resume")
			}
			e.Do(d.ID, "shutdown")
			asked[d.ID] = time.Now()
		}
		if left == 0 {
			return nil
		}
		time.Sleep(min(500*time.Millisecond, max(wait/10, time.Millisecond)))
	}
}

// screen connects to the picture of a machine that runs.
func screen(live string) (net.Conn, error) {
	n, err := parse(live)
	if err != nil {
		return nil, err
	}
	for _, g := range n.find("devices").all("graphics") {
		if g.get("type") != "vnc" {
			continue
		}
		for _, l := range g.all("listen") {
			if s := l.get("socket"); s != "" {
				return net.DialTimeout("unix", s, 5*time.Second)
			}
		}
		if p := g.get("port"); p != "" && p != "-1" {
			return net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", p), 5*time.Second)
		}
	}
	return nil, errors.New("this machine has no screen that can be shown here")
}

// Quiet asks the system in a machine to write everything that it keeps in its memory, and then
// to wait. That needs the guest agent in it.
func (e *Libvirt) Quiet(id string, yes bool) error {
	l, d, err := e.dom(id)
	if err != nil {
		return err
	}
	if yes {
		_, err = l.DomainFsfreeze(d, nil, 0)
	} else {
		_, err = l.DomainFsthaw(d, nil, 0)
	}
	return err
}
