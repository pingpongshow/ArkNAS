package docker

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"arrayinspect/internal/mnt"
)

// Layer lets Docker work with the images and volumes in Unraid's docker.img without changing
// that file. The kernel keeps every change in a file of our own, and only reads Unraid's.
type Layer struct {
	Image string `json:"image"` // Unraid's file
	Store string `json:"store"` // our folder with the changes, on a pool
	At    string `json:"at"`    // where both together are seen
}

const (
	layerName = "arknas-trial"
	layerDev  = "/dev/mapper/" + layerName
	// Was has what belonged to Unraid's own containers. Docker would start them otherwise.
	Was = ".unraid"
)

// Home is where Docker keeps its files: in the system folder, which is always the share
// system of a pool and never shared on the network. Not in its folder docker, where Unraid keeps
// its file docker.img.
func Home(pool string) string { return "/mnt/" + pool + "/system/containers" }

// OldHome is where versions before 1.0.6 kept them, at the top of a pool.
func OldHome(pool string) string { return "/mnt/" + pool + "/.arknas-docker" }

// HomeOf is where Docker's files are on a pool now: at the old place until they are carried to
// the system folder, which waits while Unraid's file is tried, or the system folder isn't known.
func HomeOf(pool string) string {
	if _, err := os.Lstat(Home(pool)); err != nil {
		if st, err := os.Lstat(OldHome(pool)); err == nil && st.IsDir() {
			return OldHome(pool)
		}
	}
	return Home(pool)
}

// Leftover is what stays where Docker's files were, after they were carried to another place:
// a folder, and with ZFS its datasets. It's deleted once Docker runs at the new place.
type Leftover struct {
	Home string `json:"home,omitempty"`
	Set  string `json:"set,omitempty"`
	// Kept is a folder that stays, because its images couldn't go along. Nobody deletes it but
	// the admin.
	Kept string `json:"kept,omitempty"`
}

// Store is where the changes are, on a pool. Like each name with a dot, shares don't show it.
func Store(pool string) string { return "/mnt/" + pool + "/.arknas-trial" }

// Below finds the file behind a path below /mnt/user, so that it isn't read through all
// layers of the shares.
func Below(path string) string {
	rest, ok := strings.CutPrefix(filepath.Clean(path), "/mnt/user/")
	if !ok {
		return filepath.Clean(path)
	}
	at, _ := filepath.Glob("/mnt/*")
	for _, d := range at {
		if n := filepath.Base(d); n == "user" || n == "user0" || n == "disks" || n == "remotes" {
			continue
		}
		if s, err := os.Lstat(filepath.Join(d, rest)); err == nil && s.Mode().IsRegular() {
			return filepath.Join(d, rest)
		}
	}
	return filepath.Clean(path)
}

// Driver is the way in which Docker keeps the images that are in its folder, or "" if that's
// one that can't be used here.
func Driver(dir string) string {
	for _, d := range []string{"overlay2", "btrfs"} {
		b, err := os.ReadFile(filepath.Join(dir, "image", d, "repositories.json"))
		var x struct{ Repositories map[string]any }
		if err == nil && json.Unmarshal(b, &x) == nil && len(x.Repositories) > 0 {
			return d
		}
	}
	return ""
}

func run(name string, args ...string) (string, error) {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("%s: %s", name, cmpOr(strings.TrimSpace(string(out)), err.Error()))
	}
	return string(out), nil
}

func cmpOr(a, b string) string {
	if a == "" {
		return b
	}
	return a
}

func (s Daemon) layer() Layer { return Layer{Below(s.Copy), Store(s.Pool), HomeOf(s.Pool)} }

func (l Layer) on() bool { return mnt.Table()[l.At] == layerDev }

// print tells whether Unraid has used its file since. The changes don't fit to it any more then.
func (l Layer) print() (string, error) {
	s, err := os.Stat(l.Image)
	if err != nil {
		return "", fmt.Errorf("Unraid's file with the images isn't there: %w", err)
	}
	if !s.Mode().IsRegular() {
		return "", fmt.Errorf("%s isn't a file", l.Image)
	}
	return fmt.Sprintf("%s %d %d\n", l.Image, s.Size(), s.ModTime().UnixNano()), nil
}

// On makes it ready. Doing it twice changes nothing.
func (l Layer) On() error {
	if l.on() {
		return l.prepare()
	}
	if _, err := os.Stat(layerDev); err == nil { // a stop that was cut short
		if err := l.Off(); err != nil {
			return err
		}
	}
	now, err := l.print()
	if err != nil {
		return err
	}
	changes, mark := filepath.Join(l.Store, "changes"), filepath.Join(l.Store, "made-for")
	if b, _ := os.ReadFile(mark); string(b) != now {
		if err := os.RemoveAll(l.Store); err != nil {
			return err
		}
		if err := os.Mkdir(l.Store, 0o700); err != nil {
			return err
		}
		f, err := os.OpenFile(changes, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		size, _ := f.Seek(0, 0)
		if s, e := os.Stat(l.Image); e == nil {
			size = s.Size()
		}
		// Room for every block, and for the list of them. It only takes up what is written.
		err = errors.Join(f.Truncate(size+size/50+64<<20), f.Sync(), f.Close())
		if err == nil {
			err = write(mark, []byte(now))
		}
		if err != nil {
			return err
		}
	}
	if _, err := run("modprobe", "dm-snapshot"); err != nil {
		return err
	}
	var loops []string
	defer func() { // from now on they end together with what uses them
		for _, d := range loops {
			run("losetup", "--detach", d)
		}
	}()
	loop := func(args ...string) (string, error) {
		out, err := run("losetup", append([]string{"--find", "--show"}, args...)...)
		if err != nil {
			return "", err
		}
		loops = append(loops, strings.TrimSpace(out))
		return strings.TrimSpace(out), nil
	}
	old, err := loop("--read-only", l.Image)
	if err != nil {
		return err
	}
	ours, err := loop(changes)
	if err != nil {
		return err
	}
	n, err := run("blockdev", "--getsz", old)
	if err != nil {
		return err
	}
	if _, err := run("dmsetup", "create", layerName, "--table", fmt.Sprintf("0 %s snapshot %s %s P 32", strings.TrimSpace(n), old, ours)); err != nil {
		return err
	}
	if err := os.MkdirAll(l.At, 0o710); err != nil {
		return errors.Join(err, l.Off())
	}
	for _, k := range []string{"btrfs", "xfs,nouuid", "ext4"} {
		kind, more, _ := strings.Cut(k, ",")
		if _, err = run("mount", "-t", kind, "-o", strings.TrimSuffix("noatime,"+more, ","), layerDev, l.At); err == nil {
			break
		}
	}
	if err == nil {
		err = l.prepare()
	}
	if err != nil {
		return errors.Join(fmt.Errorf("Unraid's images can't be used: %w", err), l.Off())
	}
	return nil
}

// prepare puts aside what is Unraid's alone: its containers and networks. Ours are made anew
// from the same images, with the same folders and volumes.
func (l Layer) prepare() error {
	was := filepath.Join(l.At, Was)
	if _, err := os.Stat(filepath.Join(was, "done")); err == nil {
		return nil
	}
	if Driver(l.At) == "" {
		return errors.New("there are no images in it that this version of Docker can read")
	}
	if err := os.MkdirAll(was, 0o700); err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(was, "containers")); err != nil {
		if err := os.Rename(filepath.Join(l.At, "containers"), filepath.Join(was, "containers")); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	if b, err := os.ReadFile(filepath.Join(l.At, "unraid-autostart")); err == nil {
		if err := write(filepath.Join(was, "unraid-autostart"), b); err != nil {
			return err
		}
	}
	more, _ := filepath.Glob(filepath.Join(l.At, "image", "*", "layerdb", "mounts"))
	for _, n := range []string{"network", "buildkit", "swarm", "containerd", "runtimes", "tmp"} {
		more = append(more, filepath.Join(l.At, n))
	}
	for _, d := range more {
		if err := os.RemoveAll(d); err != nil {
			return err
		}
	}
	return write(filepath.Join(was, "done"), nil)
}

// Off closes it. The changes stay for the next time.
func (l Layer) Off() error {
	if l.on() {
		if _, err := run("umount", l.At); err != nil {
			return err
		}
	}
	if _, err := os.Stat(layerDev); err == nil {
		if _, err := run("dmsetup", "remove", "--retry", layerName); err != nil {
			return err
		}
	}
	return nil
}

// Drop closes it and forgets all changes.
func (l Layer) Drop() error {
	if err := l.Off(); err != nil {
		return err
	}
	return os.RemoveAll(l.Store)
}

// Volumes copies the volumes with everything that containers have kept in them since to the
// folder that Docker uses after the trial. What is there already stays.
func (l Layer) Volumes(home string, step func(name string)) error {
	from, to := filepath.Join(l.At, "volumes"), filepath.Join(home, "volumes")
	es, err := os.ReadDir(from)
	if os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	if err := os.MkdirAll(to, 0o701); err != nil {
		return err
	}
	for _, e := range es {
		n := e.Name()
		file := n == "metadata.db"                 // Docker's notes about them
		if !file && (!e.IsDir() || len(n) == 64) { // one without a name belongs to a container that is gone
			continue
		}
		if _, err := os.Lstat(filepath.Join(to, n)); err == nil {
			continue
		}
		step(n)
		tmp := filepath.Join(to, ".arriving")
		if err := os.RemoveAll(tmp); err != nil {
			return err
		}
		if _, err := run("cp", "-a", "--", filepath.Join(from, n), tmp); err != nil {
			return errors.Join(fmt.Errorf("the files of the volume %s can't be copied: %w", n, err), os.RemoveAll(tmp))
		}
		if err := os.Rename(tmp, filepath.Join(to, n)); err != nil {
			return err
		}
	}
	_, err = run("sync", "-f", to)
	return err
}

// Forget removes what Docker has on its pool after a trial. all is for a folder that was made
// during the trial, with images of its own.
func Forget(s Daemon, all bool) error {
	l := s.layer()
	if err := l.Off(); err != nil {
		return err
	}
	if err := os.RemoveAll(l.Store); err != nil {
		return err
	}
	if !all {
		os.Remove(l.At) // only if it's empty
		return nil
	}
	if from := mnt.Table()["/mnt/"+s.Pool]; from != "" && !strings.HasPrefix(from, "/") { // ZFS
		if _, err := run("zfs", "list", "-H", "-o", "name", from+"/arknas-docker"); err == nil {
			if _, err := run("zfs", "destroy", "-r", from+"/arknas-docker"); err != nil {
				return err
			}
		}
	}
	return os.RemoveAll(l.At)
}

// Stay ends the use of Unraid's file, and keeps the volumes. at is a free place for a moment.
// Docker must be off.
func Stay(s Daemon, at string, step func(volume string)) error {
	l := s.layer()
	if err := l.Off(); err != nil {
		return err
	}
	home := l.At
	l.At = at
	if err := l.On(); err != nil {
		return err
	}
	if err := l.Volumes(home, step); err != nil {
		return errors.Join(err, l.Off())
	}
	if err := l.Drop(); err != nil {
		return err
	}
	return os.Remove(at)
}

// Unraids is the folder with what belonged to Unraid's containers, while its file is in use.
func (s Daemon) Unraids() string {
	if l := s.layer(); s.Copy != "" && l.on() {
		return filepath.Join(l.At, Was)
	}
	return ""
}

const layerFile = "/run/arknas/docker/layer.json"

// LayerService is what systemd calls before Docker starts and after it ended.
func LayerService(on bool) error {
	b, err := os.ReadFile(layerFile)
	if os.IsNotExist(err) {
		return nil
	}
	var l Layer
	if err == nil {
		err = json.Unmarshal(b, &l)
	}
	if err != nil {
		return err
	}
	if on {
		return l.On()
	}
	return l.Off()
}
