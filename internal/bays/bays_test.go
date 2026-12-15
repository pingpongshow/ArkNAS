package bays

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"testing"
	"time"
)

func TestBays(t *testing.T) {
	top := t.TempDir()
	var reads atomic.Int32
	m := &Manager{File: top + "/bays.toml", Persist: func() error { return nil }, Sys: top + "/sys", Dev: top + "/dev", Read: func(context.Context, string) error {
		reads.Add(1)
		time.Sleep(time.Millisecond)
		return nil
	}}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(top+"/dev/disk/by-path", 0o755))
	for l, d := range map[string]string{
		"pci-0000:00:17.0-ata-3": "sdb", "pci-0000:00:17.0-ata-3.0": "sdb", "pci-0000:00:17.0-ata-3-part1": "sdb1",
		"pci-0000:01:00.0-nvme-1": "nvme0n1", "pci-0000:00:14.0-usb-0:2.1:1.0-scsi-0:0:0:0": "sdc",
		"pci-0000:02:00.0-sas-phy5-lun-0": "sdd",
	} {
		must(os.Symlink("../../"+d, filepath.Join(top, "dev/disk/by-path", l)))
	}
	slot := top + "/sys/class/enclosure/0:0:8:0/Slot 05"
	must(os.MkdirAll(slot+"/device/block/sdd", 0o755))
	must(os.WriteFile(slot+"/slot", []byte("5\n"), 0o644))
	must(os.WriteFile(slot+"/locate", []byte("0"), 0o644))
	want := map[string]Place{"sdb": {Port: "SATA 3"}, "nvme0n1": {Port: "NVMe at 01:00.0"}, "sdc": {Port: "USB 2.1"}, "sdd": {"SAS 5", 6, true}}
	if got := m.Places(); !reflect.DeepEqual(got, want) {
		t.Errorf("%+v", got)
	}

	must(m.Light("sdd", true))
	if b, _ := os.ReadFile(slot + "/locate"); string(b) != "1" || reads.Load() != 0 {
		t.Error("the lamp isn't on")
	}
	must(m.Light("sdb", true))
	time.Sleep(50 * time.Millisecond)
	if l := m.Lit(); !reflect.DeepEqual(l, []string{"sdb", "sdd"}) || reads.Load() < 5 {
		t.Error(l, reads.Load())
	}
	must(m.Light("sdd", false))
	must(m.Light("sdb", false))
	n := reads.Load()
	time.Sleep(30 * time.Millisecond)
	if b, _ := os.ReadFile(slot + "/locate"); string(b) != "0" || reads.Load() != n || len(m.Lit()) > 0 {
		t.Error("it's still lit")
	}
	lasts = 20 * time.Millisecond
	must(m.Light("sdb", true))
	time.Sleep(100 * time.Millisecond)
	if len(m.Lit()) > 0 {
		t.Error("it doesn't end by itself")
	}
	if m.Light("../sda", true) == nil {
		t.Error("another file was read")
	}

	s := Settings{Racks: []Rack{{"Front", 2, 2, []string{"a", "", "b", ""}}}, Notes: map[string]string{"a": "bought 2024", "b": " "}}
	must(m.Save(s))
	if got, err := m.Load(); err != nil || !reflect.DeepEqual(got, Settings{s.Racks, map[string]string{"a": "bought 2024"}}) {
		t.Error(got, err)
	}
	for _, r := range []Rack{{"", 1, 2, []string{"a"}}, {"", 1, 2, []string{"a", "a"}}, {"", 0, 1, nil}} {
		if m.Save(Settings{Racks: []Rack{r}}) == nil {
			t.Error("taken:", r)
		}
	}
}
