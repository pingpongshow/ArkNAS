package test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestSerialPort checks that the login prompt on a serial console is only started where a chip
// is behind the port. The kernel gives a port without one the type 0.
func TestSerialPort(t *testing.T) {
	script, _ := filepath.Abs("../os/image/root/usr/lib/arknas/serial-port")
	sys := t.TempDir()
	for port, kind := range map[string]string{"ttyS0": "0", "ttyS1": "4"} { // 4 is a 16550A, as QEMU's
		os.MkdirAll(filepath.Join(sys, "class/tty", port), 0o755)
		os.WriteFile(filepath.Join(sys, "class/tty", port, "type"), []byte(kind+"\n"), 0o444)
	}
	os.MkdirAll(filepath.Join(sys, "class/tty/ttyUSB0"), 0o755) // no type at all
	for port, real := range map[string]bool{"ttyS0": false, "ttyS1": true, "ttyUSB0": true} {
		c := exec.Command("sh", script, port)
		c.Env = append(os.Environ(), "ARKNAS_SYS="+sys)
		out, err := c.CombinedOutput()
		if (err == nil) != real || len(out) > 0 {
			t.Errorf("%s: %v %q", port, err, out)
		}
	}
	b, err := os.ReadFile("../os/image/root/etc/systemd/system/serial-getty@.service.d/arknas.conf")
	if err != nil || !strings.Contains(string(b), "\nExecCondition=/usr/lib/arknas/serial-port %I\n") || !strings.Contains(string(b), "[Service]") {
		t.Errorf("%s %v", b, err)
	}
}
