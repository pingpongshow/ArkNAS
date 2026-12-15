package manage

import (
	"errors"
	"os"
	"slices"
	"strings"
)

// Safe is a start without anything that the owner added: no plugins, no packages, and no
// container, machine or script by itself. Storage doesn't know about it, so that it always
// starts and can be repaired as usual. It holds for one start.
type Safe struct {
	File    string // the wish, among the settings
	Run     string // that this start is one, which is in memory
	Persist func() error
	Cmdline string // "/proc/cmdline". It was chosen in the menu at the start if that says so
}

// Ask says how the next start should be. start is the kernel's number of the present one.
func (s Safe) Ask(on bool, start string) error {
	if !on {
		if err := os.Remove(s.File); os.IsNotExist(err) {
			return nil
		} else if err != nil {
			return err
		}
		return s.Persist()
	}
	err := os.WriteFile(s.File, []byte(start+"\n"), 0o600)
	if err == nil {
		err = s.Persist()
	}
	if err != nil {
		return errors.Join(err, os.Remove(s.File))
	}
	return nil
}

// Begin reports whether this start is one. The wish is gone before anything else begins, so
// that the next start is a usual one, also if the power fails in this one.
func (s Safe) Begin(start string) (bool, error) {
	if _, err := os.Stat(s.Run); err == nil { // only this service was started again
		return true, nil
	}
	if l, _ := os.ReadFile(s.Cmdline); slices.Contains(strings.Fields(string(l)), "arknas.safe=1") {
		return true, os.WriteFile(s.Run, nil, 0o600)
	}
	b, err := os.ReadFile(s.File)
	if err != nil || strings.TrimSpace(string(b)) == start { // it's meant for the next one
		if os.IsNotExist(err) {
			err = nil
		}
		return false, err
	}
	if err := os.WriteFile(s.Run, nil, 0o600); err != nil {
		return true, err
	}
	if err := os.Remove(s.File); err != nil {
		return true, err
	}
	return true, s.Persist()
}
