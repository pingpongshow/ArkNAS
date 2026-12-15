package idle

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// Linux is the real computer.
type Linux struct{}

func text(p string) string { b, _ := os.ReadFile(p); return strings.TrimSpace(string(b)) }

func (Linux) Can() bool { return strings.Contains(" "+text("/sys/power/state")+" ", " mem ") }

// Wired lists cards that are really there, and not wireless.
func Wired() (out []string) {
	ds, _ := filepath.Glob("/sys/class/net/*/device")
	for _, d := range ds {
		n := filepath.Base(filepath.Dir(d))
		if _, err := os.Stat("/sys/class/net/" + n + "/wireless"); err != nil {
			out = append(out, n)
		}
	}
	return out
}

var (
	can = regexp.MustCompile(`(?m)^\s*Supports Wake-on:\s*(\S+)`)
	has = regexp.MustCompile(`(?m)^\s*Wake-on:\s*(\S+)`)
)

func (Linux) Cards() []Card {
	out := []Card{}
	for _, n := range Wired() {
		c := Card{Name: n, MAC: text("/sys/class/net/" + n + "/address")}
		b, _ := exec.Command("ethtool", n).Output()
		if m := can.FindSubmatch(b); m != nil {
			c.Can = strings.Contains(string(m[1]), "g")
		}
		if m := has.FindSubmatch(b); m != nil {
			c.On = strings.Contains(string(m[1]), "g")
		}
		out = append(out, c)
	}
	return out
}

func (Linux) Wake(card string, on bool) error {
	how := "d"
	if on {
		how = "g"
	}
	if out, err := exec.Command("ethtool", "-s", card, "wol", how).CombinedOutput(); err != nil {
		return fmt.Errorf("%s can't be told to wake the server: %s", card, strings.TrimSpace(string(out)))
	}
	return nil
}

func (Linux) Sleep() error {
	// It returns only after waking.
	if out, err := exec.Command("systemctl", "start", "systemd-suspend.service").CombinedOutput(); err != nil {
		return errors.New(strings.TrimSpace(string(out)))
	}
	return nil
}
