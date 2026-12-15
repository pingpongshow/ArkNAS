package unraidcfg

import (
	"os"
	"path/filepath"
	"testing"
)

func put(t *testing.T, dir, name, body string) {
	p := filepath.Join(dir, name)
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestRead(t *testing.T) {
	d := t.TempDir()
	put(t, d, "disk.cfg", "# Generated settings:\r\nstartArray=\"yes\"\r\n")
	put(t, d, "docker.cfg", "DOCKER_ENABLED=\"yes\"\r\nDOCKER_IMAGE_FILE=\"/mnt/user/system/docker.img\"\r\n")
	put(t, d, "pools/fast.cfg", "diskFsType=\"zfs\"\r\ndiskFsProfile=\"mirror\"\r\ndiskId=\"A_1\"\r\ndiskId.1=\"B_2\"\r\ndiskId.10=\"D_4\"\r\ndiskId.2=\"C_3\"\r\ndiskIdSlot=\"-\"\r\n")
	put(t, d, "shares/media.cfg", "shareUseCache=\"yes\"\r\nshareCachePool=\"fast\"\r\nshareExport=\"e\"\r\n")
	put(t, d, "shares/vms.cfg", "shareUseCache=\"only\"\r\nshareCachePool=\"fast\"\r\n")
	put(t, d, "shares/._vms.cfg", "macOS leftovers")
	put(t, d, "plugins/gpustat.plg", "")
	put(t, d, "plugins/mystery.plg", "")
	put(t, d, "plugins/user.scripts/scripts/a/script", "#!/bin/bash\nrsync -a /mnt/user/x /mnt/user/y\n")
	put(t, d, "plugins/user.scripts/scripts/b/script", "#!/bin/bash\n/usr/local/sbin/mover start\n")
	put(t, d, "plugins/compose.manager/projects/stack/name", "stack")
	put(t, d, "plugins/dockerMan/templates-user/my-x.xml", `<?xml version="1.0"?><Container version="2"><Name>x</Name><Repository>a/b</Repository><Privileged>true</Privileged>
<Config Name="Flash" Target="/flash" Default="" Type="Path">/boot</Config></Container>`)
	put(t, d, "go", "#!/bin/bash\n# Start the Management Utility\n/usr/local/sbin/emhttp\nmodprobe x\n")
	put(t, d, "passwd", "root:x:0:0::/root:/bin/bash\nnobody:x:99:100::/:/bin/false\nalex:x:1000:100::/:/bin/false\n")
	c, err := Read(d)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Pools) != 1 || len(c.Pools[0].DiskIDs) != 4 || c.Pools[0].DiskIDs[3] != "D_4" || c.Pools[0].DiskIDs[2] != "C_3" {
		t.Errorf("pools: %+v", c.Pools)
	}
	if len(c.Shares) != 2 || c.Shares[0].Placement() != "fast first, then moved to array" || c.Shares[1].Placement() != "fast only" {
		t.Errorf("shares: %+v", c.Shares)
	}
	if c.Scripts != 2 || c.ScriptIssues != 1 || c.GoLines != 1 || c.Users != 1 || c.Compose != 1 {
		t.Errorf("counts: %+v", c)
	}
	if len(c.Containers) != 1 || !c.Containers[0].Privileged || !c.Containers[0].TouchesBoot {
		t.Errorf("containers: %+v", c.Containers)
	}
	if len(c.Plugins) != 2 || !c.Plugins[0].Covered || c.Plugins[1].Covered {
		t.Errorf("plugins: %+v", c.Plugins)
	}
}

func TestNotUnraid(t *testing.T) {
	if _, err := Read(t.TempDir()); err == nil {
		t.Fatal("an empty folder was accepted")
	}
}
