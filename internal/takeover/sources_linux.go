package takeover

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/sys/unix"
)

// Sticks are the kernel's names of the partitions of Unraid's boot sticks that are plugged
// in. It only looks at USB, because looking at a disk would wake it.
func Sticks() (out []Stick) {
	parts, _ := filepath.Glob("/sys/class/block/*")
	for _, p := range parts {
		at, err := filepath.EvalSymlinks(p)
		if err != nil || !strings.Contains(at, "/usb") {
			continue
		}
		f, err := os.Open("/dev/" + filepath.Base(p))
		if err != nil {
			continue
		}
		b := make([]byte, 512)
		_, err = f.ReadAt(b, 0)
		f.Close()
		if err != nil || b[510] != 0x55 || b[511] != 0xaa {
			continue
		}
		if string(b[71:82]) == "UNRAID     " && string(b[82:87]) == "FAT32" || string(b[43:54]) == "UNRAID     " && strings.HasPrefix(string(b[54:62]), "FAT") {
			s := Stick{Part: filepath.Base(p)}
			for d := at; d != "/" && s.Name == ""; d = filepath.Dir(d) {
				v, _ := os.ReadFile(d + "/device/vendor")
				m, _ := os.ReadFile(d + "/device/model")
				s.Name = strings.Join(strings.Fields(string(v)+" "+string(m)), " ")
			}
			out = append(out, s)
		}
	}
	return out
}

// Stick copies the settings from a stick's partition.
func FromStick(part, to string) (left []string, err error) {
	ok := false
	for _, s := range Sticks() {
		ok = ok || s.Part == part
	}
	if !ok {
		return nil, errors.New("this stick isn't plugged in any more")
	}
	err = See("/dev/"+part, to+".mount", []string{"vfat"}, func(dir string) (err error) {
		left, err = Copy(dir, to)
		return err
	})
	return left, err
}

// FromStickVPN reads the VPN from a stick's partition. at is a folder for a moment.
func FromStickVPN(part, at string) (t Tunnel, err error) {
	if !slices.ContainsFunc(Sticks(), func(s Stick) bool { return s.Part == part }) {
		return t, errors.New("plug Unraid's stick in again, and read it once more. The keys of its VPN weren't copied")
	}
	err = See("/dev/"+part, at, []string{"vfat"}, func(dir string) (err error) { t, err = VPN(dir); return err })
	return t, err
}

// See mounts something for a moment, so that nothing in it can be changed or started.
func See(dev, at string, kinds []string, look func(dir string) error) (err error) {
	if err := os.MkdirAll(at, 0o700); err != nil {
		return err
	}
	defer os.Remove(at)
	how := map[string]string{"btrfs": "rescue=nologreplay", "xfs": "norecovery,nouuid", "vfat": "utf8=1"}
	const flags = unix.MS_RDONLY | unix.MS_NOSUID | unix.MS_NODEV | unix.MS_NOEXEC | unix.MS_NOATIME | unix.MS_NOSYMFOLLOW
	for _, k := range kinds {
		if err = unix.Mount(dev, at, k, flags, how[k]); err == nil {
			break
		}
	}
	if err != nil {
		return fmt.Errorf("it can't be looked at: %w", err)
	}
	defer func() {
		if e := unix.Unmount(at, 0); e != nil {
			err = errors.Join(err, unix.Unmount(at, unix.MNT_DETACH))
		}
	}()
	return look(at)
}

// Open shows what is in an image file, or in a folder that is used instead of one.
func Open(file, at string, look func(dir string) error) error {
	s, err := os.Stat(file)
	if err != nil {
		return err
	}
	if s.IsDir() {
		return look(file)
	}
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	ctl, err := os.OpenFile("/dev/loop-control", os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer ctl.Close()
	for range 20 { // someone else may take the same one
		n, err := unix.IoctlRetInt(int(ctl.Fd()), unix.LOOP_CTL_GET_FREE)
		if err != nil {
			return err
		}
		dev := fmt.Sprintf("/dev/loop%d", n)
		l, err := os.OpenFile(dev, os.O_RDONLY, 0)
		if err != nil {
			return err
		}
		c := unix.LoopConfig{Fd: uint32(f.Fd()), Info: unix.LoopInfo64{Flags: unix.LO_FLAGS_READ_ONLY | unix.LO_FLAGS_AUTOCLEAR}}
		err = unix.IoctlLoopConfigure(int(l.Fd()), &c)
		if errors.Is(err, unix.EBUSY) {
			l.Close()
			continue
		}
		if err == nil {
			err = See(dev, at, []string{"btrfs", "xfs"}, look)
		}
		l.Close() // it goes with the last one who has it open
		return err
	}
	return errors.New("no loop device is free")
}
