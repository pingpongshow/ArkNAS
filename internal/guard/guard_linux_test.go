package guard

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// Set GUARD_LOOP to a spare loop device, such as /dev/loop3. Needs root.
func TestLock(t *testing.T) {
	dev := os.Getenv("GUARD_LOOP")
	if dev == "" {
		t.Skip("GUARD_LOOP not set")
	}
	name := filepath.Base(dev)
	write := func() error {
		f, err := os.OpenFile(dev, os.O_WRONLY|syscall.O_DIRECT, 0)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = f.Write(make([]byte, 0))
		return err
	}
	if err := write(); err != nil {
		t.Fatalf("device should start writable: %v", err)
	}
	hold, err := os.OpenFile(dev, os.O_RDONLY|syscall.O_EXCL, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Lock([]string{name}); err == nil || !strings.Contains(err.Error(), "in use") {
		t.Fatalf("a device in use must be refused, got %v", err)
	}
	if b, _ := os.ReadFile("/sys/block/" + name + "/ro"); strings.TrimSpace(string(b)) != "0" {
		t.Fatal("a refused device was changed")
	}
	hold.Close()
	if _, err := Lock([]string{name}); err != nil {
		t.Fatal(err)
	}
	if err := write(); err == nil {
		t.Fatal("device is still writable")
	}
}
