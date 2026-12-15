package stick

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// The owner's own options for the kernel are in two small files, of which the boot state
// names one. New ones are written to the other file and get a single try. If that start
// doesn't work, the former ones are used again.
const (
	optionsPath = "boot/grub/opts-" // and "a" or "b"
	optionsMost = 900
	none        = "none" // no options at all. Nothing is named "" so that the menu can tell it apart
)

// Options is what the boot state says about them.
type Options struct {
	Used string // "a", "b" or "" for none
	New  string // "a", "b", "none", or "" if nothing is to be tried
	Try  bool   // the next start tries New. Otherwise it was tried, and didn't work
	Bad  bool   // the last try didn't work
}

// OptionsFrom reads them.
func OptionsFrom(m map[string]string) Options {
	o := Options{Used: m["opts"], New: m["new"], Try: m["newtries"] == "1", Bad: m["newbad"] == "1"}
	if !validSlot(o.Used) {
		o.Used = ""
	}
	if !validSlot(o.New) && o.New != none {
		o.New, o.Try = "", false
	}
	return o
}

func (o Options) env() map[string]string {
	b := func(x bool) string {
		if x {
			return "1"
		}
		return "0"
	}
	return map[string]string{"opts": o.Used, "new": o.New, "newtries": b(o.Try), "newbad": b(o.Bad)}
}

// Confirm keeps what was tried, when the server runs well with it.
func (o Options) Confirm() Options {
	if o.New == "" || o.Try {
		return o
	}
	if o.New == none {
		return Options{}
	}
	return Options{Used: o.New}
}

var (
	optionWord = regexp.MustCompile(`^[A-Za-z0-9_.\-]+(=[A-Za-z0-9_.,:;/+@%\-=]*)?$`)
	// These decide which system starts and how, or belong to us.
	forbidden = []string{"arknas.", "init=", "rdinit=", "root=", "rootfstype=", "rootflags=", "systemd.", "rd.", "initrd=", "ro", "rw", "single", "emergency", "rescue", "panic=", "oops=", "raid=", "lockdown=", "module.sig_enforce"}
)

// GoodOptions checks a line of options.
func GoodOptions(line string) error {
	if len(line) > optionsMost {
		return errors.New("these are too many options")
	}
	for _, w := range strings.Fields(line) {
		if !optionWord.MatchString(w) {
			return fmt.Errorf("%q isn't an option: only letters, digits and . , : ; / + @ %% _ - = can be in one", w)
		}
		if strings.HasPrefix(w, "arknas.hold=") {
			continue
		}
		for _, f := range forbidden {
			if w == f || (strings.HasSuffix(f, "=") || strings.HasSuffix(f, ".")) && strings.HasPrefix(w, f) {
				return fmt.Errorf("%s can't be changed, because the server needs it to start", strings.TrimSuffix(w, "="))
			}
		}
	}
	return nil
}

func formatLine(line string) ([]byte, error) {
	if err := GoodOptions(line); err != nil {
		return nil, err
	}
	s := envHead + "line=" + strings.Join(strings.Fields(line), " ") + "\n"
	return []byte(s + strings.Repeat("#", EnvSize-len(s))), nil
}

func parseLine(b []byte) (string, error) {
	if len(b) != EnvSize || !bytes.HasPrefix(b, []byte(envHead)) {
		return "", errors.New("the boot options are damaged")
	}
	for _, l := range strings.Split(string(b[len(envHead):]), "\n") {
		if v, ok := strings.CutPrefix(l, "line="); ok {
			return v, GoodOptions(v)
		}
	}
	return "", nil
}

// file is where new options are written, so that those in use stay as they are.
func (o Options) file() string {
	if o.Used == "" {
		return "a"
	}
	return Other(o.Used)
}
