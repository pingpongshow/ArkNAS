package extra

import (
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"arrayinspect/internal/bundle"
	"arrayinspect/internal/mnt"
)

// Linux is the real system.
type Linux struct {
	Run string
	// Ready says why a folder on a share can't be used now, or "".
	Ready func(path string) string
}

// Top is where a package's files are.
func Top(run string) string { return filepath.Join(run, Nvidia) }

// Share has the packages, next to Docker and virtual machines.
const Share = "/mnt/user/system"

func (l *Linux) Kernel() string {
	b, _ := os.ReadFile("/proc/sys/kernel/osrelease")
	return strings.TrimSpace(string(b))
}

// Cards lists Nvidia's, as the numbers that they tell the computer.
func (l *Linux) Cards() (out []string) {
	ds, _ := filepath.Glob("/sys/bus/pci/devices/*")
	for _, d := range ds {
		read := func(n string) string { b, _ := os.ReadFile(filepath.Join(d, n)); return strings.TrimSpace(string(b)) }
		if read("vendor") == "0x10de" && strings.HasPrefix(read("class"), "0x03") {
			out = append(out, strings.ToLower(strings.TrimPrefix(read("device"), "0x")))
		}
	}
	return out
}

func (l *Linux) Place() (string, error) {
	if why := l.Ready(Share); why != "" {
		return "", errors.New(why)
	}
	d := Share + "/packages"
	f, err := mnt.MakeFolder("/mnt", d)
	if err != nil {
		return "", err
	}
	return d, f.Close()
}

func run(name string, args ...string) error {
	if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
		return fmt.Errorf("%s: %s", name, strings.TrimSpace(string(out)+" "+err.Error()))
	}
	return nil
}

const firmware = "/sys/module/firmware_class/parameters/path"

func (l *Linux) Open(p bundle.Package, file string) (err error) {
	top := filepath.Join(l.Run, p.Name)
	if err := os.MkdirAll(top, 0o755); err != nil {
		return err
	}
	if err := run("mount", "-t", "squashfs", "-o", "loop,ro,nodev,nosuid", file, top); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			l.Close(p)
		}
	}()
	if p.Name == Nvidia { // the free driver for the same cards is in the way
		if _, err := os.Stat("/sys/module/nouveau"); err == nil {
			cs, _ := filepath.Glob("/sys/class/vtconsole/*/bind")
			for _, c := range cs {
				if n, _ := os.ReadFile(filepath.Join(filepath.Dir(c), "name")); strings.Contains(string(n), "frame buffer") {
					os.WriteFile(c, []byte("0"), 0o644)
				}
			}
			if run("modprobe", "-r", "nouveau") != nil {
				return errors.New("the free driver nouveau holds the card. On the page \"Start of the server\", add modprobe.blacklist=nouveau and restart the server")
			}
		}
	}
	if f := filepath.Join(top, "lib/firmware"); exists(f) {
		if err := os.WriteFile(firmware, []byte(f), 0o644); err != nil {
			return err
		}
	}
	for _, m := range p.Modules {
		// What it needs is in the system itself, where modprobe doesn't look with -d.
		out, _ := exec.Command("modinfo", "-b", top, "-k", p.Kernel, "-F", "depends", m).Output()
		for _, d := range strings.FieldsFunc(string(out), func(r rune) bool { return r == ',' || r == '\n' || r == ' ' }) {
			if !exists("/sys/module/" + strings.ReplaceAll(d, "-", "_")) {
				exec.Command("modprobe", "-S", p.Kernel, d).Run() // the next command says what is missing
			}
		}
		// Only modules that were signed with the system's own key can be loaded.
		if err := run("modprobe", "-d", top, "-S", p.Kernel, m); err != nil {
			if m == p.Modules[0] {
				return fmt.Errorf("the driver can't be loaded. Perhaps there is no card that it knows. %w", err)
			}
			log.Print(err)
		}
	}
	if err := makeNodes(); err != nil {
		return err
	}
	if p.Name == Nvidia {
		persist(top)
	}
	return nil
}

// persist keeps Nvidia's cards ready while nothing uses them. Without it, the driver shuts a
// card down when the last program lets go of it, and every look at the card starts it again:
// that costs time and, at idle, many watts.
func persist(top string) {
	c := exec.Command(filepath.Join(top, "usr/bin/nvidia-smi"), "-pm", "1")
	c.Env = []string{"LD_LIBRARY_PATH=" + filepath.Join(top, "usr/lib/x86_64-linux-gnu")}
	if out, err := c.CombinedOutput(); err != nil {
		log.Printf("nvidia-smi -pm 1: %v %s", err, out)
	}
}

func (l *Linux) Close(p bundle.Package) error {
	// Nothing is taken away as long as anything of it is used.
	for _, m := range p.Modules {
		at := "/sys/module/" + strings.ReplaceAll(m, "-", "_")
		b, err := os.ReadFile(at + "/refcnt")
		if err != nil {
			continue
		}
		users, _ := filepath.Glob(at + "/holders/*") // other modules
		if n, _ := strconv.Atoi(strings.TrimSpace(string(b))); n > len(users) {
			return errors.New("something uses " + m)
		}
	}
	var bad []error
	for _, m := range slices.Backward(p.Modules) {
		if exists("/sys/module/" + strings.ReplaceAll(m, "-", "_")) {
			if err := run("rmmod", m); err != nil {
				bad = append(bad, err)
			}
		}
	}
	if len(bad) > 0 { // it's still used
		return errors.Join(bad...)
	}
	os.WriteFile(firmware, []byte("\n"), 0o644)
	if err := run("umount", filepath.Join(l.Run, p.Name)); err != nil {
		return err
	}
	return os.Remove(filepath.Join(l.Run, p.Name+".squashfs"))
}

// Nodes are the devices that the driver has now.
func Nodes() (out []Node) {
	_, cards := Cards("/proc")
	if len(cards) == 0 {
		return nil
	}
	for _, n := range cards {
		out = append(out, Node{Path: "/dev/nvidia" + strconv.Itoa(n), Major: 195, Minor: int64(n), Card: strconv.Itoa(n)})
	}
	out = append(out, Node{Path: "/dev/nvidiactl", Major: 195, Minor: 255}, Node{Path: "/dev/nvidia-modeset", Major: 195, Minor: 254})
	b, _ := os.ReadFile("/proc/devices")
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Fields(l)
		if len(f) == 2 && f[1] == "nvidia-uvm" {
			if n, err := strconv.ParseInt(f[0], 10, 64); err == nil {
				out = append(out, Node{Path: "/dev/nvidia-uvm", Major: n}, Node{Path: "/dev/nvidia-uvm-tools", Major: n, Minor: 1})
			}
		}
	}
	// Programs that draw, such as games that are streamed, use the kernel's own devices.
	for at, n := range at("/proc") {
		ds, _ := filepath.Glob("/sys/bus/pci/devices/" + at + "/drm/*/dev")
		for _, d := range ds {
			var major, minor int64
			b, _ := os.ReadFile(d)
			if k, _ := fmt.Sscanf(string(b), "%d:%d", &major, &minor); k == 2 {
				out = append(out, Node{Path: "/dev/dri/" + filepath.Base(filepath.Dir(d)), Major: major, Minor: minor, Card: n, Draws: true})
			}
		}
	}
	return out
}

// makeNodes makes the devices, which the driver doesn't do itself.
func makeNodes() error {
	for _, n := range Nodes() {
		if n.Draws { // the system has made it
			continue
		}
		os.Remove(n.Path)
		if err := syscall.Mknod(n.Path, syscall.S_IFCHR|0o666, int(unix.Mkdev(uint32(n.Major), uint32(n.Minor)))); err != nil {
			return fmt.Errorf("%s: %w", n.Path, err)
		}
		if err := os.Chmod(n.Path, 0o666); err != nil {
			return err
		}
	}
	return nil
}
