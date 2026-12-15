package stickmaker

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"arrayinspect/internal/stick"

	"golang.org/x/sys/unix"
)

func word(p string) string { b, _ := os.ReadFile(p); return strings.TrimSpace(string(b)) }

// parts are the kernel's names of a drive and what is on it.
func parts(id string) []string {
	out := []string{id}
	ds, _ := filepath.Glob("/sys/block/" + id + "/" + id + "*")
	for _, d := range ds {
		out = append(out, filepath.Base(d))
	}
	return out
}

// places says where a drive is open: by device numbers, so that links don't matter.
func places(id string) (out []string) {
	nums := map[string]bool{}
	for _, p := range parts(id) {
		nums[word("/sys/class/block/"+p+"/dev")] = true
	}
	for _, l := range strings.Split(word("/proc/self/mountinfo"), "\n") {
		if f := strings.Fields(l); len(f) > 4 && nums[f[2]] {
			out = append(out, strings.ReplaceAll(f[4], `\040`, " "))
		}
	}
	return out
}

// running reports whether ArkNAS itself runs from this stick. It isn't mounted then, because
// ArkNAS works from memory, so nothing else would show it. Whatever can't be read, and a
// copy with the same number, counts as the stick too.
func running(id, name string) bool {
	if id == "" {
		return false
	}
	got, err := stick.DiskID(name)
	if err != nil {
		return !errors.Is(err, stick.ErrNoTable)
	}
	return strings.EqualFold(got, id)
}

// own is the number of the stick that ArkNAS was started from, or nothing on other systems.
func own(cmdline string) (id string) {
	for _, f := range strings.Fields(cmdline) {
		if v, ok := strings.CutPrefix(f, "arknas.id="); ok {
			id = v
		}
	}
	return id
}

// Disks lists the drives of this computer.
func Disks() ([]Disk, error) {
	ds, err := os.ReadDir("/sys/block")
	if err != nil {
		return nil, err
	}
	me := own(word("/proc/cmdline"))
	var out []Disk
	for _, e := range ds {
		id, dir := e.Name(), "/sys/block/"+e.Name()
		at, _ := filepath.EvalSymlinks(dir)
		n, _ := strconv.ParseInt(word(dir+"/size"), 10, 64)
		if n == 0 || strings.Contains(at, "/virtual/") {
			continue
		}
		d := Disk{ID: id, Name: strings.Join(strings.Fields(word(dir+"/device/vendor")+" "+word(dir+"/device/model")), " "), Bytes: n * 512,
			USB: strings.Contains(at, "/usb"), Removable: word(dir+"/removable") == "1", ReadOnly: word(dir+"/ro") == "1"}
		for p := at; len(p) > len("/sys/devices"); p = filepath.Dir(p) { // the stick's own number is further up
			if s := word(p + "/serial"); s != "" {
				d.Serial = s
				break
			}
		}
		for _, p := range parts(id) {
			if h, _ := os.ReadDir("/sys/class/block/" + p + "/holders"); len(h) > 0 {
				d.System = true
			}
		}
		if d.USB && running(me, id) { // others aren't offered anyway, and looking would wake them
			d.System = true
		}
		for _, p := range places(id) {
			d.Volumes = append(d.Volumes, p)
			// Where desktops put sticks, and where people do. Everything else belongs to the system.
			if !slices.ContainsFunc([]string{"/media/", "/run/media/", "/mnt/"}, func(x string) bool { return strings.HasPrefix(p+"/", x) }) {
				d.System = true
			}
		}
		out = append(out, d)
	}
	return out, nil
}

type raw struct{ *os.File }

func (r raw) Settle() error {
	if err := r.Sync(); err != nil {
		return err
	}
	return unix.IoctlSetInt(int(r.Fd()), unix.BLKFLSBUF, 0)
}

// Open lets go of what is on the drive and opens it as a whole. The kernel refuses if
// anything still uses it.
func Open(d Disk) (Raw, error) {
	for _, p := range places(d.ID) {
		if err := unix.Unmount(p, 0); err != nil {
			return nil, fmt.Errorf("%s is being used. Close everything that uses the stick", p)
		}
	}
	f, err := os.OpenFile("/dev/"+d.ID, os.O_RDWR|os.O_EXCL, 0)
	if errors.Is(err, syscall.EBUSY) {
		return nil, errors.New("something still uses the stick")
	} else if err != nil {
		return nil, err
	}
	return raw{f}, nil
}

// Done makes the computer look at the stick anew.
func Done(d Disk) { exec.Command("blockdev", "--rereadpt", "/dev/"+d.ID).Run() }

// Admin reports whether this program may write to drives, and Again starts it so that it may.
func Admin() bool { return os.Geteuid() == 0 }

func Again(args []string) error { return sudo(args) }
