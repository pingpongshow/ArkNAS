//go:build linux

// Command arknas-runc stands between Docker and the program that starts containers. Before
// a container is made, it asks the storage service whether all folders below /mnt that the
// container gets can be used. A container that starts while its pool is closed would begin
// with empty folders, and make its settings anew.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"arrayinspect/internal/api"
	"arrayinspect/internal/extra"
	"arrayinspect/internal/mnt"
)

const (
	real = "/usr/bin/runc"
	box  = "/run/arknas/box" // here the folders are put for the container
)

// extras has the packages that were loaded.
const extras = "/run/arknas/extra"

// dockerOwn is Docker's own folder in the system folder of a pool.
var dockerOwn = regexp.MustCompile(`^/mnt/[^/]+/system/containers/`)

func main() {
	if filepath.Base(os.Args[0]) == extra.Hook { // Docker only looks whether it's there
		return
	}
	runtime.LockOSThread() // a namespace belongs to a thread, and the one that calls Exec goes on
	if i := slices.IndexFunc(os.Args, func(a string) bool { return a == "create" || a == "run" || a == "restore" }); i > 0 {
		if err := check(bundle(os.Args[i+1:])); err != nil {
			fmt.Fprintln(os.Stderr, err)
			log(err)
			os.Exit(1)
		}
	}
	err := syscall.Exec(real, append([]string{"runc"}, os.Args[1:]...), os.Environ())
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}

// bundle finds the folder with the container's description.
func bundle(args []string) string {
	for i, a := range args {
		if v, ok := strings.CutPrefix(a, "--bundle="); ok {
			return v
		}
		if (a == "--bundle" || a == "-b") && i+1 < len(args) {
			return args[i+1]
		}
	}
	return "."
}

// check looks at each folder below /mnt, and holds on to it. Another container could put a
// link to somewhere else in its place before the container gets it. So the folders that were
// looked at are put into a place that only this program and the container see, and the
// container's description is changed to take them from there.
func check(dir string) error {
	file := filepath.Join(dir, "config.json")
	b, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	var c map[string]any
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	if err := d.Decode(&c); err != nil {
		return err
	}
	changed := false
	if want := extra.Wanted(c, filepath.Base(os.Args[0]) == "runc-nvidia"); want != "" {
		uuids, _ := extra.Cards("/proc")
		if err := extra.Inject(c, dir, extra.Top(extras), want, extra.Nodes(), uuids); err != nil {
			return err
		}
		changed = true
	}
	var root unix.Stat_t
	if err := unix.Stat("/mnt", &root); err != nil {
		return err
	}
	storage := api.Dial(api.Socket)
	storage.Patience = 10 * time.Second
	mounts, _ := c["mounts"].([]any)
	var held []*os.File
	var which []map[string]any
	for _, x := range mounts {
		m, _ := x.(map[string]any)
		src, _ := m["source"].(string)
		p := filepath.Clean(src)
		if !strings.HasPrefix(p, "/mnt/") || strings.Contains(p, "/.arknas-docker/") || dockerOwn.MatchString(p) { // Docker's own. Nobody else gets these
			continue
		}
		var at api.Place
		if err := storage.Do("GET", "/place?path="+url.QueryEscape(p), nil, &at); err != nil {
			return fmt.Errorf("it isn't known whether %s can be used: %w", p, err)
		}
		if !at.Ready {
			return fmt.Errorf("%s can't be used: %s", p, at.Why)
		}
		f, err := mnt.Straight(p)
		if err != nil {
			return fmt.Errorf("the container can't have this folder: %w", err)
		}
		var s unix.Stat_t
		if err := unix.Fstat(int(f.Fd()), &s); err != nil {
			return err
		}
		if s.Dev == root.Dev {
			return fmt.Errorf("%s can't be used: its storage was just closed", p)
		}
		opts, _ := m["options"].([]any)
		if slices.ContainsFunc(opts, func(o any) bool { return o == "shared" || o == "rshared" }) {
			continue // what the container mounts there is to be seen outside, so it has to be the place itself
		}
		held, which = append(held, f), append(which, m)
	}
	if len(held) == 0 {
		if changed {
			return save(file, c)
		}
		return nil
	}
	if err := os.MkdirAll(box, 0o700); err != nil {
		return err
	}
	// What the kernel takes here is what was opened, wherever its path leads by now. It has to
	// be taken before, because the place it's in can't be reached from the new namespace.
	var trees []int
	for _, f := range held {
		t, err := unix.OpenTree(int(f.Fd()), "", unix.OPEN_TREE_CLONE|unix.OPEN_TREE_CLOEXEC|unix.AT_EMPTY_PATH|unix.AT_RECURSIVE)
		if err != nil {
			return fmt.Errorf("%s can't be given to the container: %w", f.Name(), err)
		}
		trees = append(trees, t)
	}
	if err := unix.Unshare(unix.CLONE_NEWNS); err != nil {
		return fmt.Errorf("the container's folders can't be prepared: %w", err)
	}
	if err := errors.Join(unix.Mount("", "/", "", unix.MS_REC|unix.MS_SLAVE, ""), unix.Mount("arknas", box, "tmpfs", unix.MS_NOSUID|unix.MS_NODEV, "mode=700,size=1m")); err != nil {
		return fmt.Errorf("the container's folders can't be prepared: %w", err)
	}
	for i, f := range held {
		to := filepath.Join(box, fmt.Sprint(i))
		if s, err := f.Stat(); err != nil {
			return err
		} else if s.IsDir() {
			err = os.Mkdir(to, 0o700)
			if err != nil {
				return err
			}
		} else if err := os.WriteFile(to, nil, 0o600); err != nil {
			return err
		}
		if err := unix.MoveMount(trees[i], "", unix.AT_FDCWD, to, unix.MOVE_MOUNT_F_EMPTY_PATH); err != nil {
			return fmt.Errorf("%s can't be given to the container: %w", f.Name(), err)
		}
		which[i]["source"] = to
	}
	return save(file, c)
}

func save(file string, c map[string]any) error {
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	if err := os.WriteFile(file+".new", b, 0o600); err != nil {
		return err
	}
	return os.Rename(file+".new", file)
}

// log tells Docker why. It reads this file when the program fails.
func log(err error) {
	for i, a := range os.Args {
		f := ""
		if v, ok := strings.CutPrefix(a, "--log="); ok {
			f = v
		} else if a == "--log" && i+1 < len(os.Args) {
			f = os.Args[i+1]
		}
		if f != "" {
			if o, e := os.OpenFile(f, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); e == nil {
				json.NewEncoder(o).Encode(map[string]string{"level": "error", "msg": err.Error()})
				o.Close()
			}
		}
	}
}
