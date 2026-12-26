package pool

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"arrayinspect/internal/disk"
	"arrayinspect/internal/fsprobe"
	"arrayinspect/internal/unraidcfg"
)

func drive(n int, on ...fsprobe.Info) Drive {
	d := Drive{Disk: &disk.Disk{Name: "sd" + string(rune('a'+n)), Model: "Maker Model", Serial: fmt.Sprintf("SER%04d", n)}}
	for i, x := range on {
		d.On = append(d.On, Device{Drive: d.Name, Node: part(d.Name, i+1), Info: x, Vault: x.Type == "luks"})
	}
	return d
}

func ids(ns ...int) (out []string) {
	for _, n := range ns {
		out = append(out, fmt.Sprintf("Maker_Model_SER%04d", n))
	}
	return out
}

func btr(uuid string, members uint64) fsprobe.Info {
	return fsprobe.Info{Type: "btrfs", State: fsprobe.Clean, UUID: uuid, Members: members}
}

func leaves(from, n int) (out []fsprobe.Vdev) {
	for i := range n {
		out = append(out, fsprobe.Vdev{Type: "disk", GUID: uint64(from + i)})
	}
	return out
}

func zfs(guid uint64, top uint64, tree fsprobe.Vdev, tops uint64, role string) fsprobe.Info {
	return fsprobe.Info{Type: "zfs", State: fsprobe.Clean, UUID: "77", Label: "tank",
		ZFS: &fsprobe.ZFSLabel{Pool: "tank", PoolGUID: 77, GUID: guid, TopGUID: top, Tree: tree, VdevCount: tops, Role: role}}
}

func wrote(n, members uint64) fsprobe.Info { i := btr("u", members); i.Written = n; return i }

func out(d Drive) Drive {
	for i := range d.On {
		d.On[i].Live, d.On[i].Out = true, true
	}
	return d
}

// Unraid lists drives that only start the computer as a pool. There is nothing to use.
func TestBootPool(t *testing.T) {
	d := drive(1)
	d.System = true
	cfg := []unraidcfg.Pool{{Name: "boot", DiskIDs: ids(1)}}
	if ps := Arrange([]Drive{d}, cfg); len(ps) != 0 {
		t.Error(ps)
	}
	if ps := Arrange([]Drive{drive(1)}, cfg); len(ps) != 1 {
		t.Error("a pool that is empty for another reason was left out")
	}
}

func TestArrange(t *testing.T) {
	luks := fsprobe.Info{Type: "luks", State: fsprobe.Locked, UUID: "l"}
	vault := drive(1, btr("u", 2))
	vault.On[0].Vault = true
	boot := drive(1, btr("u", 1))
	boot.On[0].Boot = true
	m := fsprobe.Vdev{Type: "mirror", Children: leaves(1, 2)}
	live := out(drive(1, btr("u", 2)))
	live.On[0].Vault, live.On[0].Out = true, false
	shut := drive(2, luks)
	shut.On[0].Vault = true
	system := drive(1)
	system.System = true
	behind := drive(1, btr("u", 1))
	behind.System, behind.On[0].Boot, behind.On[0].Node = true, true, "sdb4"
	z2 := fsprobe.Vdev{Type: "raidz", Parity: 2, Children: leaves(1, 5)}
	re := fsprobe.Vdev{Type: "mirror", Children: []fsprobe.Vdev{{Type: "disk", GUID: 1}, {Type: "replacing", Children: leaves(2, 2)}}}
	raid := func(n int) (out []Drive) {
		for i := range n {
			out = append(out, drive(i+1, zfs(uint64(i+1), 9, z2, 1, "")))
		}
		return out
	}
	xfs := fsprobe.Info{Type: "xfs", State: fsprobe.Unknown, UUID: "x"}
	dirty := btr("u", 1)
	dirty.State = fsprobe.NeedsReplay
	bad := drive(1, xfs)
	bad.Fault = errors.New("torn")
	pool := func(fs string, n ...int) []unraidcfg.Pool {
		return []unraidcfg.Pool{{Name: "tank", FSType: fs, DiskIDs: ids(n...)}}
	}
	for name, c := range map[string]struct {
		drives []Drive
		cfg    []unraidcfg.Pool
		want   string // usable, degraded, locked or stop
		says   string
	}{
		"one xfs drive":             {[]Drive{drive(1, xfs)}, pool("xfs", 1), "usable", ""},
		"the settings say auto":     {[]Drive{drive(1, xfs)}, pool("auto", 1), "usable", ""},
		"another filesystem":        {[]Drive{drive(1, xfs)}, pool("btrfs", 1), "stop", "settings say btrfs"},
		"xfs on two":                {[]Drive{drive(1, xfs), drive(2, xfs)}, pool("xfs", 1, 2), "stop", "more than one"},
		"gone":                      {[]Drive{drive(3)}, pool("xfs", 1), "stop", "none of its drives"},
		"empty":                     {[]Drive{drive(1)}, pool("xfs", 1), "stop", "no filesystem"},
		"broken table":              {[]Drive{bad}, pool("xfs", 1), "stop", "torn"},
		"btrfs mirror":              {[]Drive{drive(1, btr("u", 2)), drive(2, btr("u", 2))}, pool("btrfs", 1, 2), "usable", ""},
		"half of it":                {[]Drive{drive(1, btr("u", 2))}, pool("btrfs", 1, 2), "degraded", "SER0002"},
		"half, settings forgot it":  {[]Drive{drive(1, btr("u", 2))}, pool("btrfs", 1), "degraded", "1 of 2"},
		"mixed up":                  {[]Drive{drive(1, btr("u", 2)), drive(2, btr("v", 2))}, pool("btrfs", 1, 2), "stop", "don't belong together"},
		"an old member too many":    {[]Drive{drive(1, btr("u", 1)), drive(2, btr("u", 1))}, pool("btrfs", 1, 2), "stop", "old member"},
		"one was away":              {[]Drive{drive(1, wrote(9, 2)), drive(2, wrote(5, 2))}, pool("btrfs", 1, 2), "degraded", "SER0002"},
		"behind by a power cut":     {[]Drive{drive(1, wrote(9, 2)), drive(2, wrote(8, 2))}, pool("btrfs", 1, 2), "usable", ""},
		"replaced while away":       {[]Drive{drive(1, wrote(9, 2)), drive(2, wrote(5, 2)), drive(3, wrote(9, 2))}, pool("btrfs", 1, 3), "usable", "replaced while it was away"},
		"a newer one isn't listed":  {[]Drive{drive(1, wrote(5, 2)), drive(2, wrote(9, 2)), drive(3, wrote(5, 2))}, pool("btrfs", 1, 3), "stop", "don't list it"},
		"open without the old one":  {[]Drive{drive(1, wrote(9, 2)), out(drive(2, wrote(9, 2)))}, pool("btrfs", 1, 2), "degraded", "SER0002"},
		"one isn't in settings":     {[]Drive{drive(1, btr("u", 2)), drive(2, btr("u", 2))}, pool("btrfs", 1), "stop", "don't list it"},
		"not closed":                {[]Drive{drive(1, dirty)}, pool("btrfs", 1), "usable", "unclean"},
		"locked":                    {[]Drive{drive(1, luks), drive(2, luks)}, pool("luks:btrfs", 1, 2), "locked", ""},
		"half unlocked":             {[]Drive{vault, drive(2, luks)}, pool("luks:btrfs", 1, 2), "locked", "only some"},
		"starts a computer":         {[]Drive{boot}, pool("btrfs", 1), "usable", "never changed"},
		"zfs mirror":                {[]Drive{drive(1, zfs(1, 9, m, 1, "")), drive(2, zfs(2, 9, m, 1, ""))}, pool("zfs", 1, 2), "usable", ""},
		"half a zfs mirror":         {[]Drive{drive(1, zfs(1, 9, m, 1, ""))}, pool("zfs", 1, 2), "degraded", "SER0002"},
		"raidz2 without two":        {raid(3), pool("zfs", 1, 2, 3, 4, 5), "degraded", ""},
		"raidz2 without three":      {raid(2), pool("zfs", 1, 2, 3, 4, 5), "stop", "more than it can do without"},
		"being replaced":            {[]Drive{drive(1, zfs(1, 9, re, 1, "")), drive(2, zfs(3, 9, re, 1, ""))}, pool("zfs", 1, 2), "usable", ""},
		"the new one is gone":       {[]Drive{drive(1, zfs(1, 9, re, 1, "")), drive(2, zfs(2, 9, re, 1, ""))}, pool("zfs", 1, 2), "degraded", ""},
		"only the one being filled": {[]Drive{drive(2, zfs(3, 9, re, 1, ""))}, pool("zfs", 1, 2), "degraded", ""},
		"only a cache":              {[]Drive{drive(1, zfs(1, 9, m, 1, "cache"))}, pool("zfs", 1), "stop", "only spare or cache"},
		"a group was removed":       {[]Drive{drive(1, zfs(1, 9, m, 2, "")), drive(2, zfs(2, 9, m, 2, ""))}, pool("zfs", 1, 2), "usable", "counts 2 groups"},
		"same number twice":         {[]Drive{drive(1, xfs), drive(1, xfs)}, pool("xfs", 1), "stop", "2 connected drives"},
		"comes back still locked":   {[]Drive{live, shut}, pool("luks:btrfs", 1, 2), "degraded", "was away"},
		"Unraid's own drive":        {[]Drive{system}, pool("btrfs", 1), "stop", "Unraid starts from"},
		"behind Unraid's system":    {[]Drive{behind}, pool("btrfs", 1), "usable", "never changed"},
		"listed twice":              {[]Drive{drive(1, xfs)}, append(pool("xfs", 1), unraidcfg.Pool{Name: "other", DiskIDs: ids(1)}), "usable", ""},
	} {
		ps := Arrange(c.drives, c.cfg)
		if len(ps) == 0 {
			t.Errorf("%s: no pool", name)
			continue
		}
		p := ps[0]
		got := "stop"
		switch {
		case p.Usable():
			got = "usable"
		case len(p.Problems) > 0:
		case p.Locked:
			got = "locked"
		case p.Degraded:
			got = "degraded"
		}
		all := strings.Join(slices.Concat(p.Problems, p.Notes, p.Missing), "; ")
		if !p.Clean {
			all += " unclean"
		}
		if got != c.want || !strings.Contains(all, c.says) || !p.Listed {
			t.Errorf("%s: %s, not %s: %s\n%+v", name, got, c.want, all, p)
		}
	}
	// Extra ZFS devices have settings of their own, and may come first.
	ds := []Drive{drive(1, zfs(1, 9, m, 2, "")), drive(2, zfs(2, 9, m, 2, "")), drive(3, zfs(5, 5, fsprobe.Vdev{Type: "disk", GUID: 5}, 2, ""))}
	ps := Arrange(ds, append([]unraidcfg.Pool{{Name: "tank~special", DiskIDs: ids(3)}, {Name: "tank~cache", DiskIDs: ids(4)}, {Name: "tank~logs"}}, pool("zfs", 1, 2)...))
	if len(ps) != 1 || !ps[0].Usable() || len(ps[0].Devices) != 3 || ps[0].Devices[2].Role != "special" || !strings.Contains(strings.Join(ps[0].Notes, " "), "don't need it") {
		t.Errorf("%+v", ps)
	}
	if ps = Arrange(ds, pool("zfs", 1, 2)); ps[0].Usable() { // nobody said that the third one belongs to it
		t.Errorf("%+v", ps)
	}
	short := fsprobe.Info{Type: "zfs", State: fsprobe.Clean, UUID: "0", ZFS: &fsprobe.ZFSLabel{GUID: 8, State: 4, Role: "cache"}}
	ps = Arrange([]Drive{drive(1, short), drive(2, zfs(1, 9, m, 1, "")), drive(3, zfs(2, 9, m, 1, ""))}, append([]unraidcfg.Pool{{Name: "tank~cache", DiskIDs: ids(1)}}, pool("zfs", 2, 3)...))
	if len(ps) != 1 || !ps[0].Usable() || ps[0].UUID != "77" {
		t.Errorf("%+v", ps)
	}
	// Pools that no settings know are shown, but not mixed with others.
	ps = Arrange([]Drive{drive(1, xfs), drive(2, btr("u", 2)), drive(3, btr("u", 2)), drive(4, luks), drive(5, luks)}, pool("xfs", 1))
	if len(ps) != 4 || ps[1].Listed || len(ps[1].Devices) != 2 || !ps[2].Locked || !ps[3].Locked {
		t.Errorf("%+v", ps)
	}
	if part("nvme0n1", 2) != "nvme0n1p2" || part("sdb", 1) != "sdb1" {
		t.Error("partition names")
	}
}

// A drive of a ZFS pool whose label can't be read, as when it goes away while it is read,
// is reported and left out, and doesn't stop the storage service.
func TestGroupsWithoutLabel(t *testing.T) {
	m := fsprobe.Vdev{Type: "mirror", GUID: 10, Children: leaves(1, 2)}
	p := &Pool{FS: "zfs"}
	p.groups([]Device{{ID: "gone", Info: fsprobe.Info{Type: "zfs", State: fsprobe.Damaged}}, {ID: "here", Info: zfs(1, 10, m, 1, "")}})
	if !p.Degraded {
		t.Error("one of two in a mirror is there, so the pool should be degraded:", p.Problems, p.Missing)
	}
}

// The kind of a ZFS pool is on its drives, also if the settings don't say it.
func TestKind(t *testing.T) {
	group := func(typ string, parity uint64, from, n int) fsprobe.Vdev {
		return fsprobe.Vdev{Type: typ, Parity: parity, GUID: uint64(from + 100), Children: leaves(from, n)}
	}
	z1, z2, two, more := group("raidz", 1, 1, 4), group("raidz", 2, 1, 4), group("mirror", 0, 1, 2), group("mirror", 0, 3, 2)
	alone := func(n uint64) fsprobe.Vdev { return fsprobe.Vdev{Type: "disk", GUID: n} }
	for name, x := range map[string]struct {
		trees []fsprobe.Vdev
		says  string
		want  string
	}{
		"raidz1":          {[]fsprobe.Vdev{z1, z1, z1, z1}, "", "raidz1"},
		"raidz2":          {[]fsprobe.Vdev{z2, z2, z2, z2}, "", "raidz2"},
		"one is missing":  {[]fsprobe.Vdev{z1, z1, z1}, "", "raidz1"},
		"mirror":          {[]fsprobe.Vdev{two, two}, "", "mirror"},
		"two mirrors":     {[]fsprobe.Vdev{two, two, more, more}, "", "mirror"},
		"alone":           {[]fsprobe.Vdev{alone(1)}, "", ""},
		"striped":         {[]fsprobe.Vdev{alone(1), alone(2)}, "", ""},
		"mirror and disk": {[]fsprobe.Vdev{two, two, alone(3)}, "", ""},
		"settings say it": {[]fsprobe.Vdev{z1, z1, z1, z1}, "raidz1", "raidz1"},
	} {
		var ds []Drive
		var ns []int
		tops := map[uint64]bool{}
		for _, v := range x.trees {
			tops[v.GUID] = true
		}
		for i, v := range x.trees {
			ds, ns = append(ds, drive(i+1, zfs(uint64(i+1), v.GUID, v, uint64(len(tops)), ""))), append(ns, i+1)
		}
		ps := Arrange(ds, []unraidcfg.Pool{{Name: "tank", FSType: "zfs", Profile: x.says, UUID: "77", DiskIDs: ids(ns...)}})
		if len(ps) != 1 || ps[0].Profile != x.want {
			t.Errorf("%s: want %q, got %+v", name, x.want, ps)
		}
	}
}
