package takeover

import (
	"encoding/binary"
	"fmt"
	"regexp"
	"strings"
)

// Next says whether the server's next start can be with Unraid's stick, while ArkNAS's stays in.
type Next struct {
	Stick string `json:"stick"` // the name of Unraid's stick, or empty if none is plugged in
	Can   bool   `json:"can"`
	Why   string `json:"why"` // why not
}

const nextLabel = "Unraid, started from ArkNAS"

// loader is where Unraid's stick has its program for UEFI. Without UEFI it calls the folder "EFI-".
const loader = "EFI/BOOT/BOOTX64.EFI"

var number = regexp.MustCompile(`^[0-9A-Fa-f]{4}$`)

// firmware does the few things with the computer's own list of start drives that this needs.
type firmware func(args ...string) (string, error)

// startNext lets the computer start from a partition once. Its usual order stays as it is.
func startNext(run firmware, entries func(list, label string) ([]string, string), disk, part string) error {
	list, err := run()
	if err != nil {
		return fmt.Errorf("the computer's list of start drives can't be read: %w", err)
	}
	old, _ := entries(list, nextLabel)
	for _, n := range old {
		if _, err := run("-q", "-b", n, "-B"); err != nil {
			return err
		}
	}
	if _, err = run("-q", "-C", "-d", "/dev/"+disk, "-p", part, "-L", nextLabel, "-l", `\`+strings.ReplaceAll(loader, "/", `\`)); err != nil {
		return err
	}
	if list, err = run(); err != nil {
		return err
	}
	now, _ := entries(list, nextLabel)
	if len(now) != 1 || !number.MatchString(now[0]) {
		return fmt.Errorf("the computer didn't keep the new entry")
	}
	if _, err = run("-q", "-n", now[0]); err != nil {
		return err
	}
	if list, err = run(); err != nil {
		return err
	}
	if !strings.Contains(strings.ToUpper(list), "BOOTNEXT: "+strings.ToUpper(now[0])) {
		return fmt.Errorf("the computer didn't accept the choice")
	}
	return nil
}

// signed says whether a drive's first sector has a partition table with a number of its own.
// Without it, computers can't tell the drive from others, and the choice would lead nowhere.
func signed(first []byte) bool {
	if len(first) < 512 || first[510] != 0x55 || first[511] != 0xaa {
		return false
	}
	return first[450] == 0xee || binary.LittleEndian.Uint32(first[440:]) != 0
}
