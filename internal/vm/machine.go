package vm

import (
	"cmp"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Machine is what our pages show of a virtual machine and can change.
type Machine struct {
	Name    string `json:"name"`
	ID      string `json:"id,omitempty"` // libvirt's own. It never changes
	Comment string `json:"comment,omitempty"`
	OS      string `json:"os"`               // "linux", "windows" or "other"
	System  string `json:"system,omitempty"` // which one exactly, a key of Systems
	Web     string `json:"web,omitempty"`    // a page that the system in it has. [address] in it is the machine's
	End     string `json:"end,omitempty"`    // when the server shuts down: "stop", "save" (its state is kept), or "" as in the settings
	Start   bool   `json:"start"`
	Order   int    `json:"order"`
	Wait    int    `json:"wait_seconds"` // before the next machine starts

	Memory   int    `json:"memory_mb"`
	Least    int    `json:"least_mb,omitempty"` // what it keeps when the server runs short. 0 is all of it
	CPUs     int    `json:"cpus"`
	Threads  int    `json:"threads,omitempty"`  // of each of its cores, 1 or 2
	Pinned   string `json:"pinned,omitempty"`   // threads of the server, such as "4-7,12-15"
	Emulated bool   `json:"emulated,omitempty"` // it sees a usual processor and not the server's
	Model    string `json:"model,omitempty"`    // the name of that usual one
	Chipset  string `json:"chipset"`            // the version of its hardware, such as "pc-q35-11.1"
	Firmware string `json:"firmware"`           // "bios", "uefi" or "secure" (UEFI with Secure Boot)
	TPM      bool   `json:"tpm"`

	Disks   []Disk   `json:"disks"`
	Links   []Link   `json:"networks"`
	Folders []Folder `json:"folders"`
	Screen  string   `json:"screen"`              // "vnc" or "none"
	Video   string   `json:"video"`               // "virtio", "virtio3d", "vga" or "none"
	Size    string   `json:"size,omitempty"`      // of the screen at first, such as "1920x1080"
	Keys    string   `json:"keyboard,omitempty"`  // for programs that only send letters, such as "de"
	Paste   bool     `json:"clipboard,omitempty"` // copy and paste between the window and the machine
	Sound   bool     `json:"sound"`
	PCI     []string `json:"pci"` // addresses, such as "0000:01:00.0"
	USB     []string `json:"usb"` // maker and product, such as "046d:c52b"
	// USBMust are those without which it doesn't start, and ROMs are files that replace the one in a card.
	USBMust []string          `json:"usb_must,omitempty"`
	ROMs    map[string]string `json:"roms,omitempty"`
	Own     []string          `json:"qemu,omitempty"` // lines for QEMU itself, as they are
}

// Disk is a virtual disk or disc.
type Disk struct {
	File   string `json:"file"`             // may be empty for a disc drive, or a whole disk such as /dev/disk/by-id/…
	Kind   string `json:"kind"`             // "disk" or "disc"
	Bus    string `json:"bus"`              // "virtio", "scsi", "sata", "ide" or "usb"
	Format string `json:"format"`           // "raw" or "qcow2"
	Target string `json:"target,omitempty"` // its name in the description. Empty for a new one
	Boot   int    `json:"boot"`             // 1 is tried first, 0 never
	New    int    `json:"new_gb,omitempty"` // makes the file with this size if it isn't there
	Serial string `json:"serial,omitempty"`
	Cache  string `json:"cache,omitempty"`   // "none" (the usual one), "writeback", "writethrough", "directsync" or "unsafe"
	Trim   bool   `json:"discard,omitempty"` // what is deleted in it becomes free here
	SSD    bool   `json:"ssd,omitempty"`     // the machine takes it for one
}

// Link connects a machine to a network.
type Link struct {
	MAC   string `json:"mac,omitempty"`  // empty for a new one
	To    string `json:"to"`             // a bridge such as "br0", or "direct:eth0" for a connection without one
	Boot  int    `json:"boot,omitempty"` // it may start over the network, in this order with the disks
	Model string `json:"model"`          // "virtio", "virtio-net", "e1000e", "e1000", "rtl8139" or "vmxnet3"
}

// Folder is a folder of the server that the machine sees.
type Folder struct {
	Outside string `json:"outside"`
	Tag     string `json:"tag"`  // by which the machine mounts it
	Fast    bool   `json:"fast"` // virtiofs, not the older 9p
}

const (
	gib     = 1 << 30
	nat     = "virbr0" // the server's own network for machines, with the name that Unraid uses
	inside  = "virbr1" // the one that leads nowhere
	meta    = "arknas:machine"
	metaURI = "urn:arknas:machine:1"
)

var (
	goodName  = regexp.MustCompile(`^[\pL\pN][\pL\pN ._()+-]{0,62}$`)
	goodTag   = regexp.MustCompile(`^[A-Za-z0-9._-]{1,36}$`)
	goodMAC   = regexp.MustCompile(`^([0-9a-f]{2}:){5}[0-9a-f]{2}$`)
	goodIface = regexp.MustCompile(`^(direct:)?[A-Za-z0-9._-]{1,15}$`)
	goodPCI   = regexp.MustCompile(`^[0-9a-f]{4}:[0-9a-f]{2}:[0-9a-f]{2}\.[0-7]$`)
	goodUSB   = regexp.MustCompile(`^[0-9a-f]{4}:[0-9a-f]{4}$`)
	goodChip  = regexp.MustCompile(`^(pc|q35|pc-(q35|i440fx)-\d+\.\d+)$`)
	goodWord  = regexp.MustCompile(`^[a-z0-9-]{0,30}$`)
	goodModel = regexp.MustCompile(`^[A-Za-z0-9_.-]{0,60}$`)
	goodSize  = regexp.MustCompile(`^[1-9]\d{2,3}x[1-9]\d{2,3}$`)
	goodSer   = regexp.MustCompile(`^[A-Za-z0-9._-]{0,20}$`)
)

func clean(p string) bool { return strings.HasPrefix(p, "/") && path.Clean(p) == p }

// Valid says what is wrong.
func (m Machine) Valid() error {
	if !goodName.MatchString(m.Name) || strings.HasSuffix(m.Name, " ") {
		return errors.New("a machine's name has up to 63 letters, digits, spaces and . _ - + ( )")
	}
	if !slices.Contains([]string{"linux", "windows", "other"}, m.OS) {
		return errors.New("the system is linux, windows or other")
	}
	if m.Memory < 64 || m.Memory > 16<<20 {
		return errors.New("a machine needs at least 64 MB of memory")
	}
	if m.Least != 0 && (m.Least < 64 || m.Least > m.Memory) {
		return errors.New("the least memory is from 64 MB to all of it")
	}
	if m.Threads < 0 || m.Threads > 2 || m.Threads == 2 && m.CPUs%2 != 0 {
		return errors.New("each core has 1 or 2 threads, so with 2 the number of processors is even")
	}
	if !goodWord.MatchString(m.System) || !goodWord.MatchString(m.Keys) || !goodModel.MatchString(m.Model) || m.Size != "" && !goodSize.MatchString(m.Size) {
		return errors.New("the system, keyboard, processor or size of the screen isn't possible")
	}
	if !slices.Contains([]string{"", "stop", "save"}, m.End) {
		return errors.New("when the server shuts down, a machine is shut down (stop) or its state is kept (save)")
	}
	if m.Web != "" {
		u, err := url.Parse(strings.ReplaceAll(m.Web, "[address]", "address"))
		if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" || len(m.Web) > 500 {
			return errors.New("the web page begins with http:// or https://")
		}
	}
	if m.CPUs < 1 || m.CPUs > 512 {
		return errors.New("a machine has from 1 to 512 processors")
	}
	if m.Order < -9999 || m.Order > 9999 || m.Wait < 0 || m.Wait > 3600 {
		return errors.New("the order or the time to wait isn't possible")
	}
	if _, err := threads(m.Pinned); err != nil {
		return err
	}
	if !goodChip.MatchString(m.Chipset) {
		return fmt.Errorf("the hardware version %q isn't known", m.Chipset)
	}
	if !slices.Contains([]string{"bios", "uefi", "secure"}, m.Firmware) {
		return errors.New("the firmware is bios, uefi or secure")
	}
	if m.Firmware == "secure" && !strings.Contains(m.Chipset, "q35") {
		return errors.New("Secure Boot needs the newer hardware, q35")
	}
	if m.Screen != "vnc" && m.Screen != "none" || !slices.Contains([]string{"virtio", "virtio3d", "qxl", "vga", "none"} /* qxl becomes vga */, m.Video) {
		return errors.New("this screen isn't possible")
	}
	seen := map[string]bool{}
	once := func(kind, v string) error {
		if v != "" && seen[kind+v] {
			return fmt.Errorf("%s is in it twice", v)
		}
		seen[kind+v] = true
		return nil
	}
	first := func(n int) error {
		if n > 0 && seen[fmt.Sprint("boot ", n)] {
			return errors.New("two things can't have the same place in the order in which the machine looks for its system")
		}
		seen[fmt.Sprint("boot ", n)] = true
		return nil
	}
	for _, d := range m.Disks {
		if d.Kind != "disk" && d.Kind != "disc" || !slices.Contains([]string{"virtio", "scsi", "sata", "ide", "usb"}, d.Bus) || d.Kind == "disc" && d.Bus == "virtio" {
			return fmt.Errorf("the disk %s can't be connected like that", d.File)
		}
		if d.Format != "raw" && d.Format != "qcow2" {
			return errors.New("a disk's format is raw or qcow2")
		}
		if d.File == "" && d.Kind == "disk" {
			return errors.New("a disk needs a file")
		}
		if d.File != "" && !clean(d.File) || strings.ContainsAny(d.File, "\x00\n") {
			return fmt.Errorf("%s isn't a whole path", d.File)
		}
		if d.File != "" && !strings.HasPrefix(d.File, "/mnt/") && !strings.HasPrefix(d.File, "/dev/disk/by-id/") {
			return fmt.Errorf("%s has to be below /mnt, or be a whole disk in /dev/disk/by-id", d.File)
		}
		if err := banned(d.File); err != nil {
			return err
		}
		if d.New < 0 || d.New > 100000 || d.Boot < 0 || d.Boot > 99 || !goodSer.MatchString(d.Serial) {
			return errors.New("the size, order or serial number of a disk isn't possible")
		}
		if !slices.Contains([]string{"", "none", "writeback", "writethrough", "directsync", "unsafe"}, d.Cache) {
			return errors.New("this cache for a disk isn't known")
		}
		if err := errors.Join(once("file ", d.File), once("", d.Target), first(d.Boot)); err != nil {
			return err
		}
	}
	for _, l := range m.Links {
		if l.MAC != "" && !goodMAC.MatchString(l.MAC) {
			return fmt.Errorf("%s isn't a network address", l.MAC)
		}
		if !goodIface.MatchString(l.To) {
			return errors.New("a network is the name of a bridge, or direct: and that of a connection")
		}
		if !slices.Contains(models, l.Model) {
			return fmt.Errorf("the network card %q isn't known", l.Model)
		}
		if l.Boot < 0 || l.Boot > 99 {
			return errors.New("the order isn't possible")
		}
		if err := errors.Join(once("", l.MAC), first(l.Boot)); err != nil {
			return err
		}
	}
	for _, f := range m.Folders {
		if !clean(f.Outside) || !strings.HasPrefix(f.Outside, "/mnt/") {
			return fmt.Errorf("the folder %q has to be below /mnt", f.Outside)
		}
		if err := banned(f.Outside); err != nil {
			return err
		}
		if !goodTag.MatchString(f.Tag) {
			return errors.New("a folder needs a short name, by which the machine finds it")
		}
		if err := once("tag ", f.Tag); err != nil {
			return err
		}
	}
	for _, p := range m.PCI {
		if !goodPCI.MatchString(p) {
			return fmt.Errorf("%s isn't the address of a device", p)
		}
		if err := once("", p); err != nil {
			return err
		}
	}
	for _, u := range m.USB {
		if !goodUSB.MatchString(u) {
			return fmt.Errorf("%s isn't a USB device", u)
		}
		if err := once("", u); err != nil {
			return err
		}
	}
	for _, u := range m.USBMust {
		if !slices.Contains(m.USB, u) {
			return fmt.Errorf("the machine doesn't get %s", u)
		}
	}
	for p, f := range m.ROMs {
		if !slices.Contains(m.PCI, p) {
			return fmt.Errorf("the machine doesn't get %s", p)
		}
		if !clean(f) || !strings.HasPrefix(f, "/mnt/") || strings.ContainsAny(f, "\x00\n") {
			return fmt.Errorf("the file %q has to be below /mnt", f)
		}
		if err := banned(f); err != nil {
			return err
		}
	}
	for _, l := range m.Own {
		if l == "" || len(l) > 2000 || strings.ContainsAny(l, "\x00\n") {
			return errors.New("each line for QEMU is one word or value")
		}
	}
	return nil
}

var models = []string{"virtio", "virtio-net", "e1000e", "e1000", "rtl8139", "vmxnet3"}

// threads reads a list such as "0-3,8".
func threads(s string) (out []int, err error) {
	if s == "" {
		return nil, nil
	}
	for _, p := range strings.Split(s, ",") {
		a, b, two := strings.Cut(strings.TrimSpace(p), "-")
		x, err := strconv.Atoi(a)
		y := x
		if err == nil && two {
			y, err = strconv.Atoi(b)
		}
		if err != nil || x < 0 || y < x || y > 4095 {
			return nil, fmt.Errorf("%q isn't a list of threads, such as 4-7,12", s)
		}
		for ; x <= y; x++ {
			if !slices.Contains(out, x) {
				out = append(out, x)
			}
		}
	}
	return out, nil
}

func list(ts []int) string {
	var out []string
	for i := 0; i < len(ts); {
		j := i
		for j+1 < len(ts) && ts[j+1] == ts[j]+1 {
			j++
		}
		if i == j {
			out = append(out, strconv.Itoa(ts[i]))
		} else {
			out = append(out, fmt.Sprintf("%d-%d", ts[i], ts[j]))
		}
		i = j + 1
	}
	return strings.Join(out, ",")
}

var units = map[string]int64{"b": 1, "bytes": 1, "KB": 1000, "k": 1024, "KiB": 1024, "": 1024, "MB": 1000000, "M": 1 << 20, "MiB": 1 << 20, "GB": 1000000000, "G": gib, "GiB": gib, "T": 1 << 40, "TiB": 1 << 40}

func megabytes(n *node) int {
	v, _ := strconv.ParseInt(n.val(), 10, 64)
	return int(v * units[n.get("unit")] >> 20)
}

func pciOf(a *node) string {
	x := func(name string) uint64 { v, _ := strconv.ParseUint(a.get(name), 0, 32); return v }
	return fmt.Sprintf("%04x:%02x:%02x.%x", x("domain"), x("bus"), x("slot"), x("function"))
}

func usbOf(s *node) string {
	return strings.TrimPrefix(s.find("vendor").get("id"), "0x") + ":" + strings.TrimPrefix(s.find("product").get("id"), "0x")
}

func ourDisk(d *node) bool { k := d.get("device"); return k == "" || k == "disk" || k == "cdrom" }

func linkOf(i *node) string {
	s := i.find("source")
	switch i.get("type") {
	case "bridge":
		return s.get("bridge")
	case "direct":
		return "direct:" + s.get("dev")
	case "network":
		if s.get("network") == "default" {
			return nat
		}
	}
	return ""
}

func ours(h *node) bool {
	return h.get("mode") == "subsystem" && (h.get("type") == "pci" || h.get("type") == "usb" && h.find("source/vendor") != nil)
}

// Read takes a machine out of libvirt's description.
func Read(text string) (Machine, error) {
	n, err := parse(text)
	if err != nil {
		return Machine{}, err
	}
	return read(n)
}

func read(n *node) (Machine, error) {
	m := Machine{Disks: []Disk{}, Links: []Link{}, Folders: []Folder{}, PCI: []string{}, USB: []string{}}
	if n.name != "domain" {
		return m, errors.New("this isn't the description of a virtual machine")
	}
	num := func(s string) int { v, _ := strconv.Atoi(s); return v }
	m.Name, m.ID, m.Comment = n.find("name").val(), n.find("uuid").val(), n.find("description").val()
	if x := n.find("metadata/" + meta); x != nil {
		m.OS, m.Start, m.Order, m.Wait = x.get("os"), x.get("start") == "yes", num(x.get("order")), num(x.get("wait"))
		m.System, m.Web, m.End = x.get("system"), x.get("web"), x.get("end")
	}
	if m.OS == "" { // Unraid notes a kind too
		k := strings.ToLower(n.find("metadata/vmtemplate").get("os"))
		switch {
		case strings.HasPrefix(k, "win"):
			m.OS = "windows"
		case k == "" || k == "other":
			m.OS = "other"
		default:
			m.OS = "linux"
		}
	}
	m.Memory = megabytes(n.find("memory"))
	if c := n.find("currentMemory"); c != nil {
		if l := megabytes(c); l > 0 && l < m.Memory {
			m.Least = l
		}
	}
	m.Threads = num(n.find("cpu/topology").get("threads"))
	m.CPUs = max(1, num(n.find("vcpu").val()))
	var pins []int
	for _, p := range n.find("cputune").all("vcpupin") {
		t, err := threads(p.get("cpuset"))
		if err == nil {
			pins = append(pins, t...)
		}
	}
	slices.Sort(pins)
	m.Pinned = list(slices.Compact(pins))
	m.Emulated = !strings.HasPrefix(n.find("cpu").get("mode"), "host-")
	if m.Emulated {
		m.Model = n.find("cpu/model").val()
	}
	o := n.find("os")
	m.Chipset = o.find("type").get("machine")
	m.Firmware = "bios"
	if l := o.find("loader"); o.get("firmware") == "efi" || l.get("type") == "pflash" {
		m.Firmware = "uefi"
		if l.get("secure") == "yes" {
			m.Firmware = "secure"
		}
	}
	dev := n.find("devices")
	m.TPM = dev.find("tpm") != nil
	boots := 0
	for _, d := range dev.all("disk") {
		if !ourDisk(d) {
			continue
		}
		s := d.find("source")
		x := Disk{File: cmp.Or(s.get("file"), s.get("dev")), Kind: "disk", Bus: d.find("target").get("bus"), Target: d.find("target").get("dev"), Format: cmp.Or(d.find("driver").get("type"), "raw"), Boot: num(d.find("boot").get("order")), Serial: d.find("serial").val(), Cache: d.find("driver").get("cache"), Trim: d.find("driver").get("discard") == "unmap", SSD: d.find("target").get("rotation_rate") == "1"}
		if d.get("device") == "cdrom" {
			x.Kind = "disc"
		}
		boots += x.Boot
		m.Disks = append(m.Disks, x)
	}
	if boots == 0 { // the older way says only which kinds are tried
		for i, b := range o.all("boot") {
			for j := range m.Disks {
				if k := b.get("dev"); m.Disks[j].Boot == 0 && (k == "hd" && m.Disks[j].Kind == "disk" || k == "cdrom" && m.Disks[j].Kind == "disc") {
					m.Disks[j].Boot = i + 1
					break
				}
			}
		}
	}
	for _, i := range dev.all("interface") {
		if to := linkOf(i); to != "" {
			mo := cmp.Or(i.find("model").get("type"), "rtl8139")
			if strings.HasPrefix(mo, "virtio-") && mo != "virtio-net" {
				mo = "virtio"
			}
			m.Links = append(m.Links, Link{MAC: strings.ToLower(i.find("mac").get("address")), To: to, Model: mo, Boot: num(i.find("boot").get("order"))})
		}
	}
	for _, f := range dev.all("filesystem") {
		if d := f.find("source").get("dir"); d != "" {
			m.Folders = append(m.Folders, Folder{d, f.find("target").get("dir"), f.find("driver").get("type") == "virtiofs"})
		}
	}
	v := dev.find("video/model")
	m.Screen, m.Video = "none", cmp.Or(v.get("type"), "none")
	if m.Video == "virtio" && v.find("acceleration").get("accel3d") == "yes" {
		m.Video = "virtio3d"
	}
	if r := v.find("resolution"); r != nil {
		m.Size = r.get("x") + "x" + r.get("y")
	}
	for _, g := range dev.all("graphics") {
		if g.get("type") == "vnc" {
			m.Screen, m.Keys = "vnc", g.get("keymap")
		}
	}
	m.Paste = slices.ContainsFunc(dev.all("channel"), pastes)
	for _, a := range n.find("qemu:commandline").all("qemu:arg") {
		m.Own = append(m.Own, a.get("value"))
	}
	m.Sound = dev.find("sound") != nil
	for _, h := range dev.all("hostdev") {
		if ours(h) && h.get("type") == "pci" {
			p := pciOf(h.find("source/address"))
			if m.PCI = append(m.PCI, p); h.find("rom").get("file") != "" {
				if m.ROMs == nil {
					m.ROMs = map[string]string{}
				}
				m.ROMs[p] = h.find("rom").get("file")
			}
		} else if ours(h) {
			u := usbOf(h.find("source"))
			if m.USB = append(m.USB, u); slices.Contains([]string{"", "mandatory"}, h.find("source").get("startupPolicy")) {
				m.USBMust = append(m.USBMust, u)
			}
		}
	}
	return m, nil
}

// pastes says whether this is the way for copy and paste.
func pastes(c *node) bool { return c.name == "channel" && c.get("type") == "qemu-vdagent" }

const letters = "abcdefghijklmnopqrstuvwxyz"

// free finds a name for a new disk.
func free(used map[string]bool, bus string) string {
	p := map[string]string{"virtio": "vd", "ide": "hd"}[bus]
	if p == "" {
		p = "sd"
	}
	for i := 0; ; i++ {
		n := p
		if i >= 26 {
			n += string(letters[i/26-1])
		}
		if n += string(letters[i%26]); !used[n] {
			used[n] = true
			return n
		}
	}
}

func newMAC() string {
	b := make([]byte, 3)
	rand.Read(b)
	return net.HardwareAddr{0x52, 0x54, 0x00, b[0], b[1], b[2]}.String()
}

func newID() string {
	b := make([]byte, 16)
	rand.Read(b)
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// write brings a description in line with m. It changes only what differs from what the
// description says now. n may be empty, for a new machine.
func write(n *node, m Machine, home string) (*node, error) {
	if n == nil {
		n = blank(m)
	}
	was, err := read(n)
	if err != nil {
		return nil, err
	}
	if m.Name != was.Name {
		n.need("name").say(m.Name)
	}
	if m.ID != "" && m.ID != was.ID {
		return nil, errors.New("a machine's own number can't be changed")
	}
	if m.Comment == "" {
		n.without("description")
	} else {
		n.need("description").say(m.Comment)
	}
	yes := map[bool]string{true: "yes", false: "no"}
	x := n.need("metadata/" + meta)
	x.set("xmlns:arknas", metaURI).set("os", m.OS).set("start", yes[m.Start]).set("order", strconv.Itoa(m.Order)).set("wait", strconv.Itoa(m.Wait)).set("system", m.System).set("web", m.Web).set("end", m.End)
	if m.Least == m.Memory {
		m.Least = 0
	}
	if m.Memory != was.Memory || m.Least != was.Least {
		n.need("memory").set("unit", "MiB").say(strconv.Itoa(m.Memory))
		n.need("currentMemory").set("unit", "MiB").say(strconv.Itoa(cmp.Or(m.Least, m.Memory)))
	}
	processors(n, was, m)
	if m.Chipset != was.Chipset {
		if strings.Contains(m.Chipset, "q35") != strings.Contains(was.Chipset, "q35") && n.find("devices/controller") != nil {
			return nil, errors.New("a machine can't change between the two kinds of hardware (i440fx and q35), because its system would look for its disks in other places. Make a new one with the same disks instead")
		}
		n.need("os/type").set("machine", m.Chipset)
	}
	if m.Firmware != was.Firmware {
		if was.Firmware == "bios" || m.Firmware == "bios" || was.ID == "" {
			firmware(n, m, home)
		} else if m.Firmware == "secure" || was.Firmware == "secure" {
			firmware(n, m, home)
		}
	}
	dev := n.need("devices")
	if m.TPM != was.TPM {
		if dev.without("tpm"); m.TPM {
			dev.add(el("tpm", "model", "tpm-crb")).add(el("backend", "type", "emulator", "version", "2.0"))
		}
	}
	order(n, dev, was, m, disks(n, dev, was, m), links(dev, was, m))
	folders(n, dev, was, m)
	if m.Screen != was.Screen {
		dev.drop(func(k *node) bool { return k.name == "graphics" })
		if m.Screen == "vnc" {
			dev.add(el("graphics", "type", "vnc")).add(el("listen", "type", "socket"))
		}
	}
	for _, g := range dev.all("graphics") {
		if g.get("type") == "vnc" && m.Keys != was.Keys {
			g.set("keymap", m.Keys)
		}
	}
	if m.Video != was.Video {
		dev.without("video")
		v := dev.add(el("video")).add(el("model", "type", strings.TrimSuffix(m.Video, "3d")))
		if m.Video == "virtio3d" {
			v.add(el("acceleration", "accel3d", "yes"))
		}
		was.Size = ""
	}
	// The server draws three dimensions itself, for which no monitor is needed.
	dev.drop(func(k *node) bool {
		return k.name == "graphics" && k.get("type") == "egl-headless" && m.Video != was.Video
	})
	if m.Video == "virtio3d" && !slices.ContainsFunc(dev.all("graphics"), func(g *node) bool { return g.get("type") == "egl-headless" }) {
		dev.add(el("graphics", "type", "egl-headless"))
	}
	if v := dev.find("video/model"); v != nil && m.Size != was.Size {
		if v.without("resolution"); m.Size != "" && m.Video != "none" {
			x, y, _ := strings.Cut(m.Size, "x")
			v.add(el("resolution", "x", x, "y", y))
		}
	}
	if m.Paste != was.Paste {
		if dev.drop(pastes); m.Paste {
			c := dev.add(el("channel", "type", "qemu-vdagent"))
			c.need("source").add(el("clipboard", "copypaste", "yes"))
			c.add(el("target", "type", "virtio", "name", "com.redhat.spice.0"))
		}
	}
	if m.Own != nil && !slices.Equal(m.Own, was.Own) { // they stay if nobody says anything about them
		c := n.find("qemu:commandline")
		if c == nil && len(m.Own) > 0 {
			c = n.need("qemu:commandline")
		}
		if c != nil {
			if c.without("qemu:arg"); len(c.kids) == 0 && len(m.Own) == 0 {
				n.without("qemu:commandline")
			}
			for _, l := range m.Own {
				c.add(el("qemu:arg", "value", l))
			}
			n.set("xmlns:qemu", "http://libvirt.org/schemas/domain/qemu/1.0")
		}
	}
	if m.Sound != was.Sound {
		if dev.without("sound", "audio"); m.Sound {
			dev.add(el("sound", "model", "ich9"))
			dev.add(el("audio", "id", "1", "type", "none"))
		}
	}
	hostdevs(dev, was, m)
	return n, nil
}

// blank is what every new machine has.
func blank(m Machine) *node {
	n := el("domain", "type", "kvm")
	n.need("name").say(m.Name)
	n.need("uuid").say(newID())
	n.need("os/type").set("arch", "x86_64").set("machine", m.Chipset).say("hvm")
	f := n.need("features")
	f.add(el("acpi"))
	f.add(el("apic"))
	n.need("cpu").set("mode", "host-passthrough").set("check", "none").set("migratable", "on")
	c := el("clock", "offset", "utc")
	usb, hyper := nature(m.System)
	if m.OS == "windows" {
		c.set("offset", "localtime")
	}
	if m.OS == "windows" && hyper {
		h := f.add(el("hyperv", "mode", "custom"))
		for _, s := range []string{"relaxed", "vapic", "vpindex", "synic", "stimer"} {
			h.add(el(s, "state", "on"))
		}
		h.add(el("spinlocks", "state", "on", "retries", "8191"))
		c.add(el("timer", "name", "hypervclock", "present", "yes"))
	}
	c.add(el("timer", "name", "rtc", "tickpolicy", "catchup"))
	c.add(el("timer", "name", "pit", "tickpolicy", "delay"))
	c.add(el("timer", "name", "hpet", "present", "no"))
	n.add(c)
	n.need("on_poweroff").say("destroy")
	n.need("on_reboot").say("restart")
	n.need("on_crash").say("restart")
	d := n.need("devices")
	d.add(el("controller", "type", "usb", "index", "0", "model", usb))
	if usb == "ich9-ehci1" { // it only knows fast devices, and these three the others
		for i, p := range []string{"0", "2", "4"} {
			d.add(el("controller", "type", "usb", "index", "0", "model", "ich9-uhci"+strconv.Itoa(i+1))).add(el("master", "startport", p))
		}
	}
	d.add(el("input", "type", "tablet", "bus", "usb"))
	ch := d.add(el("channel", "type", "unix"))
	ch.add(el("target", "type", "virtio", "name", "org.qemu.guest_agent.0"))
	d.add(el("serial", "type", "pty"))
	// What the system in it doesn't use goes back to the server by itself.
	d.add(el("memballoon", "model", "virtio", "freePageReporting", "on")).add(el("stats", "period", "10"))
	if m.OS != "windows" {
		d.add(el("rng", "model", "virtio")).add(el("backend", "model", "random").say("/dev/urandom"))
	}
	return n
}

func processors(n *node, was, m Machine) {
	if m.CPUs != was.CPUs || n.find("vcpu") == nil {
		v := n.need("vcpu")
		v.set("placement", "static").set("current", "").say(strconv.Itoa(m.CPUs))
		n.without("vcpus")
	}
	if m.Pinned != was.Pinned || m.Pinned != "" && m.CPUs != was.CPUs {
		t := n.need("cputune")
		t.without("vcpupin", "emulatorpin")
		if ts, _ := threads(m.Pinned); len(ts) > 0 {
			for i := range m.CPUs {
				t.add(el("vcpupin", "vcpu", strconv.Itoa(i), "cpuset", strconv.Itoa(ts[i%len(ts)])))
			}
			t.add(el("emulatorpin", "cpuset", m.Pinned))
		}
		if len(t.kids) == 0 {
			n.without("cputune")
		}
	}
	c := n.need("cpu")
	if m.Emulated && m.Model == "" {
		m.Model = "qemu64"
	}
	if m.Emulated != was.Emulated || m.Emulated && m.Model != was.Model {
		c.without("cache", "model", "feature")
		if m.Emulated {
			c.set("mode", "custom").set("match", "exact").set("check", "none").set("migratable", "")
			c.add(el("model", "fallback", "forbid").say(m.Model))
		} else {
			c.set("mode", "host-passthrough").set("match", "").set("check", "none").set("migratable", "on")
		}
	}
	if m.CPUs != was.CPUs || m.Threads > 0 && m.Threads != was.Threads || c.find("topology") == nil {
		threads := cmp.Or(m.Threads, was.Threads, 1)
		if m.CPUs%threads != 0 {
			threads = 1
		}
		c.without("topology", "numa")
		c.add(el("topology", "sockets", "1", "dies", "1", "cores", strconv.Itoa(m.CPUs/threads), "threads", strconv.Itoa(threads)))
		// An AMD processor only shows threads to a machine if it says so.
		c.drop(func(k *node) bool { return k.name == "feature" && k.get("name") == "topoext" })
		if threads > 1 && !m.Emulated {
			c.add(el("feature", "policy", "optional", "name", "topoext"))
		}
	}
}

// Images of the firmware, as Debian names them.
const (
	code       = "/usr/share/OVMF/OVMF_CODE_4M.fd"
	vars       = "/usr/share/OVMF/OVMF_VARS_4M.fd"
	codeSecure = "/usr/share/OVMF/OVMF_CODE_4M.ms.fd"
	varsSecure = "/usr/share/OVMF/OVMF_VARS_4M.ms.fd"
)

// firmware sets it up anew. Its own settings begin empty, in a file on the pool.
func firmware(n *node, m Machine, home string) {
	o := n.need("os")
	o.set("firmware", "")
	o.without("loader", "nvram", "firmware")
	f := n.need("features")
	f.without("smm")
	if m.Firmware == "bios" {
		return
	}
	id := n.find("uuid").val()
	c, v, name := code, vars, "_VARS.fd"
	l := el("loader", "readonly", "yes", "type", "pflash")
	if m.Firmware == "secure" {
		c, v, name = codeSecure, varsSecure, "_VARS.secure.fd"
		l.set("secure", "yes")
		f.add(el("smm", "state", "on"))
	}
	o.add(l.say(c))
	o.add(el("nvram", "template", v).say(home + "/nvram/" + id + name))
}

// disks returns the elements in the order of m.Disks, and links those of m.Links.
func disks(n, dev *node, was, m Machine) (out []*node) {
	used := map[string]bool{}
	for _, d := range m.Disks {
		used[d.Target] = true
	}
	for _, d := range dev.all("disk") {
		if !ourDisk(d) {
			used[d.find("target").get("dev")] = true
		}
	}
	keep := func(t string) (Disk, bool) {
		i := slices.IndexFunc(m.Disks, func(d Disk) bool { return d.Target == t })
		if i < 0 {
			return Disk{}, false
		}
		return m.Disks[i], true
	}
	dev.drop(func(k *node) bool {
		_, in := keep(k.find("target").get("dev"))
		return k.name == "disk" && ourDisk(k) && !in
	})
	before := func(t string) (Disk, *node) {
		i := slices.IndexFunc(was.Disks, func(d Disk) bool { return t != "" && d.Target == t })
		if i < 0 {
			return Disk{}, nil
		}
		for _, d := range dev.all("disk") {
			if d.find("target").get("dev") == t {
				return was.Disks[i], d
			}
		}
		return Disk{}, nil
	}
	for _, d := range m.Disks {
		old, k := before(d.Target)
		if k == nil {
			k = dev.add(el("disk"))
			k.add(el("driver", "name", "qemu", "type", d.Format))
			if d.Kind == "disk" && d.Cache == "" {
				d.Cache = "none"
			}
		}
		d.New = 0
		if d.Kind != old.Kind {
			k.set("device", map[string]string{"disk": "disk", "disc": "cdrom"}[d.Kind])
			if k.without("readonly"); d.Kind == "disc" {
				k.add(el("readonly"))
			}
		}
		if d.File != old.File {
			k.without("source", "backingStore")
			if strings.HasPrefix(d.File, "/dev/") {
				k.set("type", "block").add(el("source", "dev", d.File))
			} else if k.set("type", "file"); d.File != "" {
				k.add(el("source", "file", d.File))
			}
		} else if d.File == "" {
			k.set("type", "file")
		}
		if d.Format != old.Format {
			k.need("driver").set("type", d.Format)
		}
		if d.Cache != "" && d.Cache != old.Cache { // otherwise it stays as it is
			k.need("driver").set("cache", d.Cache)
		}
		if d.Trim != old.Trim {
			k.need("driver").set("discard", map[bool]string{true: "unmap", false: ""}[d.Trim])
		}
		if d.Bus != old.Bus {
			k.without("address", "target")
			t := d.Target
			if p := free(map[string]bool{}, d.Bus)[:2]; t == "" || !strings.HasPrefix(t, p) { // its name tells its kind
				t = free(used, d.Bus)
			}
			k.add(el("target", "dev", t, "bus", d.Bus))
			if d.Bus == "scsi" && !slices.ContainsFunc(dev.all("controller"), func(c *node) bool { return c.get("type") == "scsi" }) {
				dev.add(el("controller", "type", "scsi", "model", "virtio-scsi"))
			}
		}
		if ssd := d.SSD && d.Kind == "disk" && slices.Contains([]string{"sata", "scsi", "ide"}, d.Bus); ssd != (k.find("target").get("rotation_rate") == "1") {
			k.find("target").set("rotation_rate", map[bool]string{true: "1", false: ""}[ssd])
		}
		if d.Serial != old.Serial {
			if k.without("serial"); d.Serial != "" {
				k.add(el("serial").say(d.Serial))
			}
		}
		out = append(out, k)
	}
	return out
}

// order says where the machine looks for its system, if that has changed.
func order(n, dev *node, was, m Machine, disks, links []*node) {
	old := map[string]int{}
	for _, d := range was.Disks {
		old[d.Target] = d.Boot
	}
	for _, l := range was.Links {
		old[l.MAC] = l.Boot
	}
	if !slices.ContainsFunc(m.Disks, func(d Disk) bool { return d.Boot != old[d.Target] }) && !slices.ContainsFunc(m.Links, func(l Link) bool { return l.Boot != old[l.MAC] }) {
		return
	}
	n.need("os").without("boot") // both ways at once aren't possible, and each number only once
	taken, mine := map[string]bool{}, map[*node]bool{}
	put := func(k *node, boot int) {
		mine[k] = true
		if k.without("boot"); boot > 0 {
			k.add(el("boot", "order", strconv.Itoa(boot)))
			taken[strconv.Itoa(boot)] = true
		}
	}
	for i, k := range disks {
		put(k, m.Disks[i].Boot)
	}
	for i, k := range links {
		put(k, m.Links[i].Boot)
	}
	for _, name := range []string{"disk", "interface", "hostdev", "redirdev"} {
		for _, k := range dev.all(name) {
			if b := k.find("boot"); b != nil && !mine[k] && taken[b.get("order")] {
				k.without("boot")
			}
		}
	}
}

func links(dev *node, was, m Machine) (out []*node) {
	dev.drop(func(k *node) bool {
		mac := strings.ToLower(k.find("mac").get("address"))
		return k.name == "interface" && linkOf(k) != "" && !slices.ContainsFunc(m.Links, func(l Link) bool { return l.MAC == mac && mac != "" })
	})
	for _, l := range m.Links {
		i := slices.IndexFunc(was.Links, func(o Link) bool { return l.MAC != "" && o.MAC == l.MAC })
		var old Link
		var k *node
		if i >= 0 {
			old = was.Links[i]
			for _, x := range dev.all("interface") {
				if strings.EqualFold(x.find("mac").get("address"), l.MAC) {
					k = x
				}
			}
		} else {
			k = dev.add(el("interface"))
			k.add(el("mac", "address", cmp.Or(l.MAC, newMAC())))
		}
		if l.To != old.To {
			k.without("source", "virtualport")
			if d, ok := strings.CutPrefix(l.To, "direct:"); ok {
				k.set("type", "direct").add(el("source", "dev", d, "mode", "bridge"))
			} else {
				k.set("type", "bridge").add(el("source", "bridge", l.To))
			}
		}
		if l.Model != old.Model {
			k.need("model").set("type", l.Model)
		}
		out = append(out, k)
	}
	return out
}

func folders(n, dev *node, was, m Machine) {
	if slices.Equal(was.Folders, m.Folders) {
		return
	}
	dev.drop(func(k *node) bool {
		return k.name == "filesystem" && !slices.Contains(m.Folders, Folder{k.find("source").get("dir"), k.find("target").get("dir"), k.find("driver").get("type") == "virtiofs"})
	})
	for _, f := range m.Folders {
		if slices.Contains(was.Folders, f) {
			continue
		}
		k := dev.add(el("filesystem", "type", "mount", "accessmode", "passthrough"))
		if f.Fast {
			k.add(el("driver", "type", "virtiofs"))
			b := n.need("memoryBacking") // which the helper program sees too
			b.need("source").set("type", "memfd")
			b.need("access").set("mode", "shared")
		} else {
			k.set("accessmode", "mapped")
		}
		k.add(el("source", "dir", f.Outside))
		k.add(el("target", "dir", f.Tag))
	}
}

func hostdevs(dev *node, was, m Machine) {
	dev.drop(func(k *node) bool {
		if k.name != "hostdev" || !ours(k) {
			return false
		}
		if k.get("type") == "pci" {
			return !slices.Contains(m.PCI, pciOf(k.find("source/address")))
		}
		return !slices.Contains(m.USB, usbOf(k.find("source")))
	})
	for _, p := range m.PCI {
		if slices.Contains(was.PCI, p) {
			continue
		}
		k := dev.add(el("hostdev", "mode", "subsystem", "type", "pci", "managed", "yes"))
		k.need("source").add(el("address", "domain", "0x"+p[:4], "bus", "0x"+p[5:7], "slot", "0x"+p[8:10], "function", "0x"+p[11:]))
	}
	for _, u := range m.USB {
		if !slices.Contains(was.USB, u) {
			dev.add(usbNode(u))
		}
	}
	for _, k := range dev.all("hostdev") {
		if !ours(k) {
			continue
		}
		if k.get("type") == "usb" {
			u := usbOf(k.find("source"))
			if must := slices.Contains(m.USBMust, u); must != slices.Contains(was.USBMust, u) {
				k.find("source").set("startupPolicy", map[bool]string{true: "mandatory", false: "optional"}[must])
			}
		} else if p := pciOf(k.find("source/address")); m.ROMs[p] != was.ROMs[p] {
			if k.without("rom"); m.ROMs[p] != "" {
				k.add(el("rom", "file", m.ROMs[p]))
			}
		}
	}
}

// usbNode describes a device at USB. The machine starts without it too.
func usbNode(u string) *node {
	k := el("hostdev", "mode", "subsystem", "type", "usb", "managed", "no")
	s := k.need("source").set("startupPolicy", "optional")
	s.add(el("vendor", "id", "0x"+u[:4]))
	s.add(el("product", "id", "0x"+u[5:]))
	return k
}

// Uses are the files and folders below /mnt without which the machine can't run.
func uses(n *node) (out []string) {
	add := func(p string) {
		if strings.HasPrefix(p, "/mnt/") && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	dev := n.find("devices")
	for _, d := range dev.all("disk") {
		add(d.find("source").get("file"))
	}
	for _, f := range dev.all("filesystem") {
		add(f.find("source").get("dir"))
	}
	add(n.find("os/nvram").val())
	for _, h := range dev.all("hostdev") {
		add(h.find("rom").get("file"))
	}
	return out
}

// plain replaces what our QEMU is built without, because it would add much to the system in
// memory: SPICE, and the qxl card that was made for it. The machine gets a VNC screen and a
// usual VGA card, which every system can use without a driver.
func plain(n *node) {
	dev := n.find("devices")
	if dev == nil {
		return
	}
	// A machine from Unraid names its program, which starts ours. There, everybody in the
	// network can also use its screen.
	if dev.find("emulator").val() == "/usr/local/sbin/qemu" {
		dev.without("emulator")
		for _, g := range dev.all("graphics") {
			if g.get("type") == "vnc" { // how programs reach it is chosen here, see Outside
				g.without("listen")
				for _, k := range []string{"listen", "port", "autoport", "websocket", "passwd", "passwdValidTo"} {
					g.set(k, "")
				}
				g.add(el("listen", "type", "socket"))
			}
		}
	}
	dev.drop(func(k *node) bool {
		return k.get("type") == "spicevmc" && slices.Contains([]string{"channel", "redirdev", "smartcard"}, k.name) || k.name == "audio" && k.get("type") == "spice"
	})
	vnc := slices.ContainsFunc(dev.all("graphics"), func(g *node) bool { return g.get("type") == "vnc" })
	dev.drop(func(k *node) bool { return k.name == "graphics" && k.get("type") == "spice" && vnc })
	for _, g := range dev.all("graphics") {
		if g.get("type") == "spice" {
			*g = *el("graphics", "type", "vnc", "port", "-1", "autoport", "yes")
		}
	}
	for _, v := range dev.all("video") {
		if c := v.find("model"); c != nil && c.get("type") == "qxl" {
			*c = *el("model", "type", "vga")
		}
	}
}
