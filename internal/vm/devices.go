package vm

import (
	"bufio"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Device is one that a machine can have for itself.
type Device struct {
	ID    string `json:"id"`              // "0000:01:00.0", or "046d:c52b" for USB
	Kind  string `json:"kind"`            // "pci" or "usb"
	Name  string `json:"name"`            // maker and product
	Class string `json:"class,omitempty"` // such as "VGA compatible controller"
	Group string `json:"group,omitempty"` // devices of one group can only be given away together
	Busy  string `json:"busy,omitempty"`  // why the server needs it
	By    string `json:"by,omitempty"`    // the name of the machine that has it
	Runs  string `json:"driver,omitempty"`
	Is    string `json:"number,omitempty"` // maker and product of a PCI device, such as "10de:2882"

	Battery bool `json:"battery,omitempty"` // a battery backup (UPS) at USB
	Virtual bool `json:"virtual,omitempty"` // a part of a card that the card itself offers for machines
}

func word(f string) string { b, _ := os.ReadFile(f); return strings.TrimSpace(string(b)) }

// names looks numbers up in the list of makers and products. ids has the numbers of a maker
// and a product without 0x.
func lookup(file string, ids [][2]string, class []string) (map[[2]string]string, map[string]string) {
	out, kinds := map[[2]string]string{}, map[string]string{}
	f, err := os.Open(file)
	if err != nil {
		return out, kinds
	}
	defer f.Close()
	maker, kind, inKinds := "", "", false
	makers := map[string]string{}
	for s := bufio.NewScanner(f); s.Scan(); {
		l := s.Text()
		if l == "" || l[0] == '#' {
			continue
		}
		if !strings.HasPrefix(l, "\t") {
			if inKinds = strings.HasPrefix(l, "C "); inKinds {
				kind = l[2:4]
				continue
			}
			if len(l) > 6 {
				maker = l[:4]
				makers[maker] = strings.TrimSpace(l[4:])
			}
			continue
		}
		if strings.HasPrefix(l, "\t\t") || len(l) < 5 {
			continue
		}
		if inKinds {
			if k := kind + l[1:3]; slices.Contains(class, k) {
				kinds[k] = strings.TrimSpace(l[3:])
			}
		} else if k := [2]string{maker, l[1:5]}; slices.Contains(ids, k) {
			out[k] = makers[maker] + " " + strings.TrimSpace(l[5:])
		}
	}
	for _, k := range ids {
		if out[k] == "" {
			out[k] = strings.TrimSpace(makers[k[0]] + " " + k[0] + ":" + k[1])
		}
	}
	return out, kinds
}

// Devices lists what a machine could have. sys is /sys. disks are the kernel's names of all
// disks that the server uses, such as "sda".
func Devices(sys string, disks []string) []Device {
	return slices.DeleteFunc(All(sys, disks), func(d Device) bool { return d.Busy == board })
}

const board = "it's a part of the server's board"

func driver(p string) string {
	at, err := filepath.EvalSymlinks(p + "/driver")
	if err != nil {
		return ""
	}
	return filepath.Base(at)
}

// All lists everything that is in the server.
func All(sys string, disks []string) []Device {
	out := []Device{}
	var ids, usb [][2]string
	var class []string
	needs := map[string]string{} // by address: why the server needs it
	// A disk or network card is somewhere below its controller, and so is everything on the way.
	above := func(link, why string) {
		at, err := filepath.EvalSymlinks(link)
		if err != nil {
			return
		}
		for _, p := range strings.Split(at, "/") {
			if goodPCI.MatchString(p) {
				needs[p] = why
			}
		}
	}
	for _, d := range disks {
		above(filepath.Join(sys, "class/block", d), "disks of the server are connected to it")
	}
	ns, _ := filepath.Glob(filepath.Join(sys, "class/net/*"))
	for _, n := range ns {
		if word(n+"/operstate") == "up" {
			above(n+"/device", "the server's network goes through it")
		}
	}
	ps, _ := filepath.Glob(filepath.Join(sys, "bus/pci/devices/*"))
	for _, p := range ps {
		c := strings.TrimPrefix(word(p+"/class"), "0x")
		if len(c) < 4 {
			continue
		}
		d := Device{ID: filepath.Base(p), Kind: "pci", Class: c[:4], Busy: needs[filepath.Base(p)], Runs: driver(p)}
		if strings.HasPrefix(c, "06") { // bridges can't be given away
			d.Busy = board
		}
		if g, err := os.Readlink(p + "/iommu_group"); err == nil {
			d.Group = filepath.Base(g)
		} else if d.Busy == "" {
			d.Busy = "the server can't give devices away. That needs VT-d (Intel) or AMD-Vi, which may be switched off in its BIOS"
		}
		if _, err := os.Lstat(p + "/physfn"); err == nil {
			d.Virtual = true
		}
		k := [2]string{strings.TrimPrefix(word(p+"/vendor"), "0x"), strings.TrimPrefix(word(p+"/device"), "0x")}
		d.Name = k[0] + ":" + k[1]
		d.Is = d.Name
		ids, class = append(ids, k), append(class, c[:4])
		out = append(out, d)
	}
	names, kinds := lookup("/usr/share/misc/pci.ids", ids, class)
	for i := range out {
		a, b, _ := strings.Cut(out[i].Name, ":")
		out[i].Name, out[i].Class = names[[2]string{a, b}], kinds[out[i].Class]
	}
	// What one device of a group is needed for keeps all others here too.
	for i, d := range out {
		for _, o := range out {
			if d.Busy == "" && d.Group != "" && o.Group == d.Group && needs[o.ID] != "" && o.Busy != board {
				out[i].Busy = "it belongs to one group with " + o.Name + ", which the server needs"
			}
		}
	}
	us, _ := filepath.Glob(filepath.Join(sys, "bus/usb/devices/*"))
	n := len(out)
	for _, u := range us {
		v, p := word(u+"/idVendor"), word(u+"/idProduct")
		if v == "" {
			continue
		}
		d := Device{ID: v + ":" + p, Kind: "usb", Name: strings.TrimSpace(word(u+"/manufacturer") + " " + word(u+"/product")), Runs: driver(u + ":1.0")}
		if word(u+"/bDeviceClass") == "09" || v == "1d6b" { // hubs
			d.Busy = board
			if v == "1d6b" {
				d.Name = "USB sockets of the board"
			}
		}
		at, _ := filepath.EvalSymlinks(u)
		hids, _ := filepath.Glob(at + "/*/*/report_descriptor")
		for _, h := range hids { // it begins with the page of numbers for power devices
			if b, err := os.ReadFile(h); err == nil && len(b) > 1 && b[0] == 5 && b[1] == 0x84 {
				d.Battery = true
			}
		}
		for _, k := range disks {
			if b, err := filepath.EvalSymlinks(filepath.Join(sys, "class/block", k)); err == nil && at != "" && strings.HasPrefix(b, at+"/") {
				d.Busy = "the server uses this disk"
			}
		}
		usb = append(usb, [2]string{v, p})
		out = append(out, d)
	}
	names, _ = lookup("/usr/share/misc/usb.ids", usb, nil)
	for i := n; i < len(out); i++ {
		if out[i].Name == "" {
			a, b, _ := strings.Cut(out[i].ID, ":")
			out[i].Name = names[[2]string{a, b}]
		}
	}
	return out
}

// Mounted are the kernel's names of all disks from which something is mounted, also
// through encryption. info is /proc/self/mountinfo.
func Mounted(info, sys string) []string {
	out := []string{}
	for _, l := range strings.Split(word(info), "\n") {
		f := strings.Fields(l)
		i := slices.Index(f, "-")
		if i < 0 || i+2 >= len(f) || !strings.HasPrefix(f[i+2], "/dev/") {
			continue
		}
		p := f[i+2]
		if at, err := filepath.EvalSymlinks(p); err == nil {
			p = at
		}
		for _, n := range Below(sys, filepath.Base(p)) {
			if !slices.Contains(out, n) {
				out = append(out, n)
			}
		}
	}
	return out
}

// Below are the disks and partitions that a device is made of, such as one with encryption.
// It's the name itself for a usual one.
func Below(sys, name string) (out []string) {
	below, _ := os.ReadDir(filepath.Join(sys, "class/block", name, "slaves"))
	for _, b := range below {
		out = append(out, Below(sys, b.Name())...)
	}
	if len(out) == 0 {
		out = []string{name}
	}
	return out
}

// Shared says whether two devices are on the same disk.
func Shared(sys, a, b string) bool {
	for _, x := range Below(sys, a) {
		for _, y := range Below(sys, b) {
			if Whole(sys, x) == Whole(sys, y) {
				return true
			}
		}
	}
	return false
}

// Whole is the disk that a partition is on. It's the name itself for a whole disk.
func Whole(sys, name string) string {
	at, err := filepath.EvalSymlinks(filepath.Join(sys, "class/block", name))
	if err != nil {
		return name
	}
	if _, err := os.Stat(at + "/partition"); err == nil {
		return filepath.Base(filepath.Dir(at))
	}
	return name
}
