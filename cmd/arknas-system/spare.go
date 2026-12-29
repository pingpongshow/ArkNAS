package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"arrayinspect/internal/bundle"
	"arrayinspect/internal/disk"
	"arrayinspect/internal/guard"
	"arrayinspect/internal/settings"
	"arrayinspect/internal/spare"
	"arrayinspect/internal/stick"
)

// nameOf is how people know a drive.
func nameOf(dev string) string {
	ds, _ := disk.Scan("/sys")
	for _, d := range ds {
		if d.Name == dev {
			if s := strings.TrimSpace(d.Model + " " + d.Serial); s != "" {
				return s
			}
		}
	}
	return dev
}

// newest looks at the drive that belongs to the one from which the computer starts. If that one
// ran the server later, its settings are used.
func newest(dev string, data []byte) []byte {
	p, ok := spare.Of(data)
	if !ok {
		return data
	}
	id, err := stick.DiskID(dev)
	if err != nil {
		return data
	}
	o := p.Other(id)
	there, err := other(o.ID)
	if err != nil {
		return data
	}
	theirs, err := settingsOf(there)
	if q, ok := spare.Of(theirs); err != nil || !ok || !p.Newer(q) {
		return data
	}
	fmt.Printf("The server ran from %s later, so the settings come from there\n", o.Name)
	return theirs
}

func settingsOf(dev string) ([]byte, error) {
	d, done, err := openSettings(dev, false)
	if err != nil {
		return nil, err
	}
	defer done()
	_, b, _, err := settings.Load(d)
	return b, err
}

var errNewer = errors.New("the other drive has newer settings than this one. Restart the server, so that they're used")

// mirror writes settings to the drive that belongs to this one.
func mirror(b []byte) (dev string, err error) {
	p, ok := spare.Of(b)
	if !ok {
		return "", nil
	}
	if dev, err = other(p.Other(option("id")).ID); err != nil {
		return "", err
	}
	if theirs, err := settingsOf(dev); err == nil {
		if q, ok := spare.Of(theirs); ok && p.Newer(q) {
			return dev, errNewer
		}
	}
	return dev, tryParts(dev, []int{1}, func() error {
		d, done, err := openSettings(dev, true)
		if err != nil {
			return err
		}
		defer done()
		_, err = settings.Save(d, b)
		return err
	})
}

func tell(s spare.State) {
	b, _ := json.Marshal(s)
	tmp := runDir + "/.spare.json"
	if os.WriteFile(tmp, b, 0o600) == nil {
		os.Rename(tmp, runDir+"/spare.json")
	}
}

// syncSpare makes the other drive the same as this one: settings, version and boot options.
func syncSpare() error {
	l, err := os.OpenFile(runDir+"/spare.lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer l.Close()
	if err := syscall.Flock(int(l.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	p, ok := spare.Read(configDir)
	if !ok {
		os.Remove(runDir + "/spare.json")
		return nil
	}
	id := option("id")
	now, err := stick.Find(id)
	if err != nil {
		return err
	}
	o := p.Other(id)
	s := spare.State{Name: o.Name, State: "same", Seen: o.Seen, Takes: id == p.Spare.ID}
	dev, err := other(o.ID)
	if err == nil { // before anything is changed here: the other one may know more
		if b, e := settingsOf(dev); e == nil {
			if q, ok := spare.Of(b); ok && p.Newer(q) {
				s.State, s.Why = "newer", errNewer.Error()
				tell(s)
				// The array waits until somebody says that its layout is right.
				f := configDir + "/restored"
				if _, e := os.Stat(f); e != nil {
					return os.WriteFile(f, []byte(time.Now().UTC().Format(time.RFC3339)+"\n"), 0o600)
				}
				return nil
			}
		}
	}
	if p.Ran(id, nameOf(now)) {
		if e := spare.Write(configDir, p); e != nil {
			return e
		}
	}
	if err != nil {
		s.State = "absent"
		tell(s)
		return nil
	}
	if flagged(now) { // the boot drive isn't locked
		if e := cleanFlag(now); e != nil {
			fmt.Println("the boot drive's flag that it wasn't closed stays:", e)
		}
	}
	if _, err = saveAll(); err == nil {
		err = sameVersion(now, dev)
	}
	if err == nil && flagged(dev) {
		if e := writeParts(dev, []int{1}, func() error { return cleanFlag(dev) }); e != nil {
			fmt.Println("the spare's flag that it wasn't closed stays:", e)
		}
	}
	if err != nil {
		s.State, s.Why = "failed", err.Error()
		tell(s)
		return nil
	}
	s.Seen = time.Now().UTC().Truncate(time.Second)
	if s.Seen.Sub(o.Seen) > 24*time.Hour { // not more often, because the drives wear out
		if id == p.Spare.ID {
			p.Main.Seen = s.Seen
		} else {
			p.Spare.Seen = s.Seen
		}
		if err := spare.Write(configDir, p); err != nil {
			return err
		}
	}
	tell(s)
	return nil
}

// sameVersion gives the other drive the version and the boot options that are known to work here.
func sameVersion(from, to string) error {
	b, err := stick.ReadBoot(from)
	if err != nil {
		return err
	}
	if b.Next != "" || b.Good != option("slot") {
		return nil // it isn't known yet whether this one works
	}
	have, err := checkedMeta(from, b.Good)
	if err != nil {
		return err
	}
	t, err := stick.ReadBoot(to)
	if err != nil {
		return err
	}
	used, err := usedOptions(from)
	if err != nil {
		return err
	}
	theirs, err := usedOptions(to)
	if err != nil {
		return err
	}
	m, err := checkedMeta(to, t.Good)
	if err == nil && m.Build == have.Build && used == theirs && t.Next == "" {
		return nil
	}
	copying := err != nil || m.Build != have.Build
	slot := stick.Other(t.Good)
	parts := []int{1}
	if copying {
		n := 2
		if slot == "b" {
			n = 3
		}
		parts = append(parts, n)
	}
	return writeParts(to, parts, func() error { return giveVersion(from, to, slot, copying, b, t, have, used, theirs) })
}

// giveVersion writes the version and the boot options to the spare, while it can be written.
func giveVersion(from, to, slot string, copying bool, b, t stick.Boot, have *bundle.Manifest, used, theirs string) error {
	if copying {
		if err := stick.WriteBoot(to, stick.Boot{Good: t.Good}); err != nil {
			return err
		}
		if err := format(to, slot); err != nil {
			return err
		}
		if err := withSlot(from, b.Good, false, func(a string) error {
			return withSlot(to, slot, true, func(z string) error {
				names := []string{bundle.ManifestName, bundle.SigName}
				for n := range have.Files {
					names = append(names, n)
				}
				for _, n := range names {
					if err := copyFile(filepath.Join(a, n), filepath.Join(z, n)); err != nil {
						return err
					}
				}
				return nil
			})
		}); err != nil {
			return err
		}
		if _, err := checkSlot(to, slot); err != nil {
			return fmt.Errorf("the version on the spare didn't read back correctly: %w", err)
		}
		if err := stick.WriteBoot(to, stick.Boot{Good: slot}); err != nil {
			return err
		}
	} else if t.Next != "" {
		if err := stick.WriteBoot(to, stick.Boot{Good: t.Good}); err != nil {
			return err
		}
	}
	if used != theirs {
		if err := stick.TryOptions(to, used); err != nil {
			return err
		}
		return stick.KeepOptions(to)
	}
	return nil
}

func usedOptions(dev string) (string, error) {
	_, used, _, err := stick.ReadOptions(dev)
	return used, err
}

// checkedMeta reads which version a copy is, without reading all of it.
func checkedMeta(dev, slot string) (m *bundle.Manifest, err error) {
	err = withSlot(dev, slot, false, func(dir string) (err error) { m, err = readMeta(dir); return err })
	return m, err
}

func copyFile(from, to string) error {
	a, err := os.Open(from)
	if err != nil {
		return err
	}
	defer a.Close()
	z, err := os.Create(to)
	if err != nil {
		return err
	}
	_, err = io.Copy(z, a)
	return errors.Join(err, (&syncFile{f: z}).Close())
}

func format(dev, slot string) error {
	p, err := slotPartition(dev, slot)
	if err != nil {
		return err
	}
	sweepSlots()
	if out, err := exec.Command("mkfs.vfat", "-F", "32", "-n", "ARKNAS_"+strings.ToUpper(slot), "/dev/"+p).CombinedOutput(); err != nil {
		return fmt.Errorf("the spare copy couldn't be prepared: %s", bytes.TrimSpace(out))
	}
	return nil
}

// forgetSpare ends it. With stay, the spare is the boot drive from now on.
func forgetSpare(stay bool) error {
	p, ok := spare.Read(configDir)
	if !ok {
		return errors.New("there is no spare")
	}
	if stay && option("id") != p.Spare.ID {
		return errors.New("the server wasn't started from the spare")
	}
	if err := spare.Write(configDir, spare.Pair{}); err != nil {
		return err
	}
	os.Remove(runDir + "/spare.json")
	_, err := saveAll()
	return err
}

const spareLabel = "ArkNAS spare"

// addEntry puts a drive into the computer's own list, at the beginning or at the end.
func addEntry(dev string, first bool) error {
	if guard.Left() {
		return guard.ErrLeft
	}
	syscall.Mount("efivarfs", "/sys/firmware/efi/efivars", "efivarfs", syscall.MS_NOSUID|syscall.MS_NODEV|syscall.MS_NOEXEC, "")
	run := func(a ...string) (string, error) {
		out, err := exec.Command("efibootmgr", a...).CombinedOutput()
		if err != nil {
			err = errors.New(strings.TrimSpace(string(out)))
		}
		return string(out), err
	}
	if first {
		_, err := run("-q", "-c", "-d", "/dev/"+dev, "-p", "1", "-L", "ArkNAS", "-l", `\EFI\BOOT\BOOTX64.EFI`)
		return err
	}
	out, err := run()
	if err != nil {
		return err
	}
	old, _ := spare.Entries(out, spareLabel)
	for _, n := range old {
		run("-q", "-b", n, "-B")
	}
	if out, err = run("-C", "-d", "/dev/"+dev, "-p", "1", "-L", spareLabel, "-l", `\EFI\BOOT\BOOTX64.EFI`); err != nil {
		return err
	}
	if out, err = run(); err != nil {
		return err
	}
	fresh, order := spare.Entries(out, spareLabel)
	if len(fresh) == 0 {
		return errors.New("the computer didn't keep the new entry")
	}
	if strings.Contains(order, fresh[0]) {
		return nil
	}
	_, err = run("-q", "-o", strings.Trim(order+","+fresh[0], ","))
	return err
}
