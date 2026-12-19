package gear

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// SDRDrivers are the kernel's TV drivers for RTL2832 sticks. The system keeps them off, because
// such sticks are mostly software radios, whose programs need the stick for themselves.
var SDRDrivers = []string{"dvb_usb_rtl28xxu", "rtl2832_sdr", "rtl2832", "rtl2830"}

// rtlSticks are the USB numbers of RTL2832 sticks: vendor:product.
var rtlSticks = []string{"0bda:2832", "0bda:2838", "0ccd:00a9", "0ccd:00b3", "0ccd:00d3", "1d19:1101", "1d19:1102", "1f4d:b803", "185b:0620", "185b:0650"}

// SDR lets the owner have the TV drivers back. Flag in the settings says so; Conf takes the
// place of the system's file that keeps them off, at once and at each start.
type SDR struct {
	Flag string // "/boot/config/sdr-tv"
	Conf string // "/run/modprobe.d/arknas-sdr.conf"
	Sys  string // "/sys"
}

// SDRView is what is shown.
type SDRView struct {
	TV      bool     `json:"tv"`      // the TV drivers may be loaded
	Drivers []string `json:"drivers"` // which they are
	Sticks  int      `json:"sticks"`  // RTL2832 sticks that are plugged in
	Held    int      `json:"held"`    // those of them that a TV driver has
}

const tvConf = "# The owner wants the TV drivers for RTL2832 sticks.\n"

// TV says whether the owner wants them.
func (s *SDR) TV() bool {
	_, err := os.Stat(s.Flag)
	return err == nil
}

// Start writes Conf if the owner wants them. Then they're loaded for sticks plugged in later.
func (s *SDR) Start() error {
	if !s.TV() {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.Conf), 0o755); err != nil {
		return err
	}
	return os.WriteFile(s.Conf, []byte(tvConf), 0o644)
}

// Set changes it and says whether the flag changed, which has to be kept. The drivers are
// loaded or taken away at once, as far as no program uses them.
func (s *SDR) Set(on bool) (bool, error) {
	if on == s.TV() {
		return false, nil
	}
	if on {
		if err := os.WriteFile(s.Flag, []byte("tv\n"), 0o644); err != nil {
			return false, err
		}
		if err := s.Start(); err != nil {
			return true, err
		}
		if s.Sys == "/sys" && s.sticks() > 0 {
			exec.Command("modprobe", "-q", SDRDrivers[0]).Run()
		}
		return true, nil
	}
	if err := os.Remove(s.Conf); err != nil && !os.IsNotExist(err) {
		return false, err
	}
	if err := os.Remove(s.Flag); err != nil && !os.IsNotExist(err) {
		return false, err
	}
	if s.Sys == "/sys" {
		exec.Command("modprobe", append([]string{"-q", "-r"}, SDRDrivers...)...).Run() // fails while one is in use
	}
	return true, nil
}

func (s *SDR) sticks() int { n, _ := s.count(); return n }

// count finds RTL2832 sticks, and those that a TV driver has.
func (s *SDR) count() (n, held int) {
	ds, _ := filepath.Glob(filepath.Join(s.Sys, "bus/usb/devices/*"))
	for _, d := range ds {
		v, _ := os.ReadFile(filepath.Join(d, "idVendor"))
		p, _ := os.ReadFile(filepath.Join(d, "idProduct"))
		id := strings.TrimSpace(string(v)) + ":" + strings.TrimSpace(string(p))
		if len(v) == 0 || !slices.Contains(rtlSticks, id) {
			continue
		}
		n++
		parts, _ := filepath.Glob(filepath.Join(d, filepath.Base(d)+":*", "driver"))
		for _, l := range parts {
			if t, err := os.Readlink(l); err == nil && filepath.Base(t) == SDRDrivers[0] {
				held++
				break
			}
		}
	}
	return n, held
}

// View says how it is.
func (s *SDR) View() SDRView {
	n, held := s.count()
	return SDRView{TV: s.TV(), Drivers: SDRDrivers, Sticks: n, Held: held}
}
