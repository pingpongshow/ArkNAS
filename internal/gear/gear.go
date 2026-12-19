// Package gear tells more about the devices in the server than which machine could have them:
// how fast each is connected and could be, what hangs on which controller, and what changed.
package gear

import (
	"cmp"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"arrayinspect/internal/vm"
)

// Link is how a card is connected. Its speeds are in GT/s, such as 16 for PCI Express 4.0.
type Link struct {
	Speed     float64 `json:"speed"` // now. Many cards slow down while they have nothing to do
	Width     int     `json:"width"` // lanes in use
	Most      float64 `json:"most_speed"`
	MostWidth int     `json:"most_width"`
	Slot      float64 `json:"slot_speed,omitempty"` // what the slot can do
	SlotWidth int     `json:"slot_width,omitempty"`
	// Slow is "slot" if the slot can't do what the card could, or "seat" if the card uses fewer
	// lanes than both can, and only if that limits what hangs on it.
	Slow string `json:"slow,omitempty"`
	// Inside is a link on the card's own board, behind a switch, such as between the parts of
	// a controller with 16 ports. Nobody can change it by putting the card into another slot.
	Inside bool `json:"inside,omitempty"`
	// Narrow says that it runs with fewer lanes or slower than the card could.
	Narrow   bool    `json:"narrow,omitempty"`
	GBs      float64 `json:"gbs,omitempty"`  // what goes through in GB/s, at its best
	Need     float64 `json:"need,omitempty"` // what the drives and network ports behind it could use at most, in GB/s
	Drives   int     `json:"drives,omitempty"`
	SSDs     bool    `json:"ssds,omitempty"` // they're all SSDs
	Nets     int     `json:"nets,omitempty"`
	could    string  // what Slow would be if nothing were known about its use
	measured bool    // what is on it says how much it's used: drives, network ports, or a bridge to them
}

// Device is one in the server, with everything that is known about it.
type Device struct {
	vm.Device
	Sort   string   `json:"sort"` // "graphics", "network", "drives", "usb" or "board"
	Link   *Link    `json:"link,omitempty"`
	Ports  int      `json:"ports,omitempty"` // of a controller for drives, and how many of them have a drive
	Full   int      `json:"ports_used,omitempty"`
	Disks  []string `json:"disks"` // the kernel's names of the drives on it
	Held   bool     `json:"held"`  // no driver of the server has it, because it's kept for machines
	Reset  bool     `json:"can_reset,omitempty"`
	Screen bool     `json:"screen,omitempty"` // the server's own screen is on it
	Nets   []string `json:"nets,omitempty"`   // the kernel's names of its network cards
}

// USB is one device in the tree.
type USB struct {
	At     string   `json:"at"` // such as "1-2.3"
	In     string   `json:"in,omitempty"`
	ID     string   `json:"id"`
	Name   string   `json:"name"`
	Hub    bool     `json:"hub,omitempty"`
	Root   bool     `json:"root,omitempty"` // sockets of the board or of a card
	Ports  int      `json:"ports,omitempty"`
	Mbit   int      `json:"mbit,omitempty"`
	Slow   bool     `json:"slow,omitempty"` // a drive that could be faster in another socket
	Runs   string   `json:"driver,omitempty"`
	Busy   string   `json:"busy,omitempty"`
	By     string   `json:"by,omitempty"`
	Disks  []string `json:"disks"`
	Serial string   `json:"serial,omitempty"`
}

var pci = regexp.MustCompile(`^[0-9a-f]{4}:[0-9a-f]{2}:[0-9a-f]{2}\.[0-7]$`)

func word(f string) string { b, _ := os.ReadFile(f); return strings.TrimSpace(string(b)) }
func num(f string) int     { n, _ := strconv.Atoi(word(f)); return max(n, 0) }

// speed reads "16.0 GT/s PCIe".
func speed(f string) float64 {
	s, _, _ := strings.Cut(word(f), " ")
	n, err := strconv.ParseFloat(s, 64)
	if err != nil || n > 1000 {
		return 0
	}
	return n
}

// through says how much goes through a link, so that they can be compared.
func through(gt float64, width int) float64 {
	if gt < 8 {
		return gt * float64(width) * .8 // they need more for checking
	}
	return gt * float64(width) * .98
}

func link(dir string) *Link {
	l := Link{Speed: speed(dir + "/current_link_speed"), Width: num(dir + "/current_link_width"), Most: speed(dir + "/max_link_speed"), MostWidth: num(dir + "/max_link_width")}
	if l.Width == 0 || l.Most == 0 || l.MostWidth == 0 || l.MostWidth > 64 {
		return nil // not PCI Express, or a part of the board that only pretends
	}
	if at, err := filepath.EvalSymlinks(dir); err == nil && pci.MatchString(filepath.Base(filepath.Dir(at))) {
		up := filepath.Dir(at)
		l.Slot, l.SlotWidth = speed(up+"/max_link_speed"), num(up+"/max_link_width")
		// Only a root port leads to a slot. Below another bridge, it's a switch's port.
		l.Inside = pci.MatchString(filepath.Base(filepath.Dir(up)))
	}
	best := l.Most
	if l.Slot > 0 {
		best = min(l.Slot, l.Most)
	}
	l.GBs = through(best, l.Width) / 8
	l.Narrow = l.Width < l.MostWidth || best < l.Most
	if l.Slot == 0 || l.SlotWidth == 0 || l.Inside {
		return &l
	}
	can, gives := through(l.Most, l.MostWidth), through(min(l.Slot, l.Most), min(l.SlotWidth, l.MostWidth))
	switch {
	case l.Width < min(l.MostWidth, l.SlotWidth):
		l.could = "seat"
	case gives < can*.95 || l.Width < l.MostWidth:
		l.could = "slot"
	}
	l.Slow = l.could
	return &l
}

// use says what the drives and network ports behind a place could use at most, in GB/s.
func use(sys, at string) (gbs float64, drives int, ssds bool, nets int) {
	ssds = true
	bs, _ := filepath.Glob(filepath.Join(sys, "class/block/*"))
	for _, b := range bs {
		p, err := filepath.EvalSymlinks(b)
		if err != nil || !strings.HasPrefix(p, at+"/") || strings.Contains(p, "/virtual/") {
			continue
		}
		if _, err := os.Stat(p + "/partition"); err == nil {
			continue
		}
		drives++
		spins := word(p+"/queue/rotational") == "1"
		ssds = ssds && !spins
		switch {
		case spins:
			gbs += .27 // a fast hard disk
		case strings.Contains(p, "/nvme"):
			gbs += 3.5
		case strings.Contains(p, "/ata"):
			gbs += .55 // SATA
		default:
			gbs += 1.1 // SAS with 12 Gbit/s
		}
	}
	ns, _ := filepath.Glob(filepath.Join(sys, "class/net/*/device"))
	for _, n := range ns {
		if p, err := filepath.EvalSymlinks(n); err == nil && (p == at || strings.HasPrefix(p, at+"/")) {
			nets++
			if m := num(filepath.Join(filepath.Dir(n), "speed")); m > 0 {
				gbs += float64(m) / 8000 * 2 // both ways at once
			}
		}
	}
	return gbs, drives, ssds && drives > 0, nets
}

// judge decides whether a link limits what hangs on it. Only that of a slot is told: those
// inside a card can't be changed.
func (l *Link) judge(sys, at string) {
	l.Need, l.Drives, l.SSDs, l.Nets = use(sys, at)
	switch {
	case !l.Narrow || l.Inside:
		l.Slow = ""
	case l.Drives+l.Nets == 0:
		// Nothing is known about how much it's used, such as of a graphics card: as before,
		// unless it's a controller or bridge with nothing on it.
		if !l.measured {
			l.Slow = l.could
		} else {
			l.Slow = ""
		}
	case l.GBs >= l.Need:
		l.Slow = "" // enough for what is on it
	default:
		l.Slow = l.could
	}
}

// sorted says to what a class of PCI devices belongs.
func sorted(class string) string {
	switch {
	case strings.HasPrefix(class, "03"), strings.HasPrefix(class, "04"), strings.HasPrefix(class, "12"):
		return "graphics"
	case strings.HasPrefix(class, "02"), strings.HasPrefix(class, "0d"):
		return "network"
	case strings.HasPrefix(class, "01"):
		return "drives"
	case strings.HasPrefix(class, "0c03"):
		return "usb"
	}
	return "board"
}

// disksBelow are the whole disks whose way to the processor goes through a place.
func disksBelow(sys string) map[string][]string {
	out := map[string][]string{}
	bs, _ := filepath.Glob(filepath.Join(sys, "class/block/*"))
	for _, b := range bs {
		at, err := filepath.EvalSymlinks(b)
		if err != nil {
			continue
		}
		if _, err := os.Stat(at + "/partition"); err == nil {
			continue
		}
		last := ""
		for _, p := range strings.Split(at, "/") {
			if pci.MatchString(p) {
				last = p
			}
			if regexp.MustCompile(`^\d+-[\d.]+$`).MatchString(p) {
				out["usb "+p] = append(out["usb "+p], filepath.Base(at))
			}
		}
		if last != "" {
			out[last] = append(out[last], filepath.Base(at))
		}
	}
	return out
}

// Look adds to each PCI device what is known about it. ds are all devices of the server.
func Look(sys string, ds []vm.Device) []Device {
	out := []Device{}
	disks := disksBelow(sys)
	nets := map[string][]string{}
	ns, _ := filepath.Glob(filepath.Join(sys, "class/net/*/device"))
	for _, n := range ns {
		if at, err := filepath.EvalSymlinks(n); err == nil {
			for _, p := range slices.Backward(strings.Split(at, "/")) { // virtio has a level of its own
				if pci.MatchString(p) {
					nets[p] = append(nets[p], filepath.Base(filepath.Dir(n)))
					break
				}
			}
		}
	}
	for _, d := range ds {
		if d.Kind != "pci" {
			continue
		}
		dir := filepath.Join(sys, "bus/pci/devices", d.ID)
		x := Device{Device: d, Sort: sorted(strings.TrimPrefix(word(dir+"/class"), "0x")), Link: link(dir), Disks: disks[d.ID], Nets: nets[d.ID], Held: d.Runs == "vfio-pci", Screen: word(dir+"/boot_vga") == "1"}
		if x.Link != nil {
			at, _ := filepath.EvalSymlinks(dir)
			class := strings.TrimPrefix(word(dir+"/class"), "0x")
			x.Link.measured = x.Sort == "drives" || x.Sort == "network" || strings.HasPrefix(class, "0604")
			x.Link.judge(sys, at)
		}
		if x.Disks == nil {
			x.Disks = []string{}
		}
		if x.Sort == "drives" || x.Sort == "usb" {
			x.Ports, x.Full = ports(dir)
		}
		if _, err := os.Stat(dir + "/reset"); err == nil && d.Busy == "" {
			x.Reset = true
		}
		out = append(out, x)
	}
	order := []string{"graphics", "network", "drives", "usb", "board"}
	slices.SortStableFunc(out, func(a, b Device) int {
		return cmp.Or(slices.Index(order, a.Sort)-slices.Index(order, b.Sort), cmp.Compare(a.ID, b.ID))
	})
	return out
}

// ports counts those of a SATA or SAS controller, and how many have something at the other end.
func ports(dir string) (all, full int) {
	as, _ := filepath.Glob(dir + "/ata*/link*")
	for _, a := range as {
		all++
		if t, _ := filepath.Glob(a + "/dev*/ata_device/dev*/class"); slices.ContainsFunc(t, func(f string) bool { c := word(f); return c != "" && c != "none" && c != "unknown" }) {
			full++
		}
	}
	if all == 0 {
		ps, _ := filepath.Glob(dir + "/host*/phy-*/sas_phy/phy-*")
		for _, p := range ps {
			all++
			if r := word(p + "/negotiated_linkrate"); strings.Contains(r, "Gbit") {
				full++
			}
		}
	}
	return all, full
}

var usbAt = regexp.MustCompile(`^(usb\d+|\d+-[\d.]+)$`)

// Tree lists what is plugged in by USB, each after what it is plugged into.
func Tree(sys string, ds []vm.Device) []USB {
	out := []USB{}
	disks := disksBelow(sys)
	us, _ := filepath.Glob(filepath.Join(sys, "bus/usb/devices/*"))
	for _, u := range us {
		n := filepath.Base(u)
		if !usbAt.MatchString(n) || word(u+"/idVendor") == "" {
			continue
		}
		x := USB{At: n, ID: word(u+"/idVendor") + ":" + word(u+"/idProduct"), Hub: word(u+"/bDeviceClass") == "09", Root: strings.HasPrefix(n, "usb"), Ports: num(u + "/maxchild"), Serial: word(u + "/serial"), Disks: disks["usb "+n]}
		if s, err := strconv.ParseFloat(word(u+"/speed"), 64); err == nil {
			x.Mbit = int(s)
		}
		if x.Disks == nil || x.Hub {
			x.Disks = []string{}
		}
		if !x.Root {
			if i := strings.LastIndex(n, "."); i > 0 {
				x.In = n[:i]
			} else {
				b, _, _ := strings.Cut(n, "-")
				x.In = "usb" + b
			}
		}
		// One that can do more says version 2.10 while it's in a slower socket.
		v, _ := strconv.ParseFloat(word(u+"/version"), 64)
		x.Slow = len(x.Disks) > 0 && x.Mbit == 480 && v > 2.05
		for _, d := range ds {
			if d.Kind == "usb" && d.ID == x.ID {
				x.Name, x.Runs, x.By = d.Name, d.Runs, d.By
				if !x.Hub {
					x.Busy = d.Busy
				}
			}
		}
		out = append(out, x)
	}
	slices.SortFunc(out, func(a, b USB) int { return slices.Compare(steps(a.At), steps(b.At)) })
	return out
}

// steps is the way to a socket, for the order: first the bus, then each socket on the way.
func steps(at string) (out []int) {
	if n, ok := strings.CutPrefix(at, "usb"); ok {
		x, _ := strconv.Atoi(n)
		return []int{x}
	}
	for _, p := range strings.FieldsFunc(at, func(r rune) bool { return r == '-' || r == '.' }) {
		x, _ := strconv.Atoi(p)
		out = append(out, x)
	}
	return out
}

// Net is how fast a network card is, and could be.
type Net struct {
	Name   string `json:"name"`
	Model  string `json:"model,omitempty"`
	At     string `json:"at,omitempty"` // its address, if it's a PCI device
	Driver string `json:"driver,omitempty"`
	Plug   bool   `json:"plugged"`
	WiFi   bool   `json:"wifi,omitempty"`
	Mbit   int    `json:"mbit,omitempty"`
	Most   int    `json:"most_mbit,omitempty"`
	Other  int    `json:"other_most_mbit,omitempty"` // what the other end offers, if it says so
	Slow   string `json:"slow,omitempty"`            // "cable" if both ends could do more, or "other" if the other end can't
}

var modes = regexp.MustCompile(`\b(\d+)base`)

// Ethtool fills in what the kernel's tool says about a card.
func (n *Net) Ethtool(text string) {
	part := ""
	for _, l := range strings.Split(text, "\n") {
		if k, _, ok := strings.Cut(strings.TrimSpace(l), ":"); ok {
			part = k
		}
		for _, m := range modes.FindAllStringSubmatch(l, -1) {
			v, _ := strconv.Atoi(m[1])
			switch part {
			case "Supported link modes":
				n.Most = max(n.Most, v)
			case "Link partner advertised link modes":
				n.Other = max(n.Other, v)
			}
		}
	}
	if !n.Plug || n.Mbit == 0 || n.Most == 0 || n.Mbit >= n.Most {
		return
	}
	switch {
	case n.Other > n.Mbit, n.Mbit <= 100 && n.Other == 0:
		n.Slow = "cable"
	case n.Other > 0:
		n.Slow = "other"
	}
}

// Known is one device as it was when somebody last looked at the changes.
type Known struct {
	At   string `json:"at"`
	Is   string `json:"is"`
	Name string `json:"name"`
}

// Change is one that is new, gone or in another place.
type Change struct {
	What string `json:"what"` // "new", "gone" or "moved"
	Name string `json:"name"`
	At   string `json:"at,omitempty"`
	Was  string `json:"was,omitempty"`
}

// Remember makes the list to compare with. The board's own parts don't matter.
func Remember(ds []Device) []Known {
	out := []Known{}
	for _, d := range ds {
		if d.Sort != "board" {
			out = append(out, Known{d.ID, d.Is, d.Name})
		}
	}
	return out
}

// Changes compares.
func Changes(was, now []Known) []Change {
	out := []Change{}
	old, left := slices.Clone(was), []Known{}
	for _, n := range now {
		if i := slices.IndexFunc(old, func(o Known) bool { return o.At == n.At && o.Is == n.Is }); i >= 0 {
			old = slices.Delete(old, i, i+1)
		} else {
			left = append(left, n)
		}
	}
	for _, n := range left {
		if i := slices.IndexFunc(old, func(o Known) bool { return o.Is == n.Is }); i >= 0 {
			out = append(out, Change{"moved", n.Name, n.At, old[i].At})
			old = slices.Delete(old, i, i+1)
		} else {
			out = append(out, Change{What: "new", Name: n.Name, At: n.At})
		}
	}
	for _, o := range old {
		out = append(out, Change{What: "gone", Name: o.Name, Was: o.At})
	}
	return out
}
