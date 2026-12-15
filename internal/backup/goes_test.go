package backup

import "testing"

// A drive with backups can come from anywhere, so nothing that it says may lead out of the storage.
func TestGoes(t *testing.T) {
	u := []Unit{{Name: "Photos", Of: "/mnt/user/Photos"}, {Name: "pool/work", Of: "/mnt/fast/work"}, {Name: "Bad", Of: "/mnt/../etc/cron.d"}, {Name: "Bad2", Of: "/mnt/user/a/../../../etc"}, {Name: "All", Of: "/mnt/user"}, {Name: "Out", Of: "/etc"}}
	for p, want := range map[string]string{"Photos": "/mnt/user/Photos", "Photos/2024/a": "/mnt/user/Photos/2024/a", "pool/work/x": "/mnt/fast/work/x",
		"Bad/x": "", "Bad2/x": "", "All/x": "", "Out/x": "", "Photos/../../../etc": "", "../x": "", "/etc": "", "Other": ""} {
		if at, err := goes(Wish{}, u, p); at != want || (err == nil) != (want != "") {
			t.Errorf("%s: %q %v", p, at, err)
		}
	}
	if at, err := goes(Wish{To: "/mnt/user/New"}, u, "../../../etc/x"); err == nil {
		t.Error(at)
	}
	if at, err := goes(Wish{To: "/mnt/user/New"}, u, "Bad/x"); at != "/mnt/user/New/Bad/x" || err != nil {
		t.Error(at, err)
	}
}
