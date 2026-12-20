package vm

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
)

// emulators are the programs that run machines here.
var emulators = []string{"", "/usr/bin/qemu-system-x86_64", "/usr/bin/kvm"}

// ownSystem are the folders of Docker and the machines in a system folder.
var ownSystem = regexp.MustCompile(`^/mnt/[^/]+/system/(vms|containers)(/|$)`)

// banned says why a machine can't have a file or folder of the server.
func banned(p string) error {
	p = path.Clean(p)
	if p == "/" || p == "/mnt" || within(p, "/etc/arknas") || within(p, "/run/arknas") || within(p, "/var/run/arknas") || strings.Contains(p, "/.arknas-") || ownSystem.MatchString(p) {
		return fmt.Errorf("%s isn't given to machines, because the server keeps its own files there", p)
	}
	return nil
}

// wrong finds what isn't allowed in a whole description either.
func wrong(n *node) error {
	dev := n.find("devices")
	for _, d := range dev.all("disk") {
		for _, k := range []string{"file", "dev", "dir"} {
			if f := d.find("source").get(k); f != "" {
				if err := banned(f); err != nil {
					return err
				}
			}
		}
	}
	for _, h := range dev.all("hostdev") {
		if f := h.find("rom").get("file"); f != "" {
			if err := banned(f); err != nil {
				return err
			}
		}
	}
	for _, f := range dev.all("filesystem") {
		if d := f.find("source").get("dir"); d != "" {
			if err := banned(d); err != nil {
				return err
			}
		}
	}
	return nil
}

// risks say what the machine could do to the server.
func risks(n *node) (out []string) {
	add := func(f string, a ...any) {
		if s := fmt.Sprintf(f, a...); !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	dev := n.find("devices")
	if e := dev.find("emulator").val(); !slices.Contains(emulators, e) {
		add("It's run by a program of its own, %s", e)
	}
	for _, h := range dev.all("hostdev") {
		if h.get("type") == "pci" {
			add("It gets the device %s for itself. The server can't use it meanwhile, and a fault in it can stop the whole server", pciOf(h.find("source/address")))
		} else if !ours(h) {
			add("It gets a device of the server in a way that isn't checked")
		}
	}
	for _, d := range dev.all("disk") {
		s := d.find("source")
		f := s.get("file")
		switch {
		case s.get("dev") != "":
			add("It writes to the whole disk %s", s.get("dev"))
		case f != "" && !strings.HasPrefix(f, "/mnt/"):
			add("It uses the file %s, which belongs to the system", f)
		case f == "" && d.get("type") != "file" && s != nil:
			add("It has a disk that isn't a file, and that isn't checked")
		}
	}
	for _, f := range dev.all("filesystem") {
		d := path.Clean(f.find("source").get("dir"))
		switch {
		case f.get("type") != "mount" && f.get("type") != "":
			add("It sees a folder in a way that isn't checked")
		case !strings.HasPrefix(d, "/mnt/"):
			add("It sees the folder %s, which belongs to the system", d)
		case d == "/mnt/user":
			add("It can change and delete the files of all shares")
		case strings.Count(d, "/") == 2:
			add("It can change everything on %s, also what the server itself keeps there", strings.TrimPrefix(d, "/mnt/"))
		}
	}
	for _, i := range dev.all("interface") {
		if i.find("script") != nil || i.find("downscript") != nil || slices.Contains([]string{"ethernet", "vhostuser", "hostdev", "vdpa"}, i.get("type")) {
			add("It has a network connection with options of its own, which aren't checked")
		}
	}
	for _, g := range dev.all("graphics") {
		at := []string{g.get("listen")}
		for _, l := range g.all("listen") {
			at = append(at, l.get("address"))
		}
		if g.get("passwd") == "" && slices.ContainsFunc(at, func(a string) bool { return a != "" && a != "127.0.0.1" && a != "::1" && a != "localhost" }) {
			add("Everybody in your network can use its screen and keyboard, without a password")
		}
	}
	for _, k := range []string{"serial", "parallel", "console", "channel", "rng", "redirdev", "smartcard", "tpm", "shmem", "vsock", "pstore"} {
		for _, c := range dev.all(k) {
			src := c.find("source")
			if b := c.find("backend"); src == nil && b != nil && b.val() != "/dev/urandom" && b.val() != "/dev/random" {
				if src = b.find("source"); src == nil && b.find("device") == nil {
					continue
				}
				add("Its part %q is connected to something on the server", k)
				continue
			}
			p := src.get("path")
			if k == "channel" && (p == "" || strings.HasPrefix(p, "/run/libvirt/") || strings.HasPrefix(p, "/var/lib/libvirt/")) || strings.HasPrefix(p, "/dev/pts/") {
				continue // libvirt itself makes these
			}
			if p != "" || src.get("host") != "" {
				add("Its part %q is connected to %s", k, strings.TrimSpace(p+" "+src.get("host")))
			}
		}
	}
	for _, k := range []string{"kernel", "initrd", "acpi/table", "dtb"} {
		if f := n.find("os/" + k).val(); f != "" && !strings.HasPrefix(f, "/mnt/") {
			add("It starts from the server's file %s", f)
		}
	}
	for _, k := range n.kids {
		_, name, two := strings.Cut(k.name, ":")
		if !two {
			name = k.name
		}
		if slices.Contains([]string{"commandline", "override", "capabilities", "deprecation"}, name) {
			add("It has options of its own for QEMU, which aren't checked")
		}
		if k.name == "seclabel" && k.get("type") == "none" {
			add("A protection of the server is switched off for it")
		}
	}
	return out
}
