package main

import (
	"encoding/json"
	"io"
	"os"
	"slices"

	"arrayinspect/internal/bundle"
	"arrayinspect/internal/disk"
	"arrayinspect/internal/spare"
	"arrayinspect/internal/stick"
)

// startList shows every drive with ArkNAS on it: the one that runs, the spare and others. It
// reads them without mounting anything, so nothing is written, and wakes no hard disk.
func startList() error {
	names, err := stick.Plugged()
	if err != nil {
		return err
	}
	ds, err := disk.Scan("/sys")
	if err != nil {
		return err
	}
	id := option("id")
	p, paired := spare.Read(configDir)
	out := []spare.Listed{}
	errs := kernelErrors()
	for _, n := range names {
		l := spare.Listed{Device: n, Slots: []spare.Slot{}}
		if i := slices.IndexFunc(ds, func(d *disk.Disk) bool { return d.Name == n }); i >= 0 {
			l.Model, l.Serial, l.Bytes, l.USB = ds[i].Model, ds[i].Serial, ds[i].Bytes, ds[i].Transport == "usb"
		}
		own, _ := stick.DiskID(n)
		l.Role = spare.Role(own, id, p, paired)
		l.Errors = stick.IOErrors(errs, n)
		if part, err := stick.Partition(n, 1); err == nil {
			if f, err := os.Open("/dev/" + part); err == nil {
				if s, err := stick.Look(f); err == nil {
					l.Size, l.Free = s.Size, s.Free
					// The flag alone says little: Linux keeps it once it's set. Only what fsck
					// finds is damage.
					if s.Dirty && !mountedRW(part) {
						l.Damage, _ = fatDamage(part)
					}
				} else {
					l.Why = err.Error()
				}
				f.Close()
			}
		}
		b, err := stick.ReadBoot(n)
		if err != nil {
			l.Why = err.Error()
		}
		starts := b.Good
		if b.Next != "" {
			starts = b.Next
		}
		if l.Role == "running" {
			starts = option("slot")
		}
		for _, slot := range []string{"a", "b"} {
			s := spare.Slot{Name: slot, Starts: slot == starts, Confirmed: slot == b.Good, Trial: slot == b.Next, Failed: slot == b.Bad}
			s.Version = slotVersion(n, slot)
			l.Slots = append(l.Slots, s)
		}
		out = append(out, l)
	}
	return json.NewEncoder(os.Stdout).Encode(out)
}

// slotVersion reads the version of a copy from its signed list of files, or "" if there is
// no whole copy.
func slotVersion(disk, slot string) string {
	part, err := slotPartition(disk, slot)
	if err != nil {
		return ""
	}
	f, err := os.Open("/dev/" + part)
	if err != nil {
		return ""
	}
	defer f.Close()
	read := func(name string) []byte { b, _ := stick.ReadFile(io.ReaderAt(f), name, 4<<20); return b }
	m, s := read(bundle.ManifestName), read(bundle.SigName)
	t, err := trust()
	if m == nil || s == nil || err != nil {
		return ""
	}
	x, err := bundle.Verify(m, s, t)
	if err != nil {
		return ""
	}
	return x.Version
}
