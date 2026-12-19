package gear

import (
	"path/filepath"
	"testing"

	"arrayinspect/internal/vm"
)

// A controller with 16 ports is a PCI Express switch with two controllers behind it, in a
// slot of the chipset with 4 lanes. Only the slot's link is judged.
func switched(t *testing.T, ssds int) (string, []vm.Device) {
	sys, _ := filepath.EvalSymlinks(t.TempDir())
	set := func(dir, gt string, width, mostWidth int) {
		put(t, dir+"/current_link_speed", gt+" GT/s PCIe")
		put(t, dir+"/current_link_width", itoa(width))
		put(t, dir+"/max_link_speed", "8.0 GT/s PCIe")
		put(t, dir+"/max_link_width", itoa(mostWidth))
	}
	root := sys + "/devices/pci0000:00/0000:00:1c.4"
	up := root + "/0000:07:00.0"
	down0, down8, down9 := up+"/0000:08:00.0", up+"/0000:08:08.0", up+"/0000:08:09.0"
	sas1, sas2 := down0+"/0000:09:00.0", down9+"/0000:0b:00.0"
	set(root, "8.0", 4, 4)
	set(up, "8.0", 4, 8)
	set(down0, "8.0", 2, 8)
	set(down8, "2.5", 0, 8)
	set(down9, "8.0", 8, 8)
	set(sas1, "8.0", 2, 8)
	set(sas2, "8.0", 8, 8)
	for _, d := range []string{root, up, down0, down8, down9} {
		put(t, d+"/class", "0x060400")
	}
	put(t, sas1+"/class", "0x010700")
	put(t, sas2+"/class", "0x010700")
	var ds []vm.Device
	for _, d := range []string{root, up, down0, down8, down9, sas1, sas2} {
		lnk(t, d, sys+"/bus/pci/devices/"+filepath.Base(d))
		ds = append(ds, vm.Device{ID: filepath.Base(d), Kind: "pci", Name: filepath.Base(d)})
	}
	for i := range ssds {
		n := "sd" + string(rune('a'+i))
		b := sas2 + "/host10/port-10:" + itoa(i) + "/end_device-10:" + itoa(i) + "/target10:0:" + itoa(i) + "/10:0:" + itoa(i) + ":0/block/" + n
		put(t, b+"/queue/rotational", "0")
		lnk(t, b, sys+"/class/block/"+n)
	}
	return sys, ds
}

func itoa(n int) string { return string(rune('0' + n)) }

func TestSwitch(t *testing.T) {
	sys, ds := switched(t, 4)
	at := map[string]*Link{}
	for _, d := range Look(sys, ds) {
		at[d.ID] = d.Link
	}
	l := at["0000:07:00.0"]
	if l == nil || l.Inside || !l.Narrow || l.Slow != "slot" || l.Width != 4 || l.SlotWidth != 4 || l.Drives != 4 || !l.SSDs || l.GBs < 3.9 || l.GBs > 3.95 || l.Need < 4.39 || l.Need > 4.41 {
		t.Errorf("the slot: %+v", l)
	}
	for _, id := range []string{"0000:08:00.0", "0000:09:00.0", "0000:08:09.0", "0000:0b:00.0"} {
		if l := at[id]; l == nil || !l.Inside || l.Slow != "" {
			t.Errorf("%s is inside the card: %+v", id, l)
		}
	}
	if at["0000:08:08.0"] != nil {
		t.Errorf("an empty port: %+v", at["0000:08:08.0"])
	}
	if l := at["0000:09:00.0"]; l.Drives != 0 {
		t.Errorf("no drives on it: %+v", l)
	}
	// With two SSDs, 4 lanes are enough.
	sys, ds = switched(t, 2)
	for _, d := range Look(sys, ds) {
		if d.Link != nil && d.Link.Slow != "" {
			t.Errorf("%s: %+v", d.ID, d.Link)
		}
	}
	// Nothing on it: nothing to tell.
	sys, ds = switched(t, 0)
	for _, d := range Look(sys, ds) {
		if d.Link != nil && d.Link.Slow != "" {
			t.Errorf("%s: %+v", d.ID, d.Link)
		}
	}
}
