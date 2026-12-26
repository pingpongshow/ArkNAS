// Package pool looks after storage pools: the drives outside the parity array that
// keep applications and new files.
package pool

import (
	"fmt"
	"slices"
	"strings"

	"arrayinspect/internal/disk"
	"arrayinspect/internal/fsprobe"
	"arrayinspect/internal/match"
	"arrayinspect/internal/recrypt"
	"arrayinspect/internal/unraidcfg"
)

// Device is one partition of a pool.
type Device struct {
	Drive string       // the kernel's name, such as "sdb"
	Node  string       // the partition, such as "sdb1" or "nvme0n1p1"
	ID    string       // the name in Unraid's settings, or model and serial number
	Bytes int64        // size of the partition
	Info  fsprobe.Info // what is on it; for an encrypted one, what is inside once that is known
	Vault bool         // encrypted
	Tail  bool         // and its header is at the end, because the encryption is being taken away
	Role  string       // "" for data, or "logs", "special", "dedup", "cache" or "spares"
	Boot  bool         // the drive also holds a system to start from, which must stay as it is
	// Live means that its Btrfs filesystem is open, and Out that the device isn't used then.
	Live, Out bool
}

// Pool is a set of devices that belong together.
type Pool struct {
	Name    string // its folder is /mnt/NAME
	Listed  bool   // the settings know it. The others were only found on drives
	FS      string // "xfs", "btrfs", "zfs", "ext4", or "" if it isn't known
	Profile string // as the settings say, such as "raid1"
	UUID    string // of the filesystem, or the ZFS pool's ID
	Vault   bool   // encrypted
	Locked  bool   // and not unlocked yet
	Clean   bool   // it was closed properly
	Devices []Device
	Missing []string // drives that should be there
	// Old are those of them that are connected, but were away while the pool was written to.
	// What is on them is out of date.
	Old []string
	// Degraded means that devices are missing, but the others may be enough to read it.
	Degraded bool
	Problems []string // each of these forbids using it
	Notes    []string
}

// Usable reports whether the pool can be opened with every device in its place.
func (p *Pool) Usable() bool { return len(p.Problems) == 0 && !p.Degraded && !p.Locked }

func (p *Pool) stop(f string, a ...any) { p.Problems = append(p.Problems, fmt.Sprintf(f, a...)) }
func (p *Pool) note(f string, a ...any) { p.Notes = append(p.Notes, fmt.Sprintf(f, a...)) }

// part is the kernel's name of a partition.
func part(drive string, n int) string {
	if c := drive[len(drive)-1]; c >= '0' && c <= '9' {
		return fmt.Sprintf("%sp%d", drive, n)
	}
	return fmt.Sprintf("%s%d", drive, n)
}

// pooled reports whether a filesystem could be a pool's. A FAT filesystem is for
// starting a computer.
func pooled(i fsprobe.Info) bool {
	return slices.Contains([]string{"xfs", "btrfs", "zfs", "ext4", "luks", "reiserfs"}, i.Type)
}

// Drive is a drive and what was found on it.
type Drive struct {
	*disk.Disk
	On    []Device
	Fault error
	// System means that Unraid starts from this drive. Only what is behind that is a pool's.
	System bool
}

// Scan reads what is on every partition of the drives, which must be open. inside
// tells what an unlocked partition holds, or nil.
func Scan(ds []*disk.Disk, inside func(node string) *fsprobe.Info) (out []Drive) {
	for _, d := range ds {
		x := Drive{Disk: d}
		x.On, x.Fault = scan(d, inside)
		x.System = d.Table.Unraid()
		out = append(out, x)
	}
	return out
}

func scan(d *disk.Disk, inside func(node string) *fsprobe.Info) (out []Device, err error) {
	if d.R == nil {
		return nil, fmt.Errorf("the drive can't be read")
	}
	if d.TableErr != nil {
		return nil, fmt.Errorf("its partition table is damaged: %w", d.TableErr)
	}
	boot := false
	for _, p := range d.Table.Parts {
		if d.Table.Unraid() && p.Number < 4 { // its own ZFS pool is in there, and nobody else may open that
			boot = true
			continue
		}
		i, err := fsprobe.Probe(d.Section(p), p.Bytes)
		if err != nil {
			return nil, err
		}
		boot = boot || i.Type == "vfat" || p.Starts
		x := Device{Drive: d.Name, Node: part(d.Name, p.Number), Bytes: p.Bytes}
		// What is at the start looks like a filesystem then, but only a part of it can be read.
		// Once that has ended, it's still used through the kernel's mapping until it's closed.
		if s := recrypt.Look(d.Section(p), p.Bytes); s.Keyless && !s.Tail && i.Type == "luks" && inside(x.Node) == nil {
			continue // the drive was just being erased when the power failed
		} else if s.Tail && (s.Moving || inside(x.Node) != nil) {
			x.Tail, i = true, fsprobe.Info{Type: "luks", State: fsprobe.Locked, Detail: "Its encryption is being taken away. It must be unlocked before the filesystem inside can be checked."}
		}
		if !pooled(i) {
			continue
		}
		x.Info = i
		if i.Type == "luks" && i.State != fsprobe.Unsupported {
			x.Vault = true
			if in := inside(x.Node); in != nil {
				x.Info = *in
			}
		}
		out = append(out, x)
	}
	for k := range out {
		out[k].Boot = boot
	}
	return out, nil
}

// key says which devices belong together, by their own labels.
func key(i fsprobe.Info) string {
	if i.UUID == "" || i.Type == "luks" {
		return ""
	}
	return i.Type + " " + i.UUID
}

// Arrange finds every pool. cfg are the pools of Unraid's settings, or of our own.
// The settings and the drives' own labels have to agree, or the pool gets a problem.
func Arrange(drives []Drive, cfg []unraidcfg.Pool) []Pool {
	var ds []*disk.Disk
	by := map[*disk.Disk]Drive{}
	for _, d := range drives {
		ds = append(ds, d.Disk)
		by[d.Disk] = d
	}
	used := map[string]string{} // node → pool
	claimed := map[string]string{}
	var out []Pool
	for _, c := range join(cfg) {
		p := Pool{Name: c.Name, Listed: true, FS: plain(c.FSType), Profile: c.Profile, UUID: c.UUID, Vault: strings.HasPrefix(c.FSType, "luks:")}
		for _, m := range c.members {
			f := match.Find(m.id, ds)
			if len(f) != 1 {
				if len(f) > 1 {
					p.stop("%d connected drives have the number %s", len(f), m.id)
				}
				if m.role == "cache" || m.role == "spares" {
					p.note("its %s drive %s is missing. The files don't need it", strings.TrimSuffix(m.role, "s"), m.id)
				} else {
					p.Missing = append(p.Missing, m.id)
				}
				continue
			}
			d := by[f[0]]
			if old := claimed[d.Name]; old != "" {
				p.stop("the settings list the drive %s twice, also for %s", m.id, old)
				continue
			}
			claimed[d.Name] = p.Name
			if err := d.Fault; err != nil {
				p.stop("%s: %v", m.id, err)
				continue
			}
			xs := d.On
			if len(xs) == 0 && d.System {
				p.stop("Unraid starts from %s. Nothing else was found on that drive", m.id)
				continue
			}
			if len(xs) == 0 {
				p.stop("no filesystem was found on %s", m.id)
				continue
			}
			x := xs[0]
			if len(xs) > 1 { // take the one that the settings mean, if they say so
				if i := slices.IndexFunc(xs, func(x Device) bool { return p.UUID != "" && x.Info.UUID == p.UUID }); i >= 0 {
					x = xs[i]
				} else {
					p.note("%s has %d partitions with a filesystem. %s is used", m.id, len(xs), x.Node)
				}
			}
			x.ID, x.Role = m.id, m.role
			used[x.Node] = p.Name
			p.Devices = append(p.Devices, x)
		}
		p.behind()
		// Unraid lists drives that only start the computer as a pool named "boot".
		if c.Name == "boot" && len(p.Devices) == 0 && !slices.ContainsFunc(c.members, func(m member) bool {
			f := match.Find(m.id, ds)
			return len(f) == 1 && !by[f[0]].System
		}) {
			continue
		}
		out = append(out, p)
	}
	// What is left belongs to pools that the settings don't know.
	extra := map[string]*Pool{}
	var order []string
	for _, d := range drives {
		for _, x := range d.On {
			if used[x.Node] != "" {
				continue
			}
			x.ID = strings.Join(strings.Fields(d.Model+" "+d.Serial), "_")
			k := key(x.Info)
			if i := slices.IndexFunc(out, func(p Pool) bool {
				return k != "" && slices.ContainsFunc(p.Devices, func(y Device) bool { return key(y.Info) == k })
			}); i >= 0 {
				out[i].alien(x)
				continue
			}
			if k == "" {
				k = x.Node // a locked drive says nothing about others
			}
			if extra[k] == nil {
				extra[k] = &Pool{Name: x.Info.Label, Vault: x.Vault}
				order = append(order, k)
			}
			extra[k].Devices = append(extra[k].Devices, x)
		}
	}
	for _, k := range order {
		out = append(out, *extra[k])
	}
	for i := range out {
		if p := &out[i]; p.Profile == "" { // settings from Unraid may not say it
			p.Profile = p.kind()
		}
		out[i].check()
	}
	return out
}

// kind is how a ZFS pool protects its files, as its drives say: "mirror", "raidz1" and so on.
// It's empty for a single drive, for several without protection, and for groups that differ.
func (p *Pool) kind() (kind string) {
	for i, d := range p.data() {
		z := d.Info.ZFS
		if z == nil {
			return ""
		}
		k := ""
		switch z.Tree.Type {
		case "mirror":
			k = "mirror"
		case "raidz":
			k = fmt.Sprintf("raidz%d", max(z.Tree.Parity, 1))
		}
		if k == "" || i > 0 && k != kind {
			return ""
		}
		kind = k
	}
	return kind
}

type member struct{ id, role string }

type listed struct {
	unraidcfg.Pool
	members []member
}

// join puts the extra devices of ZFS pools with their pool. Unraid keeps them in
// settings of their own, named POOL~ROLE.
func join(cfg []unraidcfg.Pool) (out []*listed) {
	at := map[string]*listed{}
	for _, c := range cfg {
		if !strings.Contains(c.Name, "~") {
			l := &listed{Pool: c}
			for _, id := range c.DiskIDs {
				l.members = append(l.members, member{id, ""})
			}
			if len(l.members) > 0 {
				out, at[c.Name] = append(out, l), l
			}
		}
	}
	for _, c := range cfg {
		root, role, extra := strings.Cut(c.Name, "~")
		if !extra {
			continue
		}
		l := at[root]
		if l == nil {
			if len(c.DiskIDs) == 0 {
				continue
			}
			l = &listed{Pool: unraidcfg.Pool{Name: root, FSType: c.FSType}}
			out, at[root] = append(out, l), l
		}
		for _, id := range c.DiskIDs {
			l.members = append(l.members, member{id, role})
		}
	}
	return out
}

// plain takes away what Unraid writes in front or behind the filesystem's name.
func plain(fs string) string {
	fs = strings.TrimPrefix(fs, "luks:")
	if fs == "auto" {
		return ""
	}
	return fs
}

// newest is the latest state that any device of a Btrfs pool has.
func (p *Pool) newest() (n uint64) {
	for _, d := range p.Devices {
		if d.Info.Type == "btrfs" && d.Info.State != fsprobe.Damaged {
			n = max(n, d.Info.Written)
		}
	}
	return n
}

// old reports whether a device was away while the others were written to. After a power
// cut one may be behind by one state, which does no harm.
func (d *Device) old(newest uint64) bool {
	if d.Live { // an open pool changes while it's being read
		return d.Out
	}
	return d.Info.Type == "btrfs" && d.Info.Written+1 < newest
}

// behind takes out the Btrfs devices with old contents. Btrfs itself would use them: it
// notices most old blocks by their checksums, but those of files without checksums,
// such as disks of virtual machines, would be mixed with the new ones.
func (p *Pool) behind() {
	n := p.newest()
	away := func(d Device) {
		p.Missing, p.Old = append(p.Missing, d.ID), append(p.Old, d.ID)
		p.note("%s was away while the pool was written to, so what is on it is out of date. It isn't used. Replace it with another drive, or with itself", d.ID)
	}
	if slices.ContainsFunc(p.Devices, func(d Device) bool { return d.Live }) {
		// The pool is open, so a drive that is still locked isn't used by it.
		p.Devices = slices.DeleteFunc(p.Devices, func(d Device) bool {
			if !d.Vault || d.Info.Type != "luks" {
				return false
			}
			away(d)
			return true
		})
	}
	if len(p.Devices) < 2 || slices.ContainsFunc(p.Devices, func(d Device) bool { return d.Info.Type != "btrfs" || key(d.Info) != key(p.Devices[0].Info) }) {
		return
	}
	p.Devices = slices.DeleteFunc(p.Devices, func(d Device) bool {
		if !d.old(n) {
			return false
		}
		away(d)
		return true
	})
}

// alien is a drive that isn't in the settings, but whose label says that it belongs here.
func (p *Pool) alien(x Device) {
	if z := x.Info.ZFS; z != nil && z.Role == "" {
		in := false
		for _, d := range p.Devices {
			in = in || d.Info.ZFS != nil && slices.Contains(d.Info.ZFS.Tree.Leaves(), z.GUID)
		}
		var txg uint64
		for _, d := range p.Devices {
			if y := d.Info.ZFS; y != nil && y.Role == "" {
				txg = max(txg, y.Txg)
			}
		}
		if !in && (z.State > 1 || z.Txg < txg) { // it was taken out of the pool properly, or replaced while it was away
			return
		}
	}
	if x.old(p.newest()) && !slices.Contains(p.Old, x.ID) {
		p.note("%s was replaced while it was away. What is on it is out of date, and it isn't used", x.ID)
		return
	}
	p.stop("the label of %s (%s) says that it belongs to this pool too, but the settings don't list it. It may be an old member, or the settings are out of date", x.ID, x.Node)
}

// check compares the devices with each other and with the settings.
func (p *Pool) check() {
	if len(p.Devices) == 0 {
		p.stop("none of its drives was found")
		return
	}
	var open []Device
	for _, d := range p.Devices {
		p.Vault = p.Vault || d.Vault
		if d.Boot {
			p.note("%s also holds a system to start from. That part is never changed", d.ID)
		}
		if d.Info.Type == "luks" && d.Vault {
			p.Locked = true
			continue
		}
		open = append(open, d)
	}
	if p.Locked && len(open) > 0 {
		p.note("only some of its drives are unlocked")
	}
	p.lost()
	if len(open) == 0 {
		return
	}
	// Judge by a device with files, if there is one.
	slices.SortStableFunc(open, func(a, b Device) int {
		switch x, y := helper(a.Info), helper(b.Info); {
		case x == y:
			return 0
		case y:
			return -1
		}
		return 1
	})
	first := open[0].Info
	if p.FS != "" && p.FS != first.Type {
		p.stop("the settings say %s, but %s was found", p.FS, first.Type)
	}
	if p.Listed && p.UUID != "" && p.UUID != first.UUID {
		p.stop("the drives hold another pool than the settings say")
	}
	p.FS, p.UUID, p.Clean = first.Type, first.UUID, true
	for _, d := range open {
		i := d.Info
		if helper(i) {
			continue // its label doesn't name the pool
		}
		if key(i) != key(first) {
			p.stop("the drives don't belong together: %s holds %s, and %s holds %s", open[0].ID, name(first), d.ID, name(i))
			return
		}
		switch i.State {
		case fsprobe.Damaged, fsprobe.Unsupported, fsprobe.Empty:
			p.stop("%s: %s", d.ID, strings.TrimSuffix(i.Detail, "."))
		case fsprobe.NeedsReplay:
			p.Clean = false
		}
		for _, n := range i.Notes {
			p.note("%s", strings.TrimSuffix(n, "."))
		}
	}
	switch p.FS {
	case "zfs":
		if !p.Locked {
			p.groups(open)
		}
	case "btrfs":
		n, filling := int(first.Members), 0
		for _, d := range open {
			if d.Info.Number == 0 && len(open) > 1 {
				filling++ // it takes another one's place, and isn't counted yet
			}
		}
		if filling == len(open) {
			filling = 0
		}
		open = open[filling:] // only their number matters from here on
		if !p.Locked && n > len(open) {
			if len(p.Missing) == 0 {
				p.Missing = append(p.Missing, fmt.Sprintf("%d of %d Btrfs devices", n-len(open), n))
			}
			p.Degraded = true
		} else if !p.Locked && n < len(open) {
			p.stop("Btrfs knows %d devices, but %d drives have its label. One of them may be an old member", n, len(open))
		}
	default:
		if len(p.Devices) > 1 {
			p.stop("%s can't use more than one drive", p.FS)
		}
	}
}

// helper reports whether a ZFS device only speeds things up or waits for another to fail.
func helper(i fsprobe.Info) bool { return i.ZFS != nil && i.ZFS.Role != "" }

func name(i fsprobe.Info) string {
	if i.Type == "" {
		return "nothing that is recognised"
	}
	if i.Label != "" {
		return fmt.Sprintf("%s named %q", i.Type, i.Label)
	}
	return i.Type + " with another ID"
}

func (p *Pool) lost() {
	if len(p.Missing) > 0 {
		p.Degraded = true
		if len(p.Devices) > 0 && slices.Contains([]string{"xfs", "ext4"}, p.Devices[0].Info.Type) {
			p.Degraded = false
			p.stop("a drive is missing")
		}
	}
}

// groups checks that enough of every group of a ZFS pool is there. Each device's
// label describes only its own group.
func (p *Pool) groups(open []Device) {
	have, tops := map[uint64]bool{}, map[uint64]fsprobe.Vdev{}
	var newest *fsprobe.ZFSLabel
	for _, d := range open {
		z := d.Info.ZFS
		if z == nil {
			continue // no ZFS label could be read, as from a drive that went away while it was read; it was reported above
		}
		have[z.GUID] = true
		if z.Role != "" {
			continue // spares and caches aren't needed
		}
		tops[z.TopGUID] = z.Tree
		if newest == nil || z.Txg > newest.Txg {
			newest = z
		}
	}
	if newest == nil {
		p.stop("only spare or cache devices were found")
		return
	}
	// Groups that were removed properly are still counted, so this proves nothing. ZFS
	// refuses to open the pool if one is really missing.
	if n := int(newest.VdevCount); len(tops) < n {
		p.note("ZFS counts %d groups of drives, and %d were found", n, len(tops))
	}
	missing := 0
	for _, t := range tops {
		missing += lacking(t, have)
		if !alive(t, have) {
			p.Degraded = false
			p.stop("one group of drives (%s) has lost more than it can do without", t.Type)
		}
	}
	if missing > 0 && len(p.Problems) == 0 {
		p.Degraded = true
		if len(p.Missing) == 0 {
			p.Missing = append(p.Missing, fmt.Sprintf("%d ZFS devices", missing))
		}
	}
	if newest.Pool != p.Name && p.Listed {
		p.note("ZFS calls this pool %q", newest.Pool)
	}
}

// lacking counts the drives that aren't there. While ZFS fills a drive in another one's
// place, it still lists that other one, which may be gone for good: nobody can bring it
// back, so it isn't missing.
func lacking(v fsprobe.Vdev, have map[uint64]bool) (n int) {
	if len(v.Children) == 0 {
		if have[v.GUID] {
			return 0
		}
		return 1
	}
	for _, c := range v.Children {
		n += lacking(c, have)
	}
	if v.Type == "replacing" && n > 0 && lacking(v.Children[len(v.Children)-1], have) == 0 {
		return 0
	}
	return n
}

// alive reports whether enough of a group is there to read everything in it.
func alive(v fsprobe.Vdev, have map[uint64]bool) bool {
	if len(v.Children) == 0 {
		return have[v.GUID]
	}
	good := 0
	for _, c := range v.Children {
		if alive(c, have) {
			good++
		}
	}
	switch v.Type {
	case "mirror", "replacing", "spare":
		return good > 0
	}
	return good >= len(v.Children)-int(v.Parity) // raidz and draid
}

// zpool is its own name, which may differ from the settings.
func zpool(p *Pool) string {
	for _, d := range p.Devices {
		if z := d.Info.ZFS; z != nil && z.Pool != "" {
			return z.Pool
		}
	}
	return p.Name
}
