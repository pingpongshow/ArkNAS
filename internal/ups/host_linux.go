package ups

import (
	"crypto/rand"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Linux runs NUT's programs.
type Linux struct {
	Run   string                 // a folder in memory for their settings
	Power func(why string) error // tells people, and switches the server off
}

const (
	programs = "/usr/lib/nut"
	driver   = "arknas-ups-driver.service"
	service  = "arknas-ups.service"
)

func (l Linux) Serve(s Settings) error {
	conf := map[string]string{}
	if s.Own() {
		d, port := s.Driver, "auto"
		if s.Mode == "serial" {
			port = "/dev/" + s.Line
			if _, err := os.Stat(port); err != nil {
				return fmt.Errorf("there is no serial port %s", s.Line)
			}
		}
		if d == "" {
			d = "usbhid-ups"
		}
		if !slices.Contains(l.Drivers(), d) {
			return fmt.Errorf("there is no driver named %s", d)
		}
		conf["ups.conf"] = fmt.Sprintf("maxretry = 3\nretrydelay = 5\n[ups]\n\tdriver = %s\n\tport = %s\n\tdesc = \"At this server\"\n", d, port)
		listen := "LISTEN 127.0.0.1 3493\n"
		if s.Share {
			listen = "LISTEN 0.0.0.0 3493\nLISTEN :: 3493\n"
		}
		conf["upsd.conf"] = "MAXAGE 15\n" + listen
		// Asking needs no name. Only the server itself may give an order, and only this one.
		p := l.password()
		if p == "" {
			p = rand.Text()
		}
		conf["upsd.users"] = "[arknas]\n\tpassword = " + p + "\n\tinstcmds = " + tryout + "\n"
		conf["nut.conf"] = "MODE=standalone\n"
		conf["driver"] = d + "\n"
	}
	if len(conf) == 0 {
		err := run("systemctl", "stop", service, driver)
		if _, e := os.Stat(l.Run); os.IsNotExist(e) { // it was never on
			return nil
		}
		return errors.Join(err, os.RemoveAll(l.Run))
	}
	same := true
	if err := os.MkdirAll(l.Run, 0o755); err != nil {
		return err
	}
	for n, t := range conf {
		f := filepath.Join(l.Run, n)
		if b, err := os.ReadFile(f); err == nil && string(b) == t {
			continue
		}
		same = false
		mode := os.FileMode(0o644)
		if n == "upsd.users" {
			mode = 0o640
		}
		if err := os.WriteFile(f, []byte(t), mode); err != nil {
			return err
		}
		if g, err := user.LookupGroup("nut"); err == nil {
			id, _ := strconv.Atoi(g.Gid)
			if err := errors.Join(os.Chown(f, 0, id), os.Chmod(f, mode)); err != nil {
				return err
			}
		}
	}
	if same && run("systemctl", "is-active", "--quiet", service) == nil {
		return nil // this service was restarted, and theirs goes on
	}
	if err := run("systemctl", "restart", "--no-block", driver); err != nil {
		return err
	}
	return run("systemctl", "restart", "--no-block", service)
}

// password is what the server itself says to NUT's service.
func (l Linux) password() string {
	b, _ := os.ReadFile(filepath.Join(l.Run, "upsd.users"))
	for s := range strings.Lines(string(b)) {
		if p, ok := strings.CutPrefix(strings.TrimSpace(s), "password = "); ok {
			return p
		}
	}
	return ""
}

func (l Linux) CanTest() bool {
	c, err := dial("127.0.0.1", Port)
	if err != nil {
		return false
	}
	defer c.Close()
	can := false
	return list(c, "CMD", "ups", func(s string) { can = can || s == tryout }) == nil && can
}

func (l Linux) Test() error {
	c, err := dial("127.0.0.1", Port)
	if err != nil {
		return err
	}
	defer c.Close()
	return command(c, "ups", "arknas", l.password(), tryout)
}

func (Linux) AskAPC(host string, port int) (map[string]string, error) { return AskAPC(host, port) }

func (Linux) Lines() []Line { return lines("/proc/tty/driver/serial", "/dev") }

func run(a ...string) error {
	out, err := exec.Command(a[0], a[1:]...).CombinedOutput()
	if s := strings.TrimSpace(string(out)); err != nil && s != "" {
		return errors.New(s[:min(len(s), 300)])
	}
	return err
}

// Off switches the server off. With cut, the very last thing it does is to tell the UPS.
func (l Linux) Off(cut bool, why string) error {
	f := filepath.Join(l.Run, "cut")
	if cut {
		if err := os.WriteFile(f, nil, 0o644); err != nil {
			return err
		}
	} else {
		os.Remove(f)
	}
	return l.Power(why)
}

func (Linux) Ask(host string, port int, name string) (map[string]string, error) {
	return Ask(host, port, name)
}

func (Linux) Find() []Found { return find("/usr/lib/udev/rules.d/62-nut-usbups.rules", "/sys") }

// Drivers are those for USB, the usual one first, and then those for a serial port.
func (Linux) Drivers() (out []string) {
	all := []string{"usbhid-ups", "nutdrv_qx", "blazer_usb", "tripplite_usb", "bcmxcp_usb", "richcomm_usb", "riello_usb", "nutdrv_atcl_usb", "dummy-ups"}
	for _, d := range slices.Sorted(maps.Keys(Serial)) {
		if !slices.Contains(all, d) {
			all = append(all, d)
		}
	}
	for _, d := range all {
		if _, err := os.Stat(filepath.Join(programs, d)); err == nil {
			out = append(out, d)
		}
	}
	return out
}
