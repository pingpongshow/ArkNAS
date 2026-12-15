package vm

import (
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/digitalocean/go-libvirt"
)

// Counted is what a machine has used since it was started.
type Counted struct {
	CPU     int64 // in billionths of a second
	Memory  int64 // of the server, in bytes
	Given   int64 // what the system in it may use now, in bytes
	Read    int64
	Written int64
	In      int64
	Out     int64
}

// Found is an address of one of a machine's network cards.
type Found struct {
	MAC     string
	Address string
}

// More is what an Engine does for machines that are there.
type More interface {
	// Versions are those of libvirt and QEMU.
	Versions() (libvirt, qemu string, err error)
	// Models are the names of processors that it could show to a machine here.
	Models() ([]string, error)
	Counted() (map[string]Counted, error)
	// Addresses asks the machine itself ("agent"), or what the server has seen of it ("seen").
	Addresses(id, whom string) ([]Found, error)
	// Save keeps the state of a running machine in a file, and Restore goes on with it.
	Save(id, file string) error
	Restore(file string) error
	// Clock tells the system in it what time it is. That needs the guest agent.
	Clock(id string) error
	// Device changes one of a running machine: "update", "attach" or "detach".
	Device(id, what, text string) error
	// Resize lets a running machine see a larger disk.
	Resize(id, target string, bytes int64) error
	// Memory says how much the system in it may use now.
	Memory(id string, mb int) error
}

func dotted(v uint64) string { return fmt.Sprintf("%d.%d.%d", v/1000000, v/1000%1000, v%1000) }

func (e *Libvirt) Versions() (string, string, error) {
	l, err := e.conn()
	if err != nil {
		return "", "", err
	}
	a, err := l.ConnectGetLibVersion()
	if err != nil {
		return "", "", err
	}
	b, err := l.ConnectGetVersion()
	return dotted(a), dotted(b), err
}

func (e *Libvirt) Models() ([]string, error) {
	l, err := e.conn()
	if err != nil {
		return nil, err
	}
	t, err := l.ConnectGetDomainCapabilities(nil, libvirt.OptString{"x86_64"}, libvirt.OptString{"q35"}, libvirt.OptString{"kvm"}, 0)
	if err != nil {
		return nil, err
	}
	return usable(t)
}

func usable(text string) ([]string, error) {
	n, err := parse(text)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, m := range n.find("cpu").all("mode") {
		if m.get("name") == "custom" {
			for _, k := range m.all("model") {
				if k.get("usable") == "yes" {
					out = append(out, k.val())
				}
			}
		}
	}
	slices.SortFunc(out, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) })
	return out, nil
}

func (e *Libvirt) Counted() (map[string]Counted, error) {
	l, err := e.conn()
	if err != nil {
		return nil, err
	}
	// One that just does something else isn't waited for.
	rs, err := l.ConnectGetAllDomainStats(nil, uint32(libvirt.DomainStatsCPUTotal|libvirt.DomainStatsBalloon|libvirt.DomainStatsBlock|libvirt.DomainStatsInterface), uint32(libvirt.ConnectGetAllDomainsStatsActive|libvirt.ConnectGetAllDomainsStatsNowait))
	if err != nil {
		return nil, err
	}
	out := map[string]Counted{}
	for _, r := range rs {
		out[idOf(r.Dom.UUID)] = counted(r.Params)
	}
	return out, nil
}

func counted(ps []libvirt.TypedParam) (c Counted) {
	for _, p := range ps {
		v := number(p.Value.I)
		switch {
		case p.Field == "cpu.time":
			c.CPU = v
		case p.Field == "balloon.rss":
			c.Memory = v * 1024
		case p.Field == "balloon.current":
			c.Given = v * 1024
		case strings.HasSuffix(p.Field, ".rd.bytes"):
			c.Read += v
		case strings.HasSuffix(p.Field, ".wr.bytes"):
			c.Written += v
		case strings.HasSuffix(p.Field, ".rx.bytes"):
			c.In += v
		case strings.HasSuffix(p.Field, ".tx.bytes"):
			c.Out += v
		}
	}
	return c
}

func (e *Libvirt) Addresses(id, whom string) ([]Found, error) {
	l, d, err := e.dom(id)
	if err != nil {
		return nil, err
	}
	from := []libvirt.DomainInterfaceAddressesSource{libvirt.DomainInterfaceAddressesSrcAgent}
	if whom != "agent" {
		from = []libvirt.DomainInterfaceAddressesSource{libvirt.DomainInterfaceAddressesSrcLease, libvirt.DomainInterfaceAddressesSrcArp}
	}
	var out []Found
	for _, f := range from {
		is, e := l.DomainInterfaceAddresses(d, uint32(f), 0)
		if e != nil {
			err = e
			continue
		}
		for _, i := range is {
			if len(i.Hwaddr) == 0 {
				continue
			}
			for _, a := range i.Addrs {
				if x := (Found{strings.ToLower(i.Hwaddr[0]), a.Addr}); useful(a.Addr) && !slices.Contains(out, x) {
					out = append(out, x)
				}
			}
		}
	}
	if len(out) > 0 {
		err = nil
	}
	return out, err
}

// useful says whether other computers can use an address.
func useful(s string) bool {
	a, err := netip.ParseAddr(s)
	return err == nil && a.IsGlobalUnicast()
}

func (e *Libvirt) Save(id, file string) error {
	l, d, err := e.dom(id)
	if err != nil {
		return err
	}
	return l.DomainSaveFlags(d, file, nil, 0)
}

func (e *Libvirt) Restore(file string) error {
	l, err := e.conn()
	if err != nil {
		return err
	}
	return l.DomainRestoreFlags(file, nil, uint32(libvirt.DomainSaveRunning))
}

func (e *Libvirt) Clock(id string) error {
	l, d, err := e.dom(id)
	if err != nil {
		return err
	}
	now := time.Now()
	return l.DomainSetTime(d, now.Unix(), uint32(now.Nanosecond()), 0)
}

func (e *Libvirt) Device(id, what, text string) error {
	l, d, err := e.dom(id)
	if err != nil {
		return err
	}
	switch what {
	case "update":
		// A disc is taken out even if the system in the machine holds on to it, as with a pin.
		return l.DomainUpdateDeviceFlags(d, text, libvirt.DomainDeviceModifyLive|libvirt.DomainDeviceModifyForce)
	case "attach":
		return l.DomainAttachDeviceFlags(d, text, uint32(libvirt.DomainDeviceModifyLive))
	}
	return l.DomainDetachDeviceFlags(d, text, uint32(libvirt.DomainDeviceModifyLive))
}

func (e *Libvirt) Resize(id, target string, bytes int64) error {
	l, d, err := e.dom(id)
	if err != nil {
		return err
	}
	return l.DomainBlockResize(d, target, uint64(bytes), libvirt.DomainBlockResizeBytes)
}

func (e *Libvirt) Memory(id string, mb int) error {
	l, d, err := e.dom(id)
	if err != nil {
		return err
	}
	return l.DomainSetMemoryFlags(d, uint64(mb)*1024, uint32(libvirt.DomainMemLive))
}
