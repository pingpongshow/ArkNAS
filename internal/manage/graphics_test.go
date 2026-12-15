package manage

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"arrayinspect/internal/graphics"
)

func TestCardPast(t *testing.T) {
	n := 37
	c := &Cards{}
	now := time.Now()
	c.keep(now.Add(-2*time.Hour), nil, []graphics.Card{{Address: "a", Percent: &n}})
	one, two := graphics.Card{Address: "b", Parts: []graphics.Part{{Name: "3d", Busy: 10, Total: 100}, {Name: "video", Busy: 0, Total: 100}}}, graphics.Card{Address: "b", Parts: []graphics.Part{{Name: "3d", Busy: 20, Total: 200}, {Name: "video", Busy: 50, Total: 200}}}
	c.keep(now, []graphics.Card{one}, []graphics.Card{{Address: "a", Percent: &n, Watts: 5}, two})
	if l := c.past["a"]; len(l) != 1 || l[0].Percent != 37 || l[0].Watts != 5 {
		t.Errorf("%+v", l)
	}
	if l := c.past["b"]; len(l) != 1 || l[0].Percent != 50 {
		t.Errorf("%+v", l)
	}
	if cardLoad(two, one) != 0 {
		t.Error("a counter that began anew is no load")
	}
}

func TestCardOf(t *testing.T) {
	r := t.TempDir()
	for _, d := range []string{"/sys/devices/0000:00:02.0", "/sys/class/drm/renderD128", "/proc/driver/nvidia/gpus/0000:01:00.0"} {
		os.MkdirAll(r+d, 0o755)
	}
	os.Symlink(r+"/sys/devices/0000:00:02.0", r+"/sys/class/drm/renderD128/device")
	os.WriteFile(filepath.Join(r, "proc/driver/nvidia/gpus/0000:01:00.0/information"), []byte("Model: x\nDevice Minor: \t 3\n"), 0o644)
	for in, want := range map[string]string{"/dev/dri/renderD128": "0000:00:02.0", "/dev/dri/card7": "", "/dev/nvidia3": "0000:01:00.0", "/dev/nvidia0": "", "/dev/nvidiactl": ""} {
		if got := cardOf(r, in); got != want {
			t.Errorf("%s: %q", in, got)
		}
	}
}
