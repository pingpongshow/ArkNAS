package share

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"arrayinspect/internal/mnt"
)

// The shares with the real mergerfs, while disks come and go. test/shares.sh runs it.
func TestShow(t *testing.T) {
	bin := os.Getenv("MERGERFS")
	if bin == "" {
		t.Skip("MERGERFS isn't set")
	}
	top := t.TempDir()
	var server *exec.Cmd
	h := &Linux{At: top + "/user", Run: top + "/run", Start: func(a []string) error {
		server = exec.Command(bin, a...)
		server.Stdout, server.Stderr = os.Stdout, os.Stderr
		return server.Start()
	}}
	st := &Storage{}
	m := &Manager{Dir: top + "/shares", Persist: func() error { return nil }, Storage: func() Storage { return *st }, Host: h}
	mnt.OnLeave(m.Leave)
	defer mnt.OnLeave(func(string) func() { return func() {} })
	m.Load()
	attach := func(name string) string {
		d := top + "/" + name
		os.Mkdir(d, 0o755)
		must(t, syscall.Mount("tmpfs-"+name, d, "tmpfs", 0, "size=32m"))
		return d
	}
	defer func() {
		for _, d := range []string{"user", "cache", "disk1", "disk2"} {
			syscall.Unmount(top+"/"+d, syscall.MNT_DETACH)
		}
		server.Process.Kill()
	}()
	must(t, m.Sync()) // nothing to show
	if _, up := mnt.Table()[h.At]; up {
		t.Error("it's shown without any storage")
	}
	st.Pools = []Pool{{"cache", attach("cache"), 0}}
	must(t, m.Sync())
	apps := Usual("apps")
	apps.Place.Primary = "pool:cache"
	must(t, m.Set(apps))
	save := func(p, text string) { t.Helper(); must(t, os.WriteFile(h.At+"/"+p, []byte(text), 0o644)) }
	read := func(p string) string { b, _ := os.ReadFile(h.At + "/" + p); return string(b) }
	save("apps/settings", "one")
	if fi, err := os.Stat(h.At + "/apps"); err != nil || fi.Mode().Perm() != 0o777 || fi.Sys().(*syscall.Stat_t).Uid != uid {
		t.Error(fi, err)
	}

	// The array starts.
	st.Array, st.Disks = true, []Disk{{1, attach("disk1")}, {2, attach("disk2")}}
	must(t, m.Sync())
	media := Usual("media")
	media.Place.Include = []string{"disk2"}
	must(t, m.Set(media))
	save("media/film", "two")
	if b, _ := os.ReadFile(top + "/disk2/media/film"); string(b) != "two" || read("apps/settings") != "one" {
		t.Error("wrong files")
	}
	media.Place.Include, media.Place.Exclude = nil, []string{"disk2"}
	must(t, m.Set(media))
	save("media/other", "three")
	if b, _ := os.ReadFile(top + "/disk1/media/other"); string(b) != "three" {
		t.Error("the new rules aren't used")
	}

	// A disk is unmounted while someone looks at the shares, and refuses while a file is open.
	watcher, err := os.Open(h.At + "/media")
	must(t, err)
	f, err := os.Open(h.At + "/media/film")
	must(t, err)
	done := mnt.Leaving(top + "/disk2")
	if err := syscall.Unmount(top+"/disk2", 0); err != syscall.EBUSY {
		t.Error("a disk with an open file was unmounted:", err)
	}
	if who := mnt.Users(top + "/disk2"); len(who) == 0 || !strings.Contains(strings.Join(who, ", "), "share.test") {
		t.Errorf("%q", who)
	}
	done()
	must(t, m.Sync())
	if read("media/film") != "two" {
		t.Error("the disk isn't shown again")
	}
	f.Close()
	unmount := func(dir string) error {
		defer mnt.Leaving(dir)()
		var err error
		for range 20 {
			if err = syscall.Unmount(dir, 0); err == nil {
				return nil
			}
			time.Sleep(50 * time.Millisecond)
		}
		return err
	}
	must(t, unmount(top+"/disk2"))
	st.Disks = st.Disks[:1]
	must(t, m.Sync())
	if read("media/film") != "" || read("media/other") != "three" {
		t.Error("wrong files after a disk is gone")
	}

	// A disk becomes read-only and recovers.
	must(t, syscall.Mount("", top+"/disk1", "", syscall.MS_REMOUNT|syscall.MS_RDONLY, ""))
	if err := os.WriteFile(h.At+"/media/more", nil, 0o644); err == nil {
		t.Error("written to a read-only disk")
	}
	must(t, syscall.Mount("", top+"/disk1", "", syscall.MS_REMOUNT, ""))
	must(t, m.Sync())
	save("media/more", "four")

	// mergerfs ends by itself: the next look starts it again.
	watcher.Close()
	must(t, server.Process.Kill())
	server.Wait()
	must(t, m.Sync())
	if read("media/other") != "three" {
		t.Error("it wasn't started again")
	}

	// The daemon is restarted. mergerfs goes on.
	was := server.Process.Pid
	*h = Linux{At: h.At, Run: h.Run, Start: h.Start}
	m.Load()
	must(t, m.Sync())
	if server.Process.Pid != was {
		t.Error("it was started again without need")
	}

	// All storage goes, although a program still has the folder open.
	watcher, err = os.Open(h.At)
	must(t, err)
	must(t, unmount(top+"/disk1"))
	st.Array, st.Disks = false, nil
	must(t, unmount(top+"/cache"))
	ps := st.Pools
	st.Pools = nil
	must(t, m.Sync())
	if es, _ := os.ReadDir(h.At); len(es) > 0 {
		t.Errorf("still there: %v", es)
	}
	if err := os.WriteFile(h.At+"/lost", nil, 0o644); err == nil {
		t.Error("a file was written to nowhere")
	}
	watcher.Close()
	for range 20 { // it needs a moment to be let go
		must(t, m.Sync())
		if _, up := mnt.Table()[h.At]; !up {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if _, err := os.Stat(h.At); !os.IsNotExist(err) {
		t.Error("an empty folder is left:", err)
	}
	attach("cache")
	st.Pools = ps
	must(t, m.Sync())
	es, err := os.ReadDir(filepath.Dir(h.At))
	must(t, err)
	if !slices.ContainsFunc(es, func(e os.DirEntry) bool { return e.Name() == "user" }) {
		t.Error(fmt.Sprint(es))
	}
}
