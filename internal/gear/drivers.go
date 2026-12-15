package gear

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"arrayinspect/internal/programs"
)

// Driver is a part of the kernel, with what it's for in this server.
type Driver struct {
	programs.Driver
	Sort   string   `json:"sort"`             // as for devices. "parts" if it runs none of them
	Runs   []string `json:"runs"`             // the names of the devices
	Needed string   `json:"needed,omitempty"` // why it can't be switched off
	Off    bool     `json:"off,omitempty"`    // it isn't loaded at the next start
	Set    bool     `json:"set,omitempty"`    // an option of it was changed
}

// Param is an option of a driver.
type Param struct {
	Name string `json:"name"`
	Says string `json:"description,omitempty"` // in the kernel's words
	Kind string `json:"kind,omitempty"`        // such as "int" or "bool"
	Now  string `json:"now,omitempty"`
}

// Without these the server may not start, or lose its storage.
var vital = regexp.MustCompile(`^(md_.*|nonraid.*|raid\d+|raid6_pq|xor|async_.*|xfs|btrfs|ext4|jbd2|zfs|spl|fuse|overlay|squashfs|loop|vfat|fat|msdos|nls_.*|isofs|dm_.*|usb_storage|uas|usbcore|usb_common|xhci_.*|ehci_.*|uhci_.*|ohci_.*|scsi_.*|sd_mod|sr_mod|libata|libahci|ahci|nvme|nvme_core|virtio.*|bridge|stp|llc|8021q|bonding|nf_.*|nft_.*|nfnetlink|ip_tables|ip6_tables|x_tables|iptable_.*|ip6table_.*|xt_.*|br_netfilter|veth|tun|tap|crc.*|libcrc32c|zstd.*|lz4.*|aes.*|crypto.*|cryptd|sha.*|ghash.*|blake.*|mbcache|efivarfs|autofs4|configfs|hid|usbhid|hid_generic|i8042|atkbd|wireguard)$`)

// Drivers puts drivers and devices together. ds are from Look, and usb from Tree.
func Drivers(all []programs.Driver, ds []Device, usb []USB) []Driver {
	out := make([]Driver, len(all))
	at := map[string]int{}
	for i, d := range all {
		out[i] = Driver{Driver: d, Sort: "parts", Runs: []string{}}
		at[d.Name] = i
	}
	add := func(i int, name, sort string) {
		if out[i].Sort == "parts" || out[i].Sort == "board" {
			out[i].Sort = sort
		}
		if name != "" && !slices.Contains(out[i].Runs, name) {
			out[i].Runs = append(out[i].Runs, name)
		}
	}
	for i, d := range all {
		for _, id := range d.Devices {
			if j := slices.IndexFunc(ds, func(x Device) bool { return x.ID == id }); j >= 0 {
				add(i, ds[j].Name, ds[j].Sort)
				if ds[j].Busy != "" && ds[j].Sort != "board" && out[i].Needed == "" && !strings.HasPrefix(ds[j].Busy, "it belongs to") && !strings.HasPrefix(ds[j].Busy, "the server can't give") {
					out[i].Needed = ds[j].Busy
				}
			} else if a, _, ok := strings.Cut(id, ":"); ok {
				for _, u := range usb {
					if u.At == a && !u.Hub {
						add(i, u.Name, "usb")
						if u.Busy != "" && out[i].Needed == "" {
							out[i].Needed = u.Busy
						}
					}
				}
			}
		}
		if out[i].Needed == "" && vital.MatchString(d.Name) {
			out[i].Needed = "storage, the network or the start of the server need it"
		}
	}
	// What a needed driver stands on is needed too. By are those above.
	for range out {
		again := false
		for i := range out {
			for _, b := range out[i].By {
				if j, ok := at[b]; ok && out[i].Needed == "" && out[j].Needed != "" {
					out[i].Needed, again = "the driver "+b+" needs it, and the server needs that", true
				}
			}
		}
		if !again {
			break
		}
	}
	return out
}

// Params reads what modinfo says about options, and their present values.
func Params(sys, name, info string) []Param {
	out := []Param{}
	i := -1
	for _, l := range strings.Split(info, "\n") {
		k, v, ok := strings.Cut(l, ":")
		v = strings.TrimSpace(v)
		if !ok || k != "parm" {
			if i >= 0 && strings.HasPrefix(l, "\t") || i >= 0 && !ok && l != "" {
				out[i].Says += " " + strings.TrimSpace(l) // a text of several lines
			} else {
				i = -1
			}
			continue
		}
		n, says, _ := strings.Cut(v, ":")
		p := Param{Name: n, Says: strings.TrimSpace(says)}
		if j := strings.LastIndex(p.Says, "("); j >= 0 && strings.HasSuffix(p.Says, ")") {
			if kind := p.Says[j+1 : len(p.Says)-1]; !strings.ContainsAny(kind, " ,;") || strings.HasPrefix(kind, "array of") {
				p.Kind, p.Says = kind, strings.TrimSpace(p.Says[:j])
			}
		}
		if b, err := os.ReadFile(filepath.Join(sys, "module", name, "parameters", n)); err == nil {
			p.Now = strings.TrimSpace(strings.ToValidUTF8(strings.ReplaceAll(string(b), "\x00", ""), "?"))
			if len(p.Now) > 200 {
				p.Now = p.Now[:200]
			}
		}
		out = append(out, p)
		i = len(out) - 1
	}
	return out
}

// ModInfo asks the kernel's tool about one driver.
func ModInfo(name string) string {
	b, _ := exec.Command("modinfo", "--", name).Output()
	return string(b)
}

// Old is a line in a file for modprobe, as Unraid has them.
type Old struct {
	Driver string `json:"driver"`
	Off    bool   `json:"off,omitempty"`
	Name   string `json:"name,omitempty"`
	Value  string `json:"value,omitempty"`
	Why    string `json:"why,omitempty"` // why it isn't taken over
	Done   bool   `json:"done,omitempty"`
}

// Modprobe reads such a file. Only what can be done here in the same way is offered.
func Modprobe(text string) []Old {
	var out []Old
	for _, l := range strings.Split(strings.ReplaceAll(text, "\\\n", " "), "\n") {
		l, _, _ = strings.Cut(l, "#")
		f := strings.Fields(l)
		if len(f) < 2 {
			continue
		}
		n := strings.ReplaceAll(f[1], "-", "_")
		switch {
		case f[0] == "blacklist":
			out = append(out, Old{Driver: n, Off: true})
		case f[0] == "install" && len(f) > 2 && (f[2] == "/bin/false" || f[2] == "/bin/true"):
			out = append(out, Old{Driver: n, Off: true})
		case f[0] == "options" && n == "vfio_pci":
			out = append(out, Old{Driver: n, Why: "devices are kept for machines on the page “System devices”"})
		case f[0] == "options":
			for _, o := range f[2:] {
				k, v, ok := strings.Cut(strings.ReplaceAll(o, `"`, ""), "=")
				if !ok {
					v = "1"
				}
				out = append(out, Old{Driver: n, Name: k, Value: v})
			}
		default:
			out = append(out, Old{Driver: n, Why: "“" + f[0] + "” isn't needed here"})
		}
	}
	for i, o := range out {
		if o.Off && vital.MatchString(o.Driver) {
			out[i].Why = "the server needs this driver"
		}
	}
	return out
}

// Vital says whether a driver must never be switched off, also if it isn't loaded now.
func Vital(name string) bool { return vital.MatchString(strings.ReplaceAll(name, "-", "_")) }

// Blames finds the driver that a line of the kernel is about. ats are the devices' addresses
// with their drivers.
func Blames(line string, names map[string]bool, ats map[string]string) string {
	for _, w := range strings.FieldsFunc(line, func(r rune) bool { return r == ' ' || r == '[' || r == ']' || r == ',' }) {
		w = strings.TrimRight(w, ":")
		if d := ats[w]; d != "" && pci.MatchString(w) {
			return d
		}
	}
	first, _, _ := strings.Cut(strings.TrimSpace(line), " ")
	first = strings.ReplaceAll(strings.TrimRight(first, ":"), "-", "_")
	if names[first] {
		return first
	}
	return ""
}
