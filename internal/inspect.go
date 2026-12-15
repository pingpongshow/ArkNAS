// Package internal ties the individual checks together.
package internal

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"arrayinspect/internal/disk"
	"arrayinspect/internal/fsprobe"
	"arrayinspect/internal/match"
	"arrayinspect/internal/parity"
	"arrayinspect/internal/parttable"
	"arrayinspect/internal/report"
	"arrayinspect/internal/superblock"
	"arrayinspect/internal/unraidcfg"
)

type Options struct {
	ConfigDir string
	Super     string // defaults to super.dat in ConfigDir
	Disks     []*disk.Disk
	Live      bool // real drives, so outside tools can be used on them
	Samples   int
	Redact    bool
	Progress  func(done, total int)
	ParityRun *parity.Result // reuse a result instead of reading again
	ParityErr error
}

type names struct {
	on  bool
	m   map[string]string
	cnt map[string]int
}

// hide swaps a private name for a numbered one, consistently within a report.
func (n *names) hide(kind, s string) string {
	if !n.on || s == "" {
		return s
	}
	k := kind + "\x00" + s
	if n.m[k] == "" {
		n.cnt[kind]++
		n.m[k] = fmt.Sprintf("%s %d", kind, n.cnt[kind])
	}
	return n.m[k]
}

type run struct {
	o    *Options
	r    *report.Report
	n    names
	used map[*disk.Disk]bool
}

// Run performs every check. It opens drives for reading only.
func Run(o *Options) *report.Report {
	x := &run{o: o, used: map[*disk.Disk]bool{}, n: names{o.Redact, map[string]string{}, map[string]int{}},
		r: &report.Report{Created: time.Now(), Tool: "Array inspector, development version", Redacted: o.Redact}}
	r := x.r

	var cfg *unraidcfg.Config
	if o.ConfigDir != "" {
		c, err := unraidcfg.Read(o.ConfigDir)
		if err != nil {
			r.Add(report.Stop, "settings", "Unraid's settings couldn't be read", errText(o, err), "Copy the config folder from the Unraid stick again.")
		} else {
			cfg = c
			if o.Super == "" {
				o.Super = filepath.Join(c.Dir, "super.dat")
			}
		}
	}
	for _, d := range o.Disks {
		if d.R == nil {
			if err := d.Open(); err != nil {
				r.Add(report.Warn, "disks", "A drive couldn't be opened: "+x.n.hide("drive", d.Name), errText(o, err), "Check that you're running as root, and check the cable.")
			}
		}
	}

	hasArray := x.array(cfg)
	pools := 0
	if cfg != nil {
		for _, p := range cfg.Pools {
			if len(p.DiskIDs) > 0 {
				pools++
				x.pool(p)
			}
		}
		x.settings(cfg, hasArray)
	}
	if !hasArray && pools == 0 {
		r.Add(report.Stop, "array", "No array or pool was found", "Neither the array file nor the pool settings list any disks.", "Check that this is the right Unraid stick.")
	}
	for _, d := range o.Disks {
		if !x.used[d] && d.R != nil && d.Transport != "usb" {
			x.row("not used by Unraid", d, "", "Will be left alone", report.Note)
		}
	}
	r.Finish()
	return r
}

func errText(o *Options, err error) string {
	if o.Redact {
		return "Details are in the private copy."
	}
	return err.Error()
}

func (x *run) row(role string, d *disk.Disk, fs, state string, l report.Level) {
	row := report.DiskRow{Role: role, Filesystem: fs, State: state, Level: l, Model: "Drive not found"}
	if d != nil {
		row.Model, row.Serial, row.Size = d.Model, d.Serial, report.Size(d.Bytes)
		if x.o.Redact {
			row.Serial = ""
		}
	}
	x.r.Disks = append(x.r.Disks, row)
}

func (x *run) array(cfg *unraidcfg.Config) bool {
	o, r := x.o, x.r
	if o.Super == "" {
		return false
	}
	b, err := os.ReadFile(o.Super)
	if os.IsNotExist(err) {
		r.Add(report.Note, "array", "There is no array file", "That's normal for a server that uses only pools.", "")
		return false
	}
	var sb *superblock.Superblock
	if err == nil {
		sb, err = superblock.Parse(b)
	}
	if err != nil {
		r.Add(report.Stop, "array", "The array file can't be trusted", err.Error(), "Start the array in Unraid, stop it, then copy the file again.")
		return true
	}
	if len(sb.Assigned()) == 0 {
		r.Add(report.Note, "array", "This server has no parity array", "The array file is valid and lists no disks. Everything is stored in pools.", "")
		return false
	}
	if sb.Clean {
		r.Add(report.OK, "array", "The array was stopped cleanly", "", "")
	} else {
		r.Add(report.Warn, "array", "The array is running or wasn't stopped cleanly", "Parity may be slightly out of date.", "Stop the array in Unraid. If it lost power, run a parity check too.")
	}
	if sb.SyncErrors > 0 {
		r.Add(report.Warn, "array", fmt.Sprintf("The last parity check found %d errors", sb.SyncErrors), "", "Run another parity check in Unraid and find the cause before moving.")
	}

	slots := match.Array(sb, o.Disks)
	good := true
	var data []parity.Column
	var p, q *parity.Column
	for i := range slots {
		s := &slots[i]
		lvl, state, fs := report.OK, "Good", ""
		if s.Drive != nil {
			x.used[s.Drive] = true
		}
		if len(s.Errors) > 0 {
			good, lvl, state = false, report.Stop, "Problem"
			r.Add(report.Stop, "array", "Problem with "+s.Name(), strings.Join(s.Errors, "; ")+".", fixFor(s))
		} else if s.Parity() {
			fs = "parity"
		} else {
			part := parttable.Part{Number: 1, Start: s.Start, Bytes: s.Bytes}
			info, err := fsprobe.Probe(s.Drive.Section(part), s.Bytes)
			if err != nil {
				info = fsprobe.Info{State: fsprobe.Damaged, Detail: err.Error()}
			}
			x.logCheck(&info, s.Drive, part)
			fs = info.Type
			lvl, state = x.filesystem(s.Name(), info)
		}
		x.row(s.Name(), s.Drive, fs, state, lvl)
		if s.Drive != nil && len(s.Errors) == 0 {
			c := parity.Column{Name: s.Name(), Index: s.Slot - 1, Bytes: s.Bytes, R: s.Drive.Section(parttable.Part{Start: s.Start, Bytes: s.Bytes})}
			switch s.Slot {
			case superblock.SlotP:
				p = &c
			case superblock.SlotQ:
				q = &c
			default:
				data = append(data, c)
			}
		}
	}
	if good {
		r.Add(report.OK, "array", fmt.Sprintf("All %d array disks were found, with the right sizes", len(slots)), "", "")
	}
	switch {
	case !good:
		r.Add(report.Note, "parity", "Parity wasn't tested", "Every array disk must be present and the right size first.", "")
	case p == nil && q == nil:
		r.Add(report.Warn, "parity", "This array has no parity disk", "The data can still be moved, but a failed disk can't be rebuilt, and the disk layout can't be cross-checked.", "")
	default:
		x.parity(data, p, q)
	}
	return true
}

func fixFor(s *match.Slot) string {
	if !s.Healthy() {
		return "In Unraid, finish the rebuild or replace the disk, then run this check again."
	}
	return "Check the cable and that the right drive is fitted, then run this check again."
}

func (x *run) parity(data []parity.Column, p, q *parity.Column) {
	o, r := x.o, x.r
	if o.ParityRun == nil && o.ParityErr == nil {
		res, err := parity.Check(data, p, q, o.Samples, 64<<10, o.Progress)
		o.ParityRun, o.ParityErr = &res, err
	}
	if o.ParityErr != nil {
		r.Add(report.Stop, "parity", "Parity couldn't be tested", o.ParityErr.Error(), "Check disk health in Unraid.")
		return
	}
	v, why := o.ParityRun.Judge()
	switch v {
	case parity.Proven:
		which := "Parity matches"
		if p != nil && q != nil {
			which = "Both parity disks match"
		}
		r.Add(report.OK, "parity", which+" the data disks", why, "")
	case parity.Stale:
		r.Add(report.Warn, "parity", "Parity is out of date in places", why, "Run a parity check with corrections in Unraid first.")
	case parity.TooFew:
		r.Add(report.Warn, "parity", "Parity matches, but there's little data to compare", why, "This is expected on a new or nearly empty array.")
	case parity.Wrong:
		r.Add(report.Stop, "parity", "Parity doesn't match the data disks", why, "Don't move this server. Check the disk order in Unraid, then run a parity check without corrections.")
	}
}

func (x *run) filesystem(name string, i fsprobe.Info) (report.Level, string) {
	r := x.r
	for _, n := range i.Notes {
		r.Add(report.Note, "filesystem", name+": older format", n, "")
	}
	kind := strings.ToUpper(i.Type)
	switch i.State {
	case fsprobe.Clean:
		r.Add(report.OK, "filesystem", name+": "+kind+" is supported and was closed cleanly", "", "")
		return report.OK, "Good"
	case fsprobe.NeedsReplay:
		r.Add(report.Warn, "filesystem", name+": wasn't closed cleanly", i.Detail, "Stop the array in Unraid, then run this check again.")
		return report.Warn, "Not closed cleanly"
	case fsprobe.Unknown:
		r.Add(report.Note, "filesystem", name+": "+kind+" is supported", i.Detail, "")
		return report.Note, "Supported"
	case fsprobe.Locked:
		r.Add(report.Warn, "filesystem", name+": encrypted", i.Detail, "Have your passphrase or key file ready. The encryption itself is supported.")
		return report.Warn, "Locked"
	case fsprobe.Unsupported:
		r.Add(report.Stop, "filesystem", name+": not supported", i.Detail, "Copy the data to a supported filesystem in Unraid first.")
		return report.Stop, "Not supported"
	case fsprobe.Empty:
		r.Add(report.Warn, "filesystem", name+": not formatted", i.Detail, "If you expected files here, don't continue. Check this disk in Unraid.")
		return report.Warn, "Empty"
	}
	r.Add(report.Stop, "filesystem", name+": damaged", i.Detail, "Repair or restore this disk in Unraid first.")
	return report.Stop, "Damaged"
}

// logCheck asks xfs_logprint whether an XFS disk was closed cleanly. The tool
// only reads.
func (x *run) logCheck(i *fsprobe.Info, d *disk.Disk, p parttable.Part) {
	if i.Type != "xfs" || i.State != fsprobe.Unknown || !x.o.Live {
		return
	}
	dev := d.Path
	if c := dev[len(dev)-1]; c >= '0' && c <= '9' {
		dev += "p"
	}
	out, err := exec.Command("xfs_logprint", "-t", fmt.Sprintf("%s%d", dev, p.Number)).CombinedOutput()
	switch {
	case strings.Contains(string(out), "<CLEAN>"):
		i.State, i.Detail = fsprobe.Clean, ""
	case strings.Contains(string(out), "<DIRTY>"):
		i.State, i.Detail = fsprobe.NeedsReplay, "It wasn't shut down cleanly, or it's in use now."
	case err != nil && !strings.Contains(err.Error(), "not found"):
		i.Notes = append(i.Notes, "The XFS log couldn't be read by xfs_logprint.")
	}
}

func (x *run) pool(p unraidcfg.Pool) {
	r, o := x.r, x.o
	name := "Pool " + x.n.hide("pool", p.Name)
	if o.Redact {
		name = strings.Replace(name, "Pool pool", "Pool", 1)
	}
	stop := func(title, detail, action string) { r.Add(report.Stop, "pool", name+": "+title, detail, action) }
	type member struct {
		d *disk.Disk
		i fsprobe.Info
	}
	var ms []member
	missing := 0
	for _, id := range p.DiskIDs {
		f := match.Find(id, o.Disks)
		if len(f) != 1 || f[0].R == nil {
			missing++
			x.row(name, nil, p.FSType, "Not found", report.Stop)
			continue
		}
		d := f[0]
		x.used[d] = true
		var best fsprobe.Info
		for _, pt := range d.Table.Parts { // internal boot adds partitions, so check them all
			if i, err := fsprobe.Probe(d.Section(pt), pt.Bytes); err == nil && i.Type != "" && i.Type != "vfat" {
				x.logCheck(&i, d, pt)
				best = i
				break
			}
		}
		if best.Type == "" {
			best = fsprobe.Info{State: fsprobe.Damaged, Detail: "No filesystem was found on one of its drives."}
		}
		ms = append(ms, member{d, best})
	}
	if missing > 0 {
		stop("drive not found", fmt.Sprintf("%d of its %d drives couldn't be identified.", missing, len(p.DiskIDs)), "Check cables and that every drive is fitted.")
	}
	if len(ms) == 0 {
		return
	}
	first := ms[0].i
	agree := true
	for _, m := range ms[1:] {
		if m.i.Type != first.Type || (first.Type != "luks" && m.i.UUID != first.UUID) {
			agree = false
		}
	}
	lvl, state := report.OK, "Good"
	if !agree {
		lvl, state = report.Stop, "Problem"
		stop("its drives don't belong together", "The settings list these drives as one pool, but their own labels disagree.", "Check the pool in Unraid.")
	} else {
		worst := first
		for _, m := range ms {
			if rank(m.i.State) > rank(worst.State) {
				worst = m.i
			}
		}
		lvl, state = x.filesystem(name, worst)
	}
	if agree && first.Type == "btrfs" && int(first.Members) != len(ms) {
		lvl, state = report.Stop, "Problem"
		stop("drive count doesn't match", fmt.Sprintf("Btrfs expects %d drives but %d were found.", first.Members, len(ms)), "Find the missing drive, or repair the pool in Unraid.")
	}
	if agree && first.Type == "zfs" {
		have, tops := map[uint64]bool{}, map[uint64]fsprobe.Vdev{}
		var txg uint64
		for _, m := range ms {
			have[m.i.ZFS.GUID] = true
			tops[m.i.ZFS.TopGUID] = m.i.ZFS.Tree
			txg = max(txg, m.i.ZFS.Txg)
		}
		lost := 0
		for _, t := range tops {
			for _, g := range t.Leaves() {
				if !have[g] {
					lost++
				}
			}
		}
		if lost > 0 || uint64(len(tops)) < first.ZFS.VdevCount {
			lvl, state = report.Stop, "Problem"
			stop("part of the ZFS pool is missing", fmt.Sprintf("The pool has %d drive groups and %d were found. %d drives are missing from the groups found.", first.ZFS.VdevCount, len(tops), lost), "Find every drive that belongs to this pool, including log and special devices.")
		} else {
			r.Add(report.OK, "pool", fmt.Sprintf("%s: all %d ZFS drives were found and agree", name, len(ms)), "Each drive's own label matches Unraid's settings.", "")
		}
		if p.UUID != "" && p.UUID != first.UUID {
			lvl, state = report.Stop, "Problem"
			stop("these drives hold a different pool", "The pool's ID doesn't match Unraid's settings.", "Check the pool in Unraid.")
		}
	}
	for _, m := range ms {
		x.row(name, m.d, strings.ToUpper(m.i.Type), state, lvl)
	}
}

func rank(s fsprobe.State) int {
	return map[fsprobe.State]int{fsprobe.Clean: 0, fsprobe.Unknown: 1, fsprobe.Locked: 2, fsprobe.NeedsReplay: 3, fsprobe.Empty: 4, fsprobe.Unsupported: 5, fsprobe.Damaged: 6}[s]
}

func (x *run) settings(c *unraidcfg.Config, hasArray bool) {
	r := x.r
	r.Unraid = c.Version
	if !x.o.Redact {
		r.Server = c.ServerName
	}
	fact := func(k string, v any) { r.Facts = append(r.Facts, [2]string{k, fmt.Sprint(v)}) }
	for _, w := range c.Warnings {
		r.Add(report.Warn, "settings", "Part of the settings couldn't be read", w, "")
	}
	for _, s := range c.Shares {
		if x.o.Redact {
			s.Name = x.n.hide("share", s.Name)
			if s.Pool != "" {
				s.Pool = x.n.hide("pool", s.Pool)
			}
			if s.Pool2 != "" {
				s.Pool2 = x.n.hide("pool", s.Pool2)
			}
		}
		if !hasArray && s.UseCache != "only" && s.Pool2 == "" {
			r.Add(report.Note, "shares", "Share "+s.Name+" points to an array that doesn't exist", "Choose a pool for it when you move.", "")
		}
		r.Shares = append(r.Shares, report.ShareRow{Name: s.Name, Placement: s.Placement()})
	}
	uncovered := 0
	for _, p := range c.Plugins {
		rep := p.Replacement
		if !p.Covered {
			uncovered++
			rep = "None planned for version 1.0"
		}
		r.Plugins = append(r.Plugins, report.PluginRow{Name: p.Name, Replacement: rep})
	}
	if uncovered > 0 {
		r.Add(report.Warn, "plugins", fmt.Sprintf("Plugins with no planned replacement: %d of %d", uncovered, len(c.Plugins)), "The table below shows which.", "Decide whether you can do without them.")
	}
	boot, priv := 0, 0
	for _, t := range c.Containers {
		if t.TouchesBoot {
			boot++
		}
		if t.Privileged {
			priv++
		}
	}
	if boot > 0 {
		r.Add(report.Warn, "apps", fmt.Sprintf("%d saved app templates use the Unraid boot stick", boot), "They may not work after a move.", "Review them before moving.")
	}
	if c.ScriptIssues > 0 {
		r.Add(report.Note, "scripts", fmt.Sprintf("%d of your %d scripts use Unraid-only commands", c.ScriptIssues, c.Scripts), "They'll need small changes.", "")
	}
	if c.GoLines > 0 {
		r.Add(report.Note, "scripts", "Your startup script has custom lines", fmt.Sprintf("%d lines were added to Unraid's go file. They won't run automatically after a move.", c.GoLines), "")
	}
	if c.Domain {
		r.Add(report.Warn, "users", "This server belongs to a Windows domain", "File ownership depends on domain settings that need extra care.", "Wait for domain support before moving.")
	}
	if c.Passthrough {
		r.Add(report.Note, "vms", "Some hardware is reserved for virtual machines", "Device addresses can change between systems, so you'll confirm each device when you move.", "")
	}
	fact("Saved app templates", len(c.Containers))
	fact("Templates with full access to the server", priv)
	fact("Compose stacks", c.Compose)
	fact("Scripts", c.Scripts)
	fact("User accounts", c.Users)
	fact("Virtual machines", onOff(c.VMs.Yes("SERVICE")))
	fact("Docker", onOff(c.Docker.Yes("DOCKER_ENABLED")))
	if f := c.Docker["DOCKER_IMAGE_FILE"]; f != "" {
		kind := "folder"
		if strings.HasSuffix(f, ".img") {
			kind = "disk image file"
		}
		fact("Docker storage", kind)
	}
	fact("WireGuard", onOff(c.HasWireguard))
}

func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}
