package guard

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestLeave(t *testing.T) {
	if got := named("\xef\xbb\xbf# my drives\r\nabc123 # the second stick\r\n\r\nx\r\nWD-77"); !slices.Equal(got, []string{"ABC123", "WD-77"}) {
		t.Error(got)
	}
	sys := t.TempDir()
	put := func(p, s string) {
		p = filepath.Join(sys, p)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	link := func(to, at string) {
		os.MkdirAll(filepath.Dir(filepath.Join(sys, at)), 0o755)
		if err := os.Symlink(filepath.Join(sys, to), filepath.Join(sys, at)); err != nil {
			t.Fatal(err)
		}
	}
	for _, d := range []struct{ name, pci, class, serial string }{{"sda", "0000:00:17.0", "0x010601", "WINDOWS"}, {"sdb", "0000:00:14.0", "0x0c0330", "STICK-2"}, {"sdc", "0000:00:14.1", "0x0c0330", "OTHER-1"}} {
		at := "devices/pci0000:00/" + d.pci
		put(at+"/class", d.class+"\n")
		put(at+"/x/block/"+d.name+"/size", "100000")
		put(at+"/x/block/"+d.name+"/device/serial", d.serial)
		link(at, "bus/pci/devices/"+d.pci)
		link(at+"/x/block/"+d.name, "block/"+d.name)
	}
	put("devices/pci0000:00/0000:01:00.0/class", "0x030000\n") // a graphics card
	link("devices/pci0000:00/0000:01:00.0", "bus/pci/devices/0000:01:00.0")
	put("devices/virtual/block/loop0/size", "100000")
	link("devices/virtual/block/loop0", "block/loop0")
	on := func() (bool, []string) { return true, []string{"STICK-2"} }
	off := func() (bool, []string) { return false, nil }
	for n, want := range map[string]error{"sda": ErrLeft, "sdb": nil, "sdc": ErrLeft, "sdz": ErrLeft, "loop0": nil} {
		if err := may(sys, n, on); !errors.Is(err, want) {
			t.Error(n, err)
		}
		if err := may(sys, n, off); err != nil {
			t.Error("without the file:", n, err)
		}
	}
	for a, want := range map[string]error{"0000:00:17.0": ErrLeft, "0000:00:14.0": nil, "0000:00:14.1": ErrLeft, "0000:01:00.0": nil, "0000:09:00.0": ErrLeft} {
		if err := mayGive(sys, a, on); !errors.Is(err, want) {
			t.Error(a, err)
		}
		if err := mayGive(sys, a, off); err != nil {
			t.Error("without the file:", a, err)
		}
	}
}
