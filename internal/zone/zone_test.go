package zone

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestFollow(t *testing.T) {
	old := time.Local
	defer func() { time.Local = old }()
	const all = "/usr/share/zoneinfo/"
	if _, err := os.Stat(all + "Asia/Tokyo"); err != nil {
		t.Skip("no time zones here")
	}
	f := filepath.Join(t.TempDir(), "localtime")
	at := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	for z, want := range map[string]int{"Asia/Tokyo": 21, "America/New_York": 8, "UTC": 12} {
		os.Remove(f)
		if err := os.Symlink(all+z, f); err != nil {
			t.Fatal(err)
		}
		follow(f)
		if h := at.Local().Hour(); h != want {
			t.Errorf("%s: %d o'clock, not %d", z, h, want)
		}
	}
	os.Remove(f) // then it stays
	follow(f)
}
