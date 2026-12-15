package takeover

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"arrayinspect/internal/guard"
	"arrayinspect/internal/spare"

	"golang.org/x/sys/unix"
)

// LookNext finds Unraid's stick, and says whether the next start can be with it.
func LookNext(at string) Next {
	n, _, _ := next(at)
	return n
}

func next(at string) (n Next, disk, part string) {
	ss := Sticks()
	if len(ss) == 0 {
		return Next{Why: "Unraid's stick isn't plugged in"}, "", ""
	}
	n.Stick = ss[0].Name
	if n.Stick == "" {
		n.Stick = ss[0].Part
	}
	no := func(why string) (Next, string, string) { n.Why = why; return n, "", "" }
	if len(ss) > 1 {
		return no("more than one stick of Unraid is plugged in")
	}
	if guard.Left() {
		return no("this computer's drives are left alone, and so is its list of start drives")
	}
	if _, err := os.Stat("/sys/firmware/efi"); err != nil {
		return no("this server started the older way (BIOS), and only its own start menu can choose then")
	}
	dir, err := filepath.EvalSymlinks("/sys/class/block/" + ss[0].Part)
	if err != nil {
		return no("the stick can't be looked at")
	}
	p, err := os.ReadFile(dir + "/partition")
	if err != nil {
		return no("the stick has no partitions, so the computer can't be told to start from it")
	}
	disk, part = filepath.Base(filepath.Dir(dir)), strings.TrimSpace(string(p))
	b := make([]byte, 512)
	f, err := os.Open("/dev/" + disk)
	if err == nil {
		_, err = io.ReadFull(f, b)
		f.Close()
	}
	if err != nil || !signed(b) {
		return no("the stick's partition table has no number, so the computer can't tell it from others")
	}
	if err := See("/dev/"+ss[0].Part, at, []string{"vfat"}, func(dir string) error {
		_, err := os.Stat(dir + "/" + loader)
		return err
	}); errors.Is(err, os.ErrNotExist) {
		return no("starting with UEFI is switched off on Unraid's stick")
	} else if err != nil {
		return no("the stick can't be looked at")
	}
	n.Can = true
	return n, disk, part
}

// StartNext lets the computer start from Unraid's stick once, at its next start.
func StartNext(at string) error {
	n, disk, part := next(at)
	if !n.Can {
		return errors.New(n.Why)
	}
	const vars = "/sys/firmware/efi/efivars"
	unix.Mount("efivarfs", vars, "efivarfs", unix.MS_NOSUID|unix.MS_NODEV|unix.MS_NOEXEC, "")
	return startNext(func(a ...string) (string, error) {
		out, err := exec.Command("efibootmgr", a...).CombinedOutput()
		if err != nil {
			err = errors.New(strings.TrimSpace(string(out)))
		}
		return string(out), err
	}, spare.Entries, disk, part)
}
