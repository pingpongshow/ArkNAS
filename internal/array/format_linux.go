package array

import (
	"errors"
	"fmt"
	"log"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	"arrayinspect/internal/disk"
	"arrayinspect/internal/guard"
)

// Drives whose sectors Linux can't read, such as 520 bytes, are formatted anew by the drive
// itself. That takes hours, so it runs as a service of its own, which doesn't end when the
// storage daemon does. Afterwards Linux reads the drive again, and it's an unused drive like
// any other, locked as every new one.

func formatUnit(name string) string { return "arknas-format-" + name }

// What formatting needs from the system, replaced in tests.
var (
	formatWait = time.Second
	sysRoot    = "/sys"
	formatRun  = func(name string, a ...string) ([]byte, error) { return exec.Command(name, a...).CombinedOutput() }
	unlock     = guard.Unlock
	relock     = guard.LockNew
	mayUse     = guard.May
)

// formatting says whether a drive is being formatted, and how far it is, from 0 to 100, or -1.
// The drive itself says so too, also when it began before a restart of the server.
func formatting(name string) (bool, float64) {
	out, _ := formatRun("sg_requests", "--progress", "/dev/"+name)
	p := disk.ReadProgress(string(out))
	if p >= 0 {
		return true, p
	}
	_, err := formatRun("systemctl", "is-active", "--quiet", formatUnit(name))
	return err == nil, -1
}

// reread has Linux read a drive again that is ready now, such as one that finished its format
// while nothing watched it, and locks it as every new drive.
var reread = func(name string) {
	formatRun("sh", "-c", "echo 1 > /sys/block/"+name+"/device/rescan")
	relock(name)
}

// refused is the reason that sg_format gave last for ending without a format, if it did.
func refused(log string) (why string) {
	for l := range strings.Lines(log) {
		if strings.HasPrefix(l, "Started ") {
			why = "" // an earlier try
		} else if _, s, ok := strings.Cut(l, "sg_format failed: "); ok {
			why = strings.TrimSpace(s)
		}
	}
	return why
}

func readFormat(name string) (disk.Format, error) {
	out, err := formatRun("sg_readcap", "--long", "/dev/"+name)
	if err != nil {
		return disk.Format{}, fmt.Errorf("its format can't be read: %s", strings.TrimSpace(string(out)))
	}
	return disk.ReadFormat(string(out))
}

// unready describes a drive that Linux can't read, and what formatting it would do.
func unready(d *disk.Disk) *Candidate {
	c := &Candidate{Name: d.Name, Model: d.Model, Serial: d.Serial, Holds: []string{}}
	if on, p := formatting(d.Name); on {
		c.Formatting = &p
		c.Refuse = []string{"it's being formatted anew. That takes hours"}
		return c
	}
	f, err := readFormat(d.Name)
	if err != nil {
		c.Refuse = []string{"Linux can't read its size, and " + err.Error()}
		return c
	}
	if (f.Block == 512 || f.Block == 4096) && f.Protection <= 1 && f.Blocks > 0 {
		reread(d.Name)
		c.Refuse = []string{"it's formatted for Linux now, and is read again"}
		return c
	}
	c.Bytes, c.Reformat = f.Bytes(), f.Target()
	c.Refuse = []string{f.Why()}
	c.Holds = []string{"data in a format that Linux can't read"}
	if d.Serial == "" {
		c.Reformat = 0
		c.Refuse = append(c.Refuse, "it has no serial number of its own, so it couldn't be recognised later")
	}
	return c
}

// Unready lists the drives that Linux can't read, without reading any other.
func (y *System) Unready() []*Candidate {
	out := []*Candidate{}
	for _, d := range disk.Unready(sysRoot) {
		out = append(out, unready(d))
	}
	return out
}

// Reformat formats a drive anew that Linux can't read, such as one with sectors of 520 bytes,
// to 512 or 4096 bytes and without protection information. Everything on it is lost, so
// confirm has to be its serial number once more. It returns as the drive begins.
func (y *System) Reformat(serial, confirm string) error {
	ds := disk.Unready(sysRoot)
	i := slices.IndexFunc(ds, func(d *disk.Disk) bool { return d.Serial != "" && strings.EqualFold(d.Serial, serial) })
	if i < 0 {
		return fmt.Errorf("no drive that Linux can't read has the serial number %q", serial)
	}
	d := ds[i]
	if strings.TrimSpace(confirm) == "" || !strings.EqualFold(strings.TrimSpace(confirm), d.Serial) {
		return errors.New("repeat the drive's serial number, because everything on it is lost")
	}
	if on, _ := formatting(d.Name); on {
		return errors.New("it's being formatted already")
	}
	if err := mayUse(d.Name); err != nil {
		return err
	}
	f, err := readFormat(d.Name)
	if err != nil {
		return err
	}
	if err := unlock(d.Name); err != nil {
		return err
	}
	dev := "/dev/" + d.Name
	// Afterwards Linux reads the drive again, and it's locked as every new drive.
	after := fmt.Sprintf("/bin/sh -c 'echo 1 > /sys/block/%s/device/rescan; sleep 2; blockdev --setro %s'", d.Name, dev)
	out, err := formatRun("systemd-run", "--unit", formatUnit(d.Name), "--collect", "--no-block", "-p", "ExecStopPost="+after,
		"sg_format", "--format", "--quick", "--size="+strconv.FormatInt(f.Target(), 10), "--fmtpinfo=0", dev)
	if err != nil {
		relock(d.Name)
		return fmt.Errorf("the format can't begin: %s", strings.TrimSpace(string(out)))
	}
	// A drive that can't do this says so at once.
	for range 5 {
		time.Sleep(formatWait)
		if on, _ := formatting(d.Name); on {
			continue
		}
		said, _ := formatRun("journalctl", "-b", "-u", formatUnit(d.Name), "-n", "60", "-o", "cat", "--no-pager")
		if why := refused(string(said)); why != "" {
			return fmt.Errorf("the drive refused to be formatted: %s", why)
		}
		break
	}
	log.Printf("%s %s (%s) is being formatted anew to sectors of %d bytes, from %d", d.Model, d.Serial, d.Name, f.Target(), f.Block)
	return nil
}
