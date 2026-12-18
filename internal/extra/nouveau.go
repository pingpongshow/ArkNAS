package extra

import (
	"os"
	"path/filepath"
	"strings"
)

// Away keeps the free driver for Nvidia's cards, nouveau, from them while Nvidia's own driver is
// installed. Without it, nouveau takes the cards when the devices are looked for at the start,
// long before the package can be loaded from storage, and has to be taken away again.
//
// Flag is a file in the settings: the start reads it from there before any device is looked
// for, and writes Conf for the system that runs then. Conf is also written at once, so that
// nouveau isn't loaded later either.
type Away struct {
	Flag string // "/etc/arknas/nouveau-off"
	Conf string // "/run/modprobe.d/arknas-nouveau.conf"
	Sys  string // "/sys", where it's looked whether nouveau has a card
}

// awayConf is what the start writes too. A free driver that is blacklisted isn't loaded for a
// device that it knows; without its modeset it doesn't touch the screen either.
const awayConf = "blacklist nouveau\noptions nouveau modeset=0\n"

// set writes or removes both. It says whether the flag changed, which has to be kept.
func (a *Away) set(on bool) (changed bool, err error) {
	if on {
		if b, err := os.ReadFile(a.Conf); err != nil || string(b) != awayConf {
			if err := os.MkdirAll(filepath.Dir(a.Conf), 0o755); err != nil {
				return false, err
			}
			if err := os.WriteFile(a.Conf, []byte(awayConf), 0o644); err != nil {
				return false, err
			}
		}
		if exists(a.Flag) {
			return false, nil
		}
		return true, os.WriteFile(a.Flag, []byte("nouveau\n"), 0o644)
	}
	if err := os.Remove(a.Conf); err != nil && !os.IsNotExist(err) {
		return false, err
	}
	if err := os.Remove(a.Flag); os.IsNotExist(err) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	return true, nil
}

// Held are the addresses of Nvidia's cards that nouveau has, such as "0000:01:00.0".
func Held(sys string) (out []string) {
	ds, _ := filepath.Glob(filepath.Join(sys, "bus/pci/devices/*"))
	for _, d := range ds {
		v, _ := os.ReadFile(filepath.Join(d, "vendor"))
		if strings.TrimSpace(string(v)) != "0x10de" {
			continue
		}
		if l, err := os.Readlink(filepath.Join(d, "driver")); err == nil && filepath.Base(l) == "nouveau" {
			out = append(out, filepath.Base(d))
		}
	}
	return out
}

// away keeps nouveau away while a package is installed, and lets it be when it isn't. m.mu must
// be held.
func (m *Manager) away(on bool) {
	if m.Away == nil {
		return
	}
	changed, err := m.Away.set(on)
	if err == nil && changed && m.Persist != nil {
		err = m.Persist()
	}
	if err != nil && m.Log != nil {
		m.Log(m.What + ": " + err.Error())
	}
}
