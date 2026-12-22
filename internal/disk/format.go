package disk

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// Unready lists SCSI drives that Linux gives no size. Most often their sectors are 520 or 528
// bytes, as in the disk shelves of some storage systems, and Linux reads only 512 or 4096.
// Scan leaves them out, because nothing can be read from them; they can be formatted anew.
// Empty card readers also have no size: they are USB, or removable, and aren't listed.
func Unready(sys string) []*Disk {
	ents, _ := os.ReadDir(filepath.Join(sys, "block"))
	var out []*Disk
	for _, e := range ents {
		n := e.Name()
		if !strings.HasPrefix(n, "sd") {
			continue
		}
		dir := filepath.Join(sys, "block", n)
		get := func(p string) string {
			b, _ := os.ReadFile(filepath.Join(dir, p))
			return strings.TrimSpace(strings.Trim(string(b), "\x00"))
		}
		link, _ := filepath.EvalSymlinks(dir)
		if get("size") != "0" || get("removable") == "1" || get("device/type") != "0" || transport(n, link) == "usb" {
			continue
		}
		d := &Disk{Name: n, Path: "/dev/" + n, Model: get("device/model"), Serial: get("device/serial"), Transport: transport(n, link)}
		if d.Serial == "" {
			b, _ := os.ReadFile(filepath.Join(dir, "device/vpd_pg80"))
			d.Serial = pageString(b)
		}
		d.WWN = cleanWWN(first(get("device/wwid"), get("wwid")))
		out = append(out, d)
	}
	return out
}

// Format is how a SCSI drive is formatted, as sg_readcap --long says.
type Format struct {
	Block      int64 // bytes in a sector
	Blocks     int64
	Protection int // the type of protection information, 0 for none
}

var (
	blockLen = regexp.MustCompile(`Logical block length=(\d+) bytes`)
	blockNum = regexp.MustCompile(`Number of logical blocks=(\d+)`)
	protType = regexp.MustCompile(`prot_en=(\d), p_type=(\d)`)
)

// ReadFormat reads what sg_readcap --long writes.
func ReadFormat(out string) (Format, error) {
	var f Format
	m := blockLen.FindStringSubmatch(out)
	if m == nil {
		return f, fmt.Errorf("the drive doesn't say its sector size")
	}
	f.Block, _ = strconv.ParseInt(m[1], 10, 64)
	if m := blockNum.FindStringSubmatch(out); m != nil {
		f.Blocks, _ = strconv.ParseInt(m[1], 10, 64)
	}
	if m := protType.FindStringSubmatch(out); m != nil && m[1] == "1" {
		t, _ := strconv.Atoi(m[2])
		f.Protection = t + 1 // p_type 0 is type 1
	}
	return f, nil
}

// Target is the sector size it's formatted to: 4096 for drives of large sectors, else 512.
func (f Format) Target() int64 {
	if f.Block >= 4096 {
		return 4096
	}
	return 512
}

// Bytes is about how much it holds once it's formatted anew.
func (f Format) Bytes() int64 { return f.Blocks * f.Target() }

// Why says why Linux can't use it as it is.
func (f Format) Why() string {
	switch {
	case f.Block != 512 && f.Block != 4096:
		return fmt.Sprintf("its sectors are %d bytes, as in the disk shelves of some storage systems. Formatted anew to %d bytes it can be used", f.Block, f.Target())
	case f.Protection > 1:
		return fmt.Sprintf("it's formatted with protection information of type %d, which Linux can't use. Formatted anew without it, it can be used", f.Protection)
	}
	return "Linux can't read its size. Formatting it anew may help"
}

var progress = regexp.MustCompile(`Progress indication:\s*([0-9.]+)%`)

// ReadProgress reads what sg_requests --progress writes, or -1.
func ReadProgress(out string) float64 {
	if m := progress.FindStringSubmatch(out); m != nil {
		if p, err := strconv.ParseFloat(m[1], 64); err == nil {
			return p
		}
	}
	return -1
}
