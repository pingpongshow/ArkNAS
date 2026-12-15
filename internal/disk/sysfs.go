package disk

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Scan finds drives through Linux's /sys. It reads identity from the kernel
// rather than /dev/disk/by-id, because SAS drives often have no model or serial
// there, and because the bootable stick runs without udev.
func Scan(sys string) ([]*Disk, error) {
	ents, err := os.ReadDir(filepath.Join(sys, "block"))
	if err != nil {
		return nil, err
	}
	var out []*Disk
	for _, e := range ents {
		n := e.Name()
		if skip(n) {
			continue
		}
		dir := filepath.Join(sys, "block", n)
		get := func(p string) string {
			b, _ := os.ReadFile(filepath.Join(dir, p))
			return strings.TrimSpace(strings.Trim(string(b), "\x00"))
		}
		raw := func(p string) []byte { b, _ := os.ReadFile(filepath.Join(dir, p)); return b }
		num := func(p string) int64 { v, _ := strconv.ParseInt(get(p), 10, 64); return v }
		size := num("size") * 512              // always in 512-byte units
		if size == 0 || get("hidden") == "1" { // a second way to an NVMe drive, which nobody can open
			continue
		}
		d := &Disk{Name: n, Path: "/dev/" + n, Bytes: size, Sector: num("queue/logical_block_size"),
			Removable: get("removable") == "1", Model: get("device/model"), Serial: get("device/serial")}
		if d.Serial == "" {
			d.Serial = pageString(raw("device/vpd_pg80"))
		}
		if m, s := ataIdentity(raw("device/vpd_pg89")); m != "" {
			d.Model, d.Serial = m, s // the kernel shortens ATA model names to 16 characters
		}
		d.WWN = cleanWWN(first(get("device/wwid"), get("wwid")))
		link, _ := filepath.EvalSymlinks(dir)
		d.Transport = transport(n, link)
		if d.Serial == "" && d.Transport == "usb" {
			d.Serial = usbSerial(link)
		}
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// usbSerial finds the number of a USB device itself. Most sticks, and some
// enclosures, don't report one for the drive.
func usbSerial(link string) string {
	for p := link; len(p) > 1; p = filepath.Dir(p) {
		if _, err := os.Stat(filepath.Join(p, "idVendor")); err == nil {
			b, _ := os.ReadFile(filepath.Join(p, "serial"))
			return strings.TrimSpace(string(b))
		}
	}
	return ""
}

func skip(n string) bool {
	for _, p := range []string{"loop", "ram", "zram", "dm-", "md", "nmd", "sr", "fd", "nbd", "zd"} {
		if strings.HasPrefix(n, p) {
			return true
		}
	}
	return false
}

func first(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

func cleanWWN(s string) string {
	for _, p := range []string{"naa.", "0x", "eui."} {
		if strings.HasPrefix(s, p) {
			return strings.ToLower(s[len(p):])
		}
	}
	return ""
}

func transport(name, link string) string {
	switch {
	case strings.HasPrefix(name, "nvme"):
		return "nvme"
	case strings.Contains(link, "/usb"):
		return "usb"
	case strings.Contains(link, "/ata"):
		return "sata"
	case strings.Contains(link, "/end_device-"):
		return "sas"
	}
	return ""
}

// pageString reads the text in a SCSI "unit serial number" page.
func pageString(b []byte) string {
	if len(b) < 4 {
		return ""
	}
	n := int(b[2])<<8 | int(b[3])
	b = b[4:]
	if n < len(b) {
		b = b[:n]
	}
	return strings.TrimSpace(strings.Trim(string(b), "\x00"))
}

// ataIdentity reads model and serial from a SCSI "ATA information" page.
func ataIdentity(b []byte) (model, serial string) {
	if len(b) < 60+512 {
		return "", ""
	}
	id := b[60:]
	str := func(from, to int) string { // words, with the bytes of each word swapped
		o := make([]byte, 0, (to-from)*2)
		for w := from; w < to; w++ {
			o = append(o, id[w*2+1], id[w*2])
		}
		return strings.TrimSpace(strings.Trim(string(o), "\x00"))
	}
	return str(27, 47), str(10, 20)
}
