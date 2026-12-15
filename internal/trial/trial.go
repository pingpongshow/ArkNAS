// Package trial is for people who try ArkNAS on a server that runs Unraid. Everything works
// and writes as usual, but nothing is done that Unraid's boot stick wouldn't know of: which
// drives are in the array and pools, and in which format. So the server can be started with
// Unraid again at any time.
package trial

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/BurntSushi/toml"
)

// State is kept on ArkNAS's stick.
type State struct {
	Since time.Time `toml:"since" json:"since"`
	Ended time.Time `toml:"ended,omitempty" json:"ended,omitzero"` // cleaned up, and ready for Unraid
	// Docker's folder on its pool was made during the trial, so it goes with it.
	Docker bool `toml:"docker,omitempty" json:"-"`
	// Stay is for staying that was cut short: Docker was on.
	Stay bool `toml:"stay,omitempty" json:"-"`
}

func file(config string) string { return filepath.Join(config, "trial.toml") }

// Now is the trial that is going on, or nil.
func Now(config string) *State {
	if _, err := os.Lstat(file(config)); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	s := &State{}
	toml.DecodeFile(file(config), s) // a damaged file is still a trial, because that is the careful way
	return s
}

// Set begins or changes it. nil ends the protection.
func Set(config string, s *State) error {
	if s == nil {
		if err := os.Remove(file(config)); !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	b, err := toml.Marshal(s)
	if err != nil {
		return err
	}
	if err := os.WriteFile(file(config)+".new", b, 0o600); err != nil {
		return err
	}
	return os.Rename(file(config)+".new", file(config))
}

// harmless are the commands for storage that leave everything as Unraid knows it. Each one
// that isn't named here is refused, so a new one has to be thought about first.
var harmless = []string{
	"array settle", "array rescan", "array import", "array start", "array start --maintenance", "array stop", "array allow-writes",
	"disk check", "disk repair", "disk test", "disk test --stop", "unlock", "lock",
	"parity check", "parity pause", "parity resume", "parity cancel",
	"pool import", "pool open", "pool close", "pool forget", "pool scrub", "pool scrub --stop", "pool trim",
}

// Allows says whether a command for storage may be used during a trial.
func Allows(command string) bool { return slices.Contains(harmless, command) }

// Refuse is why something can't be done now.
func Refuse(what string) error {
	return fmt.Errorf("%s isn't possible in trial mode, because Unraid couldn't be used as before then. Choose \"Keep using ArkNAS\" first if you want to stay", what)
}
