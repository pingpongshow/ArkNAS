package programs

import (
	"context"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
)

func one(t *testing.T, proc, id, name, parent, cmd, group, more string) {
	put(t, proc+"/"+id+"/stat", id+" ("+name+") S "+parent+" 1 1 0 -1 0 0 0 0 0 0 0 0 0 20 0 4 0 500 1000 25 0 0 0")
	put(t, proc+"/"+id+"/status", "Uid:\t0\t0\t0\t0\n"+more)
	put(t, proc+"/"+id+"/cmdline", cmd)
	put(t, proc+"/"+id+"/cgroup", group)
}

func TestGroups(t *testing.T) {
	root := t.TempDir()
	proc, box := root+"/proc", "0::/docker.slice/docker-"+strings.Repeat("ab", 32)+".scope"
	put(t, root+"/etc/passwd", "root:x:0:0::/:\n")
	put(t, proc+"/stat", "btime 1700000000\n")
	one(t, proc, "1", "systemd", "0", "init", "0::/init.scope", "RssAnon: 1 kB\n")
	one(t, proc, "20", "arknas-manager", "1", "m", "0::/system.slice/arknas-manager.service", "RssAnon: 10 kB\n")
	one(t, proc, "30", "db", "1", "db", box, "RssAnon: 100 kB\nRssShmem: 50 kB\n")
	one(t, proc, "31", "db", "30", "db", box, "RssAnon: 100 kB\nRssShmem: 40 kB\n")
	one(t, proc, "40", "qemu", "1", "q", `0::/machine.slice/machine-qemu\x2d3\x2dWin.scope`, "RssAnon: 1 kB\nHugetlbPages: 1000 kB\n")
	for _, p := range []string{"1", "20", "30", "31", "40"} {
		os.MkdirAll(proc+"/"+p+"/ns", 0o755)
		n := "net:[1]"
		if p[0] == '3' {
			n = "net:[2]"
		}
		os.Symlink(n, proc+"/"+p+"/ns/net")
	}
	dev := func(n string) {
		put(t, proc+"/30/net/dev", "Inter-| x\n face | y\n    lo: 9 0 0 0 0 0 0 0 9 0\n  eth0: "+n+"000 1 0 0 0 0 0 0 5000 1\n")
		put(t, proc+"/31/net/dev", text(proc+"/30/net/dev"))
		put(t, root+"/sys/class/net/vnet3/statistics/rx_bytes", n+"000")
		put(t, root+"/sys/class/net/vnet3/statistics/tx_bytes", "7")
		put(t, proc+"/30/io", "rchar: 5\nread_bytes: "+n+"000\nwrite_bytes: 0\n")
	}
	put(t, proc+"/40/fdinfo/9", "pos: 0\niff:\tvnet3\n")
	dev("10")
	v := &Viewer{Proc: proc, Cores: 4, Boxes: func() map[string]string { return map[string]string{strings.Repeat("ab", 32): "data"} }}
	first, was := v.read(nil, 1)
	v.was, v.nets, v.when = was, v.networks(first), time.Now().Add(-10*time.Second)
	dev("30")
	x := v.Look(context.Background())
	got := map[string]Group{}
	for _, g := range x.Groups {
		got[g.ID] = g
	}
	if g := got["container:data"]; g.Memory != 250<<10 || g.Count != 2 || !g.Net || g.In < 1900 || g.In > 2100 || g.Out != 0 || g.Read < 1900 || g.Read > 2100 {
		t.Errorf("%+v", g)
	}
	if g := got["vm:Win"]; g.Memory != 1001<<10 || g.In != 0 || g.Out < 1900 || !g.Net {
		t.Errorf("%+v", g)
	}
	if g := got["arknas"]; g.Count != 2 || g.Net {
		t.Errorf("%+v", g)
	}
}

func TestOneAndEnd(t *testing.T) {
	root := t.TempDir()
	proc, box := root+"/proc", "0::/docker.slice/docker-"+strings.Repeat("ab", 32)+".scope"
	put(t, proc+"/stat", "btime 1700000000\n")
	one(t, proc, "1", "systemd", "0", "init", "0::/init.scope", "")
	put(t, proc+"/1/mountinfo", "20 1 9:1 / /mnt/disk1 rw - xfs /dev/md1p1 rw\n21 1 0:50 / /mnt/user rw - fuse.mergerfs x rw\n22 1 0:60 /@a /mnt/my\\040pool rw - btrfs x rw\n")
	one(t, proc, "20", "mergerfs", "1", "m", "0::/system.slice/arknas-storage.service", "")
	one(t, proc, "30", "play", "1", "play", box, "")
	one(t, proc, "31", "child", "30", "c", box, "")
	put(t, proc+"/30/mountinfo", "5 1 0:99 / / rw - overlay x rw\n6 1 0:50 /Films /media rw - fuse.mergerfs x rw\n7 1 0:60 /@a/app /config rw - btrfs x rw\n")
	link := func(pid, n, to string) {
		os.MkdirAll(proc+"/"+pid+"/fd", 0o755)
		os.Symlink(to, proc+"/"+pid+"/fd/"+n)
	}
	link("30", "1", "/media/a b.mkv")
	link("30", "2", "/config/x.db")
	link("30", "3", "/usr/bin/play")
	link("30", "4", "socket:[5]")
	link("20", "1", "/mnt/disk1/Films/a b.mkv")
	link("20", "2", "/mnt/disk2/Films/other.mkv")
	v := &Viewer{Proc: proc, Boxes: func() map[string]string { return map[string]string{strings.Repeat("ab", 32): "jelly"} }}
	x, err := v.One(30)
	if err != nil || strings.Join(x.Files, "|") != "/mnt/my pool/app/x.db|/mnt/user/Films/a b.mkv" || strings.Join(x.Disks, "|") != "disk1|my pool" || x.Children != 1 || x.Owner != "jelly" || x.Fixed != "" {
		t.Errorf("%+v %v", x, err)
	}
	var did []syscall.Signal
	kill = func(_ int, s syscall.Signal) error { did = append(did, s); return nil }
	defer func() { kill = syscall.Kill }()
	if v.End(30, x.Since, false) != nil || v.End(30, x.Since, true) != nil || len(did) != 2 || did[0] != syscall.SIGTERM || did[1] != syscall.SIGKILL {
		t.Errorf("%v", did)
	}
	if v.End(30, x.Since.Add(time.Minute), false) == nil || v.End(20, x.Since, false) == nil || v.End(1, x.Since, true) == nil || v.End(99, x.Since, true) == nil || len(did) != 2 {
		t.Errorf("a program was ended that must stay: %v", did)
	}
}
