package gear

import (
	"reflect"
	"testing"

	"arrayinspect/internal/programs"
	"arrayinspect/internal/vm"
)

func TestDrivers(t *testing.T) {
	all := []programs.Driver{{Name: "nvidia", Devices: []string{"a"}, Foreign: true}, {Name: "mpt3sas", Devices: []string{"b"}}, {Name: "raid_class", By: []string{"mpt3sas"}}, {Name: "snd_hda", Devices: []string{"c"}}, {Name: "ftdi", Devices: []string{"1-2:1.0"}}, {Name: "xfs"}, {Name: "joydev"}}
	ds := Drivers(all, []Device{{Device: vm.Device{ID: "a", Name: "Card"}, Sort: "graphics"}, {Device: vm.Device{ID: "b", Name: "HBA", Busy: "disks of the server are connected to it"}, Sort: "drives"}, {Device: vm.Device{ID: "c", Name: "Sound", Busy: "it belongs to one group with X, which the server needs"}, Sort: "graphics"}}, []USB{{At: "1-2", Name: "Meter"}})
	got := map[string]Driver{}
	for _, d := range ds {
		got[d.Name] = d
	}
	for n, sort := range map[string]string{"nvidia": "graphics", "mpt3sas": "drives", "raid_class": "parts", "snd_hda": "graphics", "ftdi": "usb", "xfs": "parts"} {
		if got[n].Sort != sort {
			t.Errorf("%s: %+v", n, got[n])
		}
	}
	for n, needed := range map[string]bool{"nvidia": false, "mpt3sas": true, "raid_class": true, "snd_hda": false, "ftdi": false, "xfs": true, "joydev": false} {
		if (got[n].Needed != "") != needed {
			t.Errorf("%s: %+v", n, got[n])
		}
	}
	if !reflect.DeepEqual(got["ftdi"].Runs, []string{"Meter"}) {
		t.Errorf("%+v", got["ftdi"])
	}
}

func TestParams(t *testing.T) {
	sys := t.TempDir()
	put(t, sys+"/module/x/parameters/depth", "32")
	got := Params(sys, "x", "filename: a\nparm:           depth:How many (at most 64) (uint)\nparm:           mode:One of\n\t\t0 = none\n\t\t1 = all (int)\nparm:           bare:int\nvermagic: 6\n")
	if len(got) != 3 || got[0].Now != "32" || got[0].Kind != "uint" || got[0].Says != "How many (at most 64)" || got[1].Says != "One of 0 = none 1 = all (int)" || got[2].Name != "bare" {
		t.Errorf("%+v", got)
	}
}

func TestModprobe(t *testing.T) {
	got := Modprobe("# mine\nblacklist nouveau\nblacklist xfs\noptions vfio-pci ids=10de:2882\noptions kvm_intel nested=1 \\\n  ept=\"1\"\nalias a b\noptions mpt3sas fast\n")
	want := []Old{{Driver: "nouveau", Off: true}, {Driver: "xfs", Off: true, Why: "the server needs this driver"}, {Driver: "vfio_pci", Why: "devices are kept for machines on the page “System devices”"}, {Driver: "kvm_intel", Name: "nested", Value: "1"}, {Driver: "kvm_intel", Name: "ept", Value: "1"}, {Driver: "a", Why: "“alias” isn't needed here"}, {Driver: "mpt3sas", Name: "fast", Value: "1"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%+v", got)
	}
}

func TestBlames(t *testing.T) {
	names, ats := map[string]bool{"r8169": true, "snd_hda_intel": true}, map[string]string{"0000:03:00.0": "r8169", "0000:04:00.0": "nvme"}
	for in, want := range map[string]string{"nvme 0000:04:00.0: I/O 5 timeout": "nvme", "r8169: link is bad": "r8169", "snd-hda-intel x": "snd_hda_intel", "something else": ""} {
		if got := Blames(in, names, ats); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}
