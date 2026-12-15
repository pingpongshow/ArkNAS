package manage

import "testing"

func TestTouches(t *testing.T) {
	for _, c := range []struct {
		path, used string
		own, want  bool
	}{
		{"/mnt/user/Media", "/mnt/user/Media", false, true},
		{"/mnt/disk1/Media", "/mnt/user/Media/Films", false, true}, // a folder around it, on one disk
		{"/mnt/user/Media/Films/a.mkv", "/mnt/user/Media", false, false},
		{"/mnt/cache/appdata/db/data", "/mnt/user/appdata/db", false, true},
		{"/mnt/user/appdata/dbx", "/mnt/user/appdata/db", false, false},
		{"/mnt/user/Backups/x", "/mnt/user/Backups", true, true},
		{"/mnt/disks/a/x", "/mnt/user/x", false, false},
		{"/mnt/user/a", "/var/run", true, false},
		{"/mnt/pool/.zfs/snapshot/a/b", "/mnt/user/.zfs", true, false},
	} {
		if got := touches(c.path, c.used, c.own); got != c.want {
			t.Errorf("%+v: %v", c, got)
		}
	}
}
