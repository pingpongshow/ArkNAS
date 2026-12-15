package gear

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"arrayinspect/internal/vm"
)

func put(t *testing.T, f, s string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(f), 0o755)
	if err := os.WriteFile(f, []byte(s+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func lnk(t *testing.T, to, at string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(at), 0o755)
	if err := os.Symlink(to, at); err != nil {
		t.Fatal(err)
	}
}

func computer(t *testing.T) string {
	sys, _ := filepath.EvalSymlinks(t.TempDir())
	root := sys + "/devices/pci0000:00"
	link := func(dir, speed, width, most, wide string) {
		put(t, dir+"/current_link_speed", speed)
		put(t, dir+"/current_link_width", width)
		put(t, dir+"/max_link_speed", most)
		put(t, dir+"/max_link_width", wide)
	}
	// A graphics card that rests, in a slot that gives it fewer lanes.
	up, gpu := root+"/0000:00:01.0", root+"/0000:00:01.0/0000:01:00.0"
	link(up, "2.5 GT/s PCIe", "4", "16.0 GT/s PCIe", "4")
	link(gpu, "2.5 GT/s PCIe", "4", "16.0 GT/s PCIe", "16")
	put(t, gpu+"/class", "0x030000")
	put(t, gpu+"/boot_vga", "1")
	put(t, gpu+"/reset", "")
	sata := root + "/0000:00:17.0"
	put(t, sata+"/class", "0x010601")
	for i, c := range []string{"ata", "none"} {
		p := sata + "/ata" + string(rune('1'+i)) + "/link1"
		put(t, p+"/dev1.0/ata_device/dev1.0/class", c)
	}
	put(t, sata+"/ata1/host0/target0:0:0/0:0:0:0/block/sda/size", "1")
	put(t, sata+"/ata1/host0/target0:0:0/0:0:0:0/block/sda/sda1/partition", "1")
	lnk(t, sata+"/ata1/host0/target0:0:0/0:0:0:0/block/sda", sys+"/class/block/sda")
	lnk(t, sata+"/ata1/host0/target0:0:0/0:0:0:0/block/sda/sda1", sys+"/class/block/sda1")
	usb := root + "/0000:00:14.0"
	put(t, usb+"/class", "0x0c0330")
	for at, v := range map[string][5]string{"usb1": {"1d6b", "09", "480", "2.00", "4"}, "usb1/1-2": {"aaaa", "09", "480", "2.10", "4"}, "usb1/1-2/1-2.1": {"bbbb", "00", "480", "2.10", "0"}, "usb1/1-10": {"cccc", "00", "12", "1.10", "0"}} {
		d := usb + "/" + at
		put(t, d+"/idVendor", v[0])
		put(t, d+"/idProduct", "0001")
		put(t, d+"/bDeviceClass", v[1])
		put(t, d+"/speed", v[2])
		put(t, d+"/version", " "+v[3])
		put(t, d+"/maxchild", v[4])
		lnk(t, d, sys+"/bus/usb/devices/"+filepath.Base(at))
	}
	put(t, usb+"/usb1/1-2/1-2.1/1-2.1:1.0/host5/block/sdb/size", "1")
	lnk(t, usb+"/usb1/1-2/1-2.1/1-2.1:1.0/host5/block/sdb", sys+"/class/block/sdb")
	lnk(t, usb+"/usb1/1-2/1-2.1/1-2.1:1.0", sys+"/bus/usb/devices/1-2.1:1.0")
	net := root + "/0000:00:1f.6"
	put(t, net+"/class", "0x020000")
	put(t, net+"/net/eth0/operstate", "up")
	lnk(t, net, net+"/net/eth0/device")
	lnk(t, net+"/net/eth0", sys+"/class/net/eth0")
	for _, d := range []string{up, gpu, sata, usb, net} {
		lnk(t, d, sys+"/bus/pci/devices/"+filepath.Base(d))
	}
	put(t, up+"/class", "0x060400")
	return sys
}

func TestLook(t *testing.T) {
	sys := computer(t)
	ds := []vm.Device{{ID: "0000:00:01.0", Kind: "pci", Busy: "board"}, {ID: "0000:00:17.0", Kind: "pci", Busy: "disks"}, {ID: "0000:01:00.0", Kind: "pci", Runs: "vfio-pci"}, {ID: "0000:00:14.0", Kind: "pci"}, {ID: "0000:00:1f.6", Kind: "pci"}, {ID: "bbbb:0001", Kind: "usb", Name: "Stick", Busy: "the server uses this disk"}}
	got := Look(sys, ds)
	if len(got) != 5 || got[0].Sort != "graphics" || got[1].Sort != "network" || got[2].Sort != "drives" || got[3].Sort != "usb" || got[4].Sort != "board" {
		t.Fatalf("%+v", got)
	}
	if g := got[0]; g.Link == nil || g.Link.Slow != "slot" || g.Link.MostWidth != 16 || g.Link.SlotWidth != 4 || !g.Held || !g.Screen || !g.Reset {
		t.Errorf("%+v %+v", g, g.Link)
	}
	if n := got[1]; !reflect.DeepEqual(n.Nets, []string{"eth0"}) || n.Link != nil {
		t.Errorf("%+v", n)
	}
	if s := got[2]; s.Ports != 2 || s.Full != 1 || !reflect.DeepEqual(s.Disks, []string{"sda"}) || s.Reset {
		t.Errorf("%+v", s)
	}
	u := Tree(sys, ds)
	if len(u) != 4 || u[0].At != "usb1" || !u[0].Root || u[1].At != "1-2" || u[1].In != "usb1" || u[1].Slow || u[2].At != "1-2.1" || u[2].In != "1-2" || !u[2].Slow || u[2].Name != "Stick" || u[2].Busy == "" || u[3].At != "1-10" || u[3].Mbit != 12 {
		t.Errorf("%+v", u)
	}
	// All lanes are there, but the card doesn't use them.
	put(t, sys+"/devices/pci0000:00/0000:00:01.0/max_link_width", "16")
	if l := link(sys + "/bus/pci/devices/0000:01:00.0"); l.Slow != "seat" {
		t.Errorf("%+v", l)
	}
	put(t, sys+"/devices/pci0000:00/0000:00:01.0/0000:01:00.0/current_link_width", "16")
	if l := link(sys + "/bus/pci/devices/0000:01:00.0"); l.Slow != "" {
		t.Errorf("a card that rests isn't slow: %+v", l)
	}
}

func TestEthtool(t *testing.T) {
	text := func(partner string) string {
		return "Settings for eth0:\n\tSupported link modes:   10baseT/Half 10baseT/Full\n\t                        100baseT/Full\n\t                        2500baseT/Full\n\tSupported pause frame use: Symmetric\n\tAdvertised link modes:  10000baseT/Full\n" + partner + "\tSpeed: 100Mb/s\n"
	}
	for _, c := range []struct {
		mbit    int
		partner string
		want    string
	}{
		{100, "\tLink partner advertised link modes:  100baseT/Full\n\t                                     1000baseT/Full\n", "cable"},
		{1000, "\tLink partner advertised link modes:  100baseT/Full\n\t                                     1000baseT/Full\n", "other"},
		{100, "", "cable"}, {1000, "", ""}, {2500, "", ""},
	} {
		n := Net{Plug: true, Mbit: c.mbit}
		if n.Ethtool(text(c.partner)); n.Slow != c.want || n.Most != 2500 {
			t.Errorf("%+v, not %q", n, c.want)
		}
	}
}

func TestChanges(t *testing.T) {
	was := []Known{{"a", "1", "One"}, {"b", "2", "Two"}, {"c", "3", "Three"}, {"d", "1", "One"}}
	now := []Known{{"a", "1", "One"}, {"e", "2", "Two"}, {"f", "4", "Four"}, {"d", "1", "One"}}
	want := []Change{{"moved", "Two", "e", "b"}, {What: "new", Name: "Four", At: "f"}, {What: "gone", Name: "Three", Was: "c"}}
	if got := Changes(was, now); !reflect.DeepEqual(got, want) {
		t.Errorf("%+v", got)
	}
	if len(Changes(was, was)) != 0 {
		t.Error("nothing changed")
	}
}
