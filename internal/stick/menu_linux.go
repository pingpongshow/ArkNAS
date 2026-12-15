package stick

import (
	"bytes"
	"cmp"
	"io"
	"strconv"
)

// The start menu also has a place in the boot state: how long it waits, and what it starts then.

// ReadMenu says how it's set. known is false for a stick whose menu is older than that.
func ReadMenu(disk string) (wait int, usual string, memory, known bool, err error) {
	m, err := readEnv(disk)
	if err != nil {
		return 0, "", false, false, err
	}
	wait, _ = strconv.Atoi(m["wait"])
	if usual = m["usual"]; usual != "safe" {
		usual = ""
	}
	r, err := OpenRegion(disk, "boot/grub/grub.cfg", false)
	if err != nil {
		return 0, "", false, false, err
	}
	defer r.Close()
	b, err := io.ReadAll(io.NewSectionReader(r, 0, 64<<10))
	if len(b) == 0 {
		return 0, "", false, false, err
	}
	for _, f := range []string{"boot/mtest.bin", "boot/mtest.efi"} {
		if x, err := OpenRegion(disk, f, false); err == nil {
			x.Close()
			memory = true
		}
	}
	return cmp.Or(wait, 3), usual, memory, bytes.Contains(b, []byte("load_env wait usual")), nil
}

// WriteMenu changes it.
func WriteMenu(disk string, wait int, usual string) error {
	return writeEnv(disk, map[string]string{"wait": strconv.Itoa(wait), "usual": usual})
}
