package vm

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Old is a machine from an Unraid system.
type Old struct {
	Text  string
	Vars  []byte // what its firmware has noted. Empty if it has none
	TPM   []byte // the memory of its security chip
	Start bool
}

var dated = regexp.MustCompile(`^(pc-q35|pc-i440fx)-(\d+)\.(\d+)$`)

// newest returns the kind of hardware that comes closest to an old one, from those that
// there still are.
func closest(want string, have []string) string {
	w := dated.FindStringSubmatch(want)
	if w == nil || slices.Contains(have, want) {
		return want
	}
	num := func(m []string) int {
		a, _ := strconv.Atoi(m[2])
		b, _ := strconv.Atoi(m[3])
		return a*100 + b
	}
	best, low, high := "", 0, 0
	for _, h := range have {
		if m := dated.FindStringSubmatch(h); m != nil && m[1] == w[1] {
			n := num(m)
			if low == 0 || n < low {
				low = n
				if num(w) < n {
					best = h
				}
			}
			if n > high {
				high = n
				if num(w) > n {
					best = h
				}
			}
		}
	}
	if best == "" {
		return want
	}
	return best
}

// prepare makes an old description one that works here.
func (m *Manager) prepare(o Old) (n *node, x Machine, notes []string, err error) {
	if n, err = parse(o.Text); err != nil {
		return nil, x, nil, fmt.Errorf("the description has a mistake: %w", err)
	}
	if n.find("devices/emulator").val() == "/usr/local/sbin/qemu" && n.find("devices/graphics") != nil {
		notes = append(notes, "Its screen opens from the server's pages. If you also use a VNC program, switch that on there, with a password")
	}
	plain(n)
	if t := n.find("os/type"); t != nil {
		was := t.get("machine")
		if now := closest(was, m.Host.Hardware()); now != was {
			t.set("machine", now)
			notes = append(notes, fmt.Sprintf("Its virtual hardware is of version %s now, because %s is too old or too new for this system. Windows may want to be activated again", now, was))
		}
	}
	if x, err = read(n); err != nil {
		return nil, x, nil, err
	}
	if !goodName.MatchString(x.Name) || len(x.ID) != 36 || strings.ContainsAny(x.ID, "/. ") {
		return nil, x, nil, errors.New("its name or number (uuid) can't be used here")
	}
	if len(o.Vars) == 0 && x.Firmware != "bios" {
		notes = append(notes, "What its firmware had noted wasn't found, so it begins anew. If the machine doesn't start by itself, choose its disk once in the firmware's menu")
	}
	if x.TPM && len(o.TPM) == 0 {
		notes = append(notes, "The memory of its security chip wasn't found. If its disk is encrypted with BitLocker, you need the recovery key")
	}
	for _, d := range x.Disks {
		if d.File == "" {
			continue
		}
		if strings.HasPrefix(d.File, "/dev/") {
			notes = append(notes, "It uses the whole disk "+d.File)
		} else if !strings.HasPrefix(d.File, "/mnt/") {
			notes = append(notes, "Its disk "+d.File+" is in a place that only another system has")
		}
	}
	if len(x.PCI) > 0 {
		notes = append(notes, "It gets devices of the server for itself ("+strings.Join(x.PCI, ", ")+"). Check on its page that they're still the same ones")
	}
	return n, x, notes, nil
}

// Preview says what becomes of an old machine.
func (m *Manager) Preview(o Old) (x Machine, notes, dangers []string, err error) {
	n, x, notes, err := m.prepare(o)
	if err != nil {
		return x, notes, nil, err
	}
	return x, notes, risks(n), wrong(n)
}

// Adopt takes an old machine over, with everything that it had noted.
func (m *Manager) Adopt(o Old) (Machine, error) {
	n, x, _, err := m.prepare(o)
	if err != nil {
		return x, err
	}
	if err := wrong(n); err != nil {
		return x, err
	}
	s := m.Settings()
	if s.Pool == "" {
		return x, errors.New("choose a pool for virtual machines in the settings first")
	}
	x.ID = strings.ToLower(x.ID)
	if _, ok := m.Text(x.ID); ok {
		return x, errors.New("this machine is here already")
	}
	n.find("uuid").say(x.ID)
	home := HomeOf(s.Pool)
	if ok, why := m.ready(home); !ok {
		return x, fmt.Errorf("%s can't be used: %s", s.Pool, why)
	}
	if x.Firmware != "bios" {
		firmware(n, x, home)
		if len(o.Vars) > 0 {
			v := n.find("os/nvram")
			if err := m.Host.Note(filepath.Join(home, "nvram"), filepath.Base(v.val()), func(empty []byte) ([]byte, error) { return convert(o.Vars, empty) }, v.get("template")); err != nil {
				return x, err
			}
		}
	}
	if x.TPM && len(o.TPM) > 0 {
		if err := m.Host.Note(filepath.Join(home, "tpm", x.ID, "tpm2"), "tpm2-00.permall", func([]byte) ([]byte, error) { return o.TPM, nil }, ""); err != nil {
			return x, err
		}
	}
	n.need("metadata/"+meta).set("xmlns:arknas", metaURI).set("os", x.OS).set("start", map[bool]string{true: "yes", false: "no"}[o.Start])
	return m.take(n)
}
