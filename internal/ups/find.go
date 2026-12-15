package ups

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Found is something at USB that looks like a UPS.
type Found struct {
	Name   string `json:"name"`
	Driver string `json:"driver"`
}

var (
	ruleIDs    = regexp.MustCompile(`idVendor\}=="([0-9a-f]{4})", ATTR\{idProduct\}=="([0-9a-f]{4})"`)
	ruleDriver = regexp.MustCompile(` - ([a-z0-9_-]+)\s*$`)
)

// find compares what is at USB with the devices that NUT knows. It tells udev about them in a
// file, with the driver in the line before.
func find(rules, sys string) (out []Found) {
	out = []Found{}
	b, err := os.ReadFile(rules)
	if err != nil {
		return out
	}
	known, driver := map[string]string{}, ""
	for _, l := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(l, "#") {
			if m := ruleDriver.FindStringSubmatch(l); m != nil {
				driver = m[1]
			}
		} else if m := ruleIDs.FindStringSubmatch(l); m != nil {
			known[m[1]+":"+m[2]] = driver
		}
	}
	all, _ := filepath.Glob(filepath.Join(sys, "bus/usb/devices/*/idVendor"))
	for _, f := range all {
		text := func(n string) string {
			b, _ := os.ReadFile(filepath.Join(filepath.Dir(f), n))
			return strings.Join(strings.Fields(strings.ToValidUTF8(string(b), "")), " ")
		}
		d, ok := known[text("idVendor")+":"+text("idProduct")]
		if !ok {
			continue
		}
		name, maker := text("product"), text("manufacturer")
		if !strings.HasPrefix(strings.ToLower(name), strings.ToLower(maker)) {
			name = strings.TrimSpace(maker + " " + name)
		}
		out = append(out, Found{name, d})
	}
	return out
}

var port = regexp.MustCompile(`^(\d+): uart:(\S+)`)

// lines lists the serial ports where something can be connected. The kernel also has names
// for ports that this computer doesn't have.
func lines(serial, dev string) (out []Line) {
	b, _ := os.ReadFile(serial)
	for l := range strings.Lines(string(b)) {
		if m := port.FindStringSubmatch(l); m != nil && m[2] != "unknown" {
			out = append(out, Line{Device: "ttyS" + m[1]})
		}
	}
	names := map[string]string{}
	ids, _ := filepath.Glob(filepath.Join(dev, "serial/by-id/*"))
	for _, f := range ids {
		if to, err := os.Readlink(f); err == nil {
			n := strings.TrimPrefix(filepath.Base(f), "usb-")
			n, _, _ = strings.Cut(n, "-if")
			names[filepath.Base(to)] = strings.ReplaceAll(n, "_", " ")
		}
	}
	for _, k := range []string{"ttyUSB*", "ttyACM*"} {
		all, _ := filepath.Glob(filepath.Join(dev, k))
		for _, f := range all {
			out = append(out, Line{filepath.Base(f), names[filepath.Base(f)]})
		}
	}
	return out
}
