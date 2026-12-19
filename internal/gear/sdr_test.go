package gear

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSDR(t *testing.T) {
	dir := t.TempDir()
	sys := filepath.Join(dir, "sys")
	stick := filepath.Join(sys, "bus/usb/devices/1-2")
	os.MkdirAll(filepath.Join(stick, "1-2:1.0"), 0o755)
	os.WriteFile(filepath.Join(stick, "idVendor"), []byte("0bda\n"), 0o644)
	os.WriteFile(filepath.Join(stick, "idProduct"), []byte("2838\n"), 0o644)
	os.MkdirAll(filepath.Join(dir, "drivers", SDRDrivers[0]), 0o755)
	os.Symlink(filepath.Join(dir, "drivers", SDRDrivers[0]), filepath.Join(stick, "1-2:1.0", "driver"))
	s := &SDR{Flag: filepath.Join(dir, "sdr-tv"), Conf: filepath.Join(dir, "run/modprobe.d/arknas-sdr.conf"), Sys: sys}
	if v := s.View(); v.TV || v.Sticks != 1 || v.Held != 1 || len(v.Drivers) != 4 {
		t.Fatal(v)
	}
	if changed, err := s.Set(true); !changed || err != nil {
		t.Fatal(changed, err)
	}
	if _, err := os.Stat(s.Conf); err != nil || !s.View().TV {
		t.Error("not on", err)
	}
	os.Remove(s.Conf) // as after a start
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.Conf); err != nil {
		t.Error(err)
	}
	if changed, err := s.Set(false); !changed || err != nil {
		t.Fatal(changed, err)
	}
	if _, err := os.Stat(s.Conf); !os.IsNotExist(err) || s.TV() {
		t.Error("still on")
	}
	if changed, _ := s.Set(false); changed {
		t.Error("changed twice")
	}
}

// The system's file keeps exactly these off.
func TestSDRConf(t *testing.T) {
	b, err := os.ReadFile("../../os/image/root/usr/lib/modprobe.d/arknas-sdr.conf")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, o := range Modprobe(string(b)) {
		if o.Off {
			got = append(got, o.Driver)
		}
	}
	if len(got) != len(SDRDrivers) {
		t.Fatal(got)
	}
	for i := range got {
		if got[i] != SDRDrivers[i] {
			t.Error(got)
		}
	}
}
