package takeover

import (
	"slices"
	"strings"
	"testing"

	"arrayinspect/internal/api"
	"arrayinspect/internal/superblock"
)

func TestCompare(t *testing.T) {
	sb := &superblock.Superblock{Major: 2, Clean: true, NumDisks: 4}
	for i, id := range map[int]string{0: "BIG_P1", 1: "DISK_A1", 2: "DISK_B2", 4: "DISK_D4"} {
		sb.Disks[i] = superblock.Disk{Slot: i, State: 7, SizeKB: 1000, ID: id}
	}
	sb.Disks[29].State = 4
	dir := t.TempDir()
	lay(t, dir, map[string]string{
		"changes.txt":                  "# Version 6.12.15 2025-06-18\n",
		"config/super.dat":             string(sb.Encode()),
		"config/ident.cfg":             "NAME=\"barn\"\n",
		"config/disk.cfg":              "diskFsType.1=\"xfs\"\ndiskFsType.2=\"auto\"\ndiskFsType.4=\"luks:btrfs\"\n",
		"config/pools/cache.cfg":       "diskFsType=\"btrfs\"\ndiskId=\"SSD_ONE\"\ndiskId.1=\"SSD_TWO\"\ndiskUUID=\"u1\"\n",
		"config/pools/tank.cfg":        "diskFsType=\"zfs\"\ndiskId=\"HDD_Z1\"\n",
		"config/pools/tank~logs.cfg":   "diskFsType=\"zfs\"\ndiskId=\"SSD_LOG\"\n",
		"config/pools/never-taken.cfg": "diskFsType=\"xfs\"\ndiskId=\"SSD_OTHER\"\n",
	})
	f, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	slot := func(n, id string) api.Slot {
		return api.Slot{Name: n, Disk: id, Bytes: 1000 << 10, Condition: "ok", Parity: strings.HasPrefix(n, "parity"), Filesystem: "xfs"}
	}
	type all struct {
		a  api.Array
		ps []api.Pool
	}
	fresh := func() *all {
		x := &all{a: api.Array{State: "started", Slots: []api.Slot{slot("parity", "BIG_P1"), slot("disk 1", "DISK_A1"), slot("disk 2", "DISK_B2"), slot("disk 4", "DISK_D4")}}}
		x.a.Slots[3].Filesystem, x.a.Slots[3].Encrypted = "btrfs", true
		x.ps = []api.Pool{
			{Name: "cache", Known: true, State: "open", Filesystem: "btrfs", UUID: "u1", Drives: []api.PoolDrive{{ID: "SSD_TWO"}, {ID: "SSD ONE"}}},
			{Name: "tank", Known: true, State: "closed", Filesystem: "zfs", Drives: []api.PoolDrive{{ID: "HDD_Z1"}, {ID: "SSD_LOG", Role: "logs"}}},
			{Name: "", State: "closed", Filesystem: "xfs", Drives: []api.PoolDrive{{ID: "SSD_OTHER"}}},
		}
		return x
	}
	for _, c := range []struct {
		name, answer, says string
		do                 func(x *all)
	}{
		{"as it was", "yes", "", func(x *all) {}},
		{"nothing taken over", "yes", "", func(x *all) { x.a, x.ps = api.Array{State: "empty"}, nil }},
		{"stopped", "yes", "", func(x *all) {
			x.a.State = "stopped"
			for i := range x.a.Slots {
				x.a.Slots[i].Filesystem, x.a.Slots[i].Encrypted = "", false
			}
		}},
		{"disk added", "no", "disk 5 was added", func(x *all) { x.a.Slots = append(x.a.Slots, slot("disk 5", "NEW_1")) }},
		{"parity added", "no", "parity 2 was added", func(x *all) { x.a.Slots = append(x.a.Slots, slot("parity 2", "NEW_1")) }},
		{"disk removed", "no", "disk 4 was removed", func(x *all) { x.a.Slots = x.a.Slots[:3] }},
		{"disk replaced", "no", "disk 2 is another disk", func(x *all) { x.a.Slots[2].Disk = "NEW_1" }},
		{"two changed places", "no", "disk 1 is another disk", func(x *all) { x.a.Slots[1].Disk, x.a.Slots[2].Disk = x.a.Slots[2].Disk, x.a.Slots[1].Disk }},
		{"a size", "no", "size of parity", func(x *all) { x.a.Slots[0].Bytes++ }},
		{"disk failed", "no", "disk 1 is out of use", func(x *all) { x.a.Slots[1].Condition = "out of use" }},
		{"parity check", "no", "busy", func(x *all) { x.a.Work = &api.Work{What: "parity check"} }},
		{"erasing", "no", "hasn't ended", func(x *all) { x.a.Jobs = []api.Work{{What: "erasing"}} }},
		{"cut short", "no", "cut short", func(x *all) { x.a.Cut = "x" }},
		{"crash", "first", "parity check", func(x *all) { x.a.Unclean = true }},
		{"errors in parity", "first", "errors", func(x *all) { x.a.LastRun = &api.Check{Errors: 2} }},
		{"errors corrected", "yes", "", func(x *all) { x.a.LastRun = &api.Check{Errors: 2, Correct: true} }},
		{"disk encrypted", "first", "disk 1 to \"xfs - encrypted\"", func(x *all) { x.a.Slots[1].Encrypted = true }},
		{"disk decrypted", "first", "disk 4 to \"btrfs\"", func(x *all) { x.a.Slots[3].Encrypted = false }},
		{"pool encrypted", "first", "the pool cache to \"btrfs - encrypted\"", func(x *all) { x.ps[0].Encrypted = true }},
		{"pool drive replaced", "no", "doesn't use the drive SSD_ONE any more", func(x *all) { x.ps[0].Drives[1].ID = "NEW" }},
		{"pool drive added", "no", "has the drive NEW now", func(x *all) { x.ps[0].Drives = append(x.ps[0].Drives, api.PoolDrive{ID: "NEW"}) }},
		{"log drive removed", "no", "SSD_LOG any more", func(x *all) { x.ps[1].Drives = x.ps[1].Drives[:1] }},
		{"pool at work", "no", "cache is being changed", func(x *all) { x.ps[0].Work = "balancing" }},
		{"pool broken", "no", "cache isn't in order", func(x *all) { x.ps[0].Drives, x.ps[0].Missing = x.ps[0].Drives[:1], []string{"SSD_ONE"} }},
		{"pool renamed", "yes", "called cache there", func(x *all) { x.ps[0].Name = "fast" }},
		{"pool given up", "yes", "", func(x *all) { x.ps[0].Known = false }},
		{"its drive used for another pool", "no", "SSD_OTHER belongs to the pool new", func(x *all) { x.ps[2].Name, x.ps[2].Known = "new", true }},
		{"its drive used in the array", "no", "SSD_OTHER belongs to the array, as disk 5", func(x *all) { x.a.Slots = append(x.a.Slots, slot("disk 5", "SSD_OTHER")) }},
		{"a new ZFS pool", "yes", "was made for Unraid 7", func(x *all) {
			x.ps = append(x.ps, api.Pool{Name: "new", Known: true, Filesystem: "zfs", Drives: []api.PoolDrive{{ID: "NEW"}}})
		}},
	} {
		x := fresh()
		c.do(x)
		b := f.Compare(x.a, x.ps)
		if says := strings.Join(slices.Concat(b.Why, b.First, b.Look), "\n"); b.Answer != c.answer || !strings.Contains(says, c.says) {
			t.Errorf("%s: %+v", c.name, b)
		}
	}
	lay(t, dir, map[string]string{"config/super.dat": "broken"})
	if b := f.Compare(fresh().a, fresh().ps); b.Answer != "no" {
		t.Errorf("%+v", b)
	}
}
