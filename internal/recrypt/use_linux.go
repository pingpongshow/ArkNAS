package recrypt

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"arrayinspect/internal/luks"
)

// Under looks for a device below a mapping, such as dm-3. While encryption is added or
// taken away, there are other mappings in between.
func Under(top, node string) bool { return under(top, node, 4) }

func under(top, node string, deep int) bool {
	es, _ := os.ReadDir("/sys/class/block/" + top + "/slaves")
	return slices.ContainsFunc(es, func(e os.DirEntry) bool {
		return e.Name() == node || deep > 1 && under(e.Name(), node, deep-1)
	})
}

// where is what cryptsetup has to be told about a header at the end.
func where(dev string, f func(a ...string) error) error {
	if s, _, err := See(dev); err != nil {
		return err
	} else if !s.Tail {
		return f()
	}
	return Tail(dev, func(h string) error { return f("--header", h) })
}

// Test reports whether a key opens a device.
func Test(dev string, key luks.Secret) error {
	return where(dev, func(h ...string) error {
		return luks.Run([]luks.Secret{key}, append(append([]string{"open", "--type", "luks", "--test-passphrase", "--key-file", "KEY0"}, h...), dev)...)
	})
}

// Open unlocks a device, also in the middle of a change. What was cut short is put in
// order by that, unless ro is set. With trim, the drive can be told which space is free. A
// disk of the array must never be, because parity would no longer fit.
func Open(dev, name string, key luks.Secret, ro, trim bool) error {
	if err := open(dev, name, key, ro, trim); err != nil || ro {
		return err
	}
	// That may have been the last slot. Work can end it as well, so this is no reason to fail.
	finish(dev)
	return nil
}

func open(dev, name string, key luks.Secret, ro, trim bool) error {
	return where(dev, func(h ...string) error {
		a := []string{"open", "--type", "luks", "--key-file", "KEY0"}
		if ro {
			a = append(a, "--readonly")
		} else if s, _, err := See(dev); trim && err == nil && !s.Moving { // in the middle of a change it waits for the next time
			a = append(a, "--allow-discards")
		}
		a = append(append(a, h...), dev, name)
		err := luks.Run([]luks.Secret{key}, a...)
		if err == nil || ro || errors.Is(err, luks.ErrKey) {
			return err
		}
		if s, _, e := See(dev); e != nil || !s.Moving {
			return err
		}
		if e := luks.Run([]luks.Secret{key}, append(append([]string{"repair", "--key-file", "KEY0"}, h...), dev)...); e != nil {
			return errors.Join(err, e)
		}
		return luks.Run([]luks.Secret{key}, a...)
	})
}

func tool(a ...string) (string, error) {
	c := exec.Command(a[0], a[1:]...)
	c.Env = append(os.Environ(), "LC_ALL=C")
	b, err := c.CombinedOutput()
	s := strings.TrimSpace(string(b))
	if err != nil {
		return s, fmt.Errorf("%s: %w: %s", a[0], err, s[:min(len(s), 400)])
	}
	return s, nil
}

var xfsSize = regexp.MustCompile(`(?m)^data\s*=\s*bsize=(\d+)\s+blocks=(\d+)`)

// Shrink makes a mounted filesystem end Free bytes before the end of a device with bytes.
// device is its number in Btrfs.
func Shrink(fs, dir string, device uint64, bytes int64) error {
	want := (bytes - Free) &^ (1<<16 - 1)
	switch fs {
	case "btrfs":
		if _, err := tool("btrfs", "filesystem", "resize", fmt.Sprintf("%d:%d", device, want), dir); err != nil {
			return fmt.Errorf("there isn't enough free space to make it smaller: %w", err)
		}
	case "xfs":
		out, err := tool("xfs_info", dir)
		m := xfsSize.FindStringSubmatch(out)
		if err != nil || m == nil {
			return errors.Join(errors.New("the size of the filesystem isn't known"), err)
		}
		bs, _ := strconv.ParseInt(m[1], 10, 64)
		if n, _ := strconv.ParseInt(m[2], 10, 64); n*bs <= want {
			return nil
		}
		if _, err := tool("xfs_growfs", "-D", strconv.FormatInt(want/bs, 10), dir); err != nil {
			return fmt.Errorf("XFS can't be made smaller, because something is stored in its last 48 MB. Copy the files to a new disk or pool instead: %w", err)
		}
	default:
		return fmt.Errorf("that isn't possible with %s", fs)
	}
	return nil
}

// Grow uses all of the space again.
func Grow(fs, dir string, device uint64) (err error) {
	switch fs {
	case "btrfs":
		_, err = tool("btrfs", "filesystem", "resize", fmt.Sprintf("%d:max", device), dir)
	case "xfs":
		_, err = tool("xfs_growfs", "-d", dir)
	}
	return err
}

// Start runs Work as a service. It gets the key from systemd, which keeps it in memory
// that only the service can read. run is a folder in memory.
func Start(unit, run string, parts [][2]string, encrypt bool, key luks.Secret) error {
	var todo [][2]string
	for _, p := range parts {
		if more, err := finish(p[0]); err != nil {
			return err
		} else if more {
			todo = append(todo, p)
		}
	}
	if parts = todo; len(parts) == 0 {
		return nil
	}
	if err := os.MkdirAll(run, 0o755); err != nil {
		return err
	}
	f := filepath.Join(run, unit+".key")
	os.Remove(f)
	defer os.Remove(f)
	if err := os.WriteFile(f, key, 0o600); err != nil {
		return err
	}
	exec.Command("systemctl", "reset-failed", unit+".service").Run()
	// Killed in the middle of a step, it would leave the device suspended until a restart.
	_, err := tool(append([]string{"systemd-run", "--quiet", "--unit=" + unit, "--expand-environment=no", "--property=Type=exec",
		"--property=LoadCredential=key:" + f, "--property=SendSIGKILL=no", "--property=TimeoutStopSec=30min", "--property=OOMScoreAdjust=-1000",
		"--property=Nice=10", "--property=StandardOutput=null", "--property=StandardError=truncate:" + filepath.Join(run, unit+".said"), "--setenv=LC_ALL=C", "--"},
		Work(parts, encrypt)...)...)
	return err
}

// Running reports whether the service works, or why it ended early.
func Running(unit, run string) (on bool, why string, err error) {
	out, err := tool("systemctl", "show", "--property=ActiveState", "--value", unit+".service")
	switch {
	case err != nil:
		return false, "", err
	case slices.Contains([]string{"active", "activating", "deactivating", "reloading"}, out):
		return true, "", nil
	case out == "failed":
		b, _ := os.ReadFile(filepath.Join(run, unit+".said"))
		s := strings.Join(strings.Fields(string(b)), " ")
		if s == "" {
			s = "it ended early"
		}
		return false, s[:min(len(s), 400)], nil
	}
	return false, "", nil
}

// Stop asks the service to end, and waits for that.
func Stop(unit string) { exec.Command("systemctl", "stop", unit+".service").Run() }
