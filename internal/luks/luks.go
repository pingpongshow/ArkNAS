// Package luks runs cryptsetup without ever showing a key to anyone else.
package luks

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// Secret is a passphrase or the contents of a key file. Printing or storing it gives
// only a placeholder, so that it can't end up in a log, the journal or a setting.
type Secret []byte

func (Secret) Format(f fmt.State, _ rune)   { f.Write([]byte("(secret)")) }
func (Secret) MarshalJSON() ([]byte, error) { return []byte(`"(secret)"`), nil }

// UnmarshalText takes one from a request.
func (k *Secret) UnmarshalText(b []byte) error { *k = bytes.Clone(b); return nil }

// Wipe overwrites it in memory.
func (k Secret) Wipe() { clear(k) }

// ErrKey means that a key doesn't open a disk.
var ErrKey = errors.New("that key doesn't open the disk")

// Run starts cryptsetup with keys that only it can read: each through a pipe, never on
// its command line, in its environment or in a file. In the arguments, KEY0 and KEY1
// stand for them.
func Run(keys []Secret, a ...string) error {
	for i := range a {
		for k := range keys {
			if a[i] == fmt.Sprintf("KEY%d", k) { // never a part of a file's name
				a[i] = fmt.Sprintf("/dev/fd/%d", 3+k)
			}
		}
	}
	c := exec.Command("cryptsetup", append([]string{"--batch-mode"}, a...)...)
	var mine []*os.File
	defer func() {
		for _, f := range mine {
			f.Close()
		}
	}()
	for _, k := range keys {
		r, w, err := os.Pipe()
		if err != nil {
			return err
		}
		mine = append(mine, r)
		c.ExtraFiles = append(c.ExtraFiles, r)
		go func() { w.Write(k); w.Close() }()
	}
	out, err := c.CombinedOutput()
	var bad *exec.ExitError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &bad) && bad.ExitCode() == 2:
		return ErrKey
	}
	text := strings.TrimSpace(string(out))
	for _, k := range keys { // it never prints them, but that is worth making sure
		if len(k) > 0 && bytes.Contains(out, k) {
			text = "its message was removed, because it contained the key"
		}
	}
	return fmt.Errorf("cryptsetup: %w: %s", err, text[:min(len(text), 500)])
}
