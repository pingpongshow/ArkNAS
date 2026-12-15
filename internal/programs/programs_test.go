package programs

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func put(t *testing.T, f, s string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(f), 0o755)
	if err := os.WriteFile(f, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestOwner(t *testing.T) {
	id := strings.Repeat("0a", 32)
	for in, want := range map[string]string{
		"0::/docker.slice/docker-" + id + ".scope":                                    "container " + id,
		"0::/docker.slice/docker-" + id + ".scope/init":                               "container " + id,
		"0::/docker/" + id:                                                            "container " + id,
		`0::/machine.slice/machine-qemu\x2d3\x2dWindows\x2011.scope/libvirt/emulator`: "vm Windows 11",
		"0::/system.slice/arknas-manager.service":                                     "service arknas-manager",
		`0::/system.slice/system-getty.slice/getty@tty1.service`:                      "service getty@tty1",
		"0::/user.slice/user-0.slice/session-4.scope":                                 "person ",
		"0::/init.scope": "system ",
		"":               "system ",
		"12:cpu:/x\n0::/system.slice/smbd.service": "service smbd",
	} {
		if of, n := owner(in); of+" "+n != want {
			t.Errorf("%s: %q %q, not %q", in, of, n, want)
		}
	}
}

func TestLook(t *testing.T) {
	root := t.TempDir()
	proc := root + "/proc"
	put(t, root+"/etc/passwd", "root:x:0:0::/:\nnobody:x:99:100::/:\n")
	put(t, proc+"/stat", "cpu 1\nbtime 1700000000\n")
	put(t, proc+"/meminfo", "MemTotal: 2048 kB\n")
	one := func(id, name, parent, ticks, uid, cmd, group string) {
		put(t, proc+"/"+id+"/stat", id+" ("+name+") S "+parent+" 1 1 0 -1 0 0 0 0 0 "+ticks+" 0 0 0 20 0 4 0 500 1000 25 0 0 0")
		put(t, proc+"/"+id+"/status", "Name: x\nUid:\t"+uid+"\t"+uid+"\t"+uid+"\t"+uid+"\n")
		put(t, proc+"/"+id+"/cmdline", cmd)
		put(t, proc+"/"+id+"/cgroup", group)
	}
	one("2", "kthreadd", "0", "5", "0", "", "0::/")
	one("30", "evil) R 1 (x", "1", "100", "99", "/bin/evil\x00a b\x00", "0::/docker.slice/docker-"+strings.Repeat("ab", 32)+".scope")
	one("31", "quiet", "1", "7", "1234", "quiet\x00", "0::/system.slice/q.service")
	v := &Viewer{Proc: proc, Cores: 4, Boxes: func() map[string]string { return map[string]string{strings.Repeat("ab", 32): "jelly"} }}
	_, v.was = v.read(nil, 1)
	v.when = time.Now().Add(-2 * time.Second)
	one("30", "evil) R 1 (x", "1", "200", "99", "/bin/evil\x00a b\x00", "0::/docker.slice/docker-"+strings.Repeat("ab", 32)+".scope")
	x := v.Look(context.Background())
	if len(x.Programs) != 3 || x.Memory != 2<<20 {
		t.Fatalf("%+v", x)
	}
	p := x.Programs[0]
	if p.Name != "evil) R 1 (x" || p.Owner != "jelly" || p.Of != "container" || p.User != "nobody" || p.CPU < 45 || p.CPU > 51 || p.Threads != 4 || p.Command != "/bin/evil a b" || p.Since.Unix() != 1700000005 || p.Memory != 25*uint64(os.Getpagesize()) {
		t.Errorf("%+v", p)
	}
	for _, p := range x.Programs[1:] {
		if p.PID == 2 && p.Of != "kernel" || p.PID == 31 && (p.User != "1234" || p.Owner != "q" || p.CPU != 0) {
			t.Errorf("%+v", p)
		}
	}
}

func TestDrivers(t *testing.T) {
	root := t.TempDir()
	put(t, root+"/proc/modules", "xfs 100 2 - Live 0x0\nmd_nonraid 300 1 xfs, Live 0x0 (OE)\nahci 50 0 - Live 0x0\n")
	put(t, root+"/sys/module/md_nonraid/taint", "OE\n")
	os.MkdirAll(root+"/sys/module/ahci", 0o755)
	os.MkdirAll(root+"/sys/drv/ahci", 0o755)
	os.Symlink(root+"/sys/module/ahci", root+"/sys/drv/ahci/module")
	os.MkdirAll(root+"/sys/bus/pci/devices/0000:00:17.0", 0o755)
	os.Symlink(root+"/sys/drv/ahci", root+"/sys/bus/pci/devices/0000:00:17.0/driver")
	ds := Drivers(root+"/proc", root+"/sys", func(n []string) string {
		return "filename:       /lib/modules/x/ahci.ko.zst\nversion:        3.0\ndescription:    AHCI: SATA\nfilename:       /lib/modules/x/md-nonraid.ko\ndescription:    array\nfilename: (builtin)\ndescription: nothing\n"
	})
	if len(ds) != 3 || ds[0].Name != "ahci" || len(ds[0].Devices) != 1 || ds[0].Says != "AHCI: SATA" || ds[0].Version != "3.0" || ds[1].Says != "array" || !ds[1].Foreign || ds[2].Foreign || len(ds[1].By) != 1 || ds[2].Says != "" {
		t.Errorf("%+v", ds)
	}
}
