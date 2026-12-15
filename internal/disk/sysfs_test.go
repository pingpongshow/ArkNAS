package disk

import (
	"os"
	"path/filepath"
	"testing"
)

// Most USB sticks have no serial number of the drive, only one of the USB device.
func TestUSBSerial(t *testing.T) {
	for _, own := range []string{"", "OWN1"} {
		sys := t.TempDir()
		put := func(p, s string) {
			p = filepath.Join(sys, p)
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		const usb = "devices/pci0000:00/usb1/1-2/"
		const blk = usb + "1-2:1.0/host6/target6:0:0/6:0:0:0/block/sdb/"
		put("devices/pci0000:00/usb1/idVendor", "1d6b\n")
		put("devices/pci0000:00/usb1/serial", "0000:00:14.0\n")
		put(usb+"idVendor", "0781\n")
		put(usb+"serial", "KEYSTICK\n")
		put(blk+"size", "131072\n")
		put(blk+"device/model", "Flash\n")
		if own != "" {
			put(blk+"device/serial", own+"\n")
		}
		if err := os.MkdirAll(filepath.Join(sys, "block"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(sys, blk), filepath.Join(sys, "block/sdb")); err != nil {
			t.Fatal(err)
		}
		ds, err := Scan(sys)
		if err != nil || len(ds) != 1 {
			t.Fatal(ds, err)
		}
		want := "KEYSTICK"
		if own != "" {
			want = own
		}
		if ds[0].Serial != want || ds[0].Transport != "usb" {
			t.Errorf("%+v", ds[0])
		}
	}
}

func TestHidden(t *testing.T) {
	sys := t.TempDir()
	for n, hidden := range map[string]string{"nvme0n1": "0", "nvme0c0n1": "1", "sda": ""} {
		d := filepath.Join(sys, "block", n)
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		os.WriteFile(filepath.Join(d, "size"), []byte("2048\n"), 0o644)
		if hidden != "" {
			os.WriteFile(filepath.Join(d, "hidden"), []byte(hidden+"\n"), 0o644)
		}
	}
	ds, err := Scan(sys)
	if err != nil || len(ds) != 2 || ds[0].Name != "nvme0n1" || ds[1].Name != "sda" {
		t.Fatal(ds, err)
	}
}
