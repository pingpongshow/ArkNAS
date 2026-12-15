package graphics

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type toy struct {
	n      uint64
	closed *int
}

func (t toy) Read() (uint64, error) { return t.n, nil }
func (t toy) Close() error          { *t.closed++; return nil }

func TestLook(t *testing.T) {
	d := t.TempDir()
	put := func(p, s string) {
		os.MkdirAll(filepath.Dir(filepath.Join(d, p)), 0o755)
		os.WriteFile(filepath.Join(d, p), []byte(s+"\n"), 0o644)
	}
	for n, x := range map[string][2]string{"card0": {"0000:00:02.0", "i915"}, "card1": {"0000:03:00.0", "i915"}, "card2": {"0000:0a:00.0", "amdgpu"}} {
		p := "devices/pci/" + x[0]
		put(p+"/vendor", "x")
		os.MkdirAll(filepath.Join(d, "drivers", x[1]), 0o755)
		os.Symlink(filepath.Join(d, "drivers", x[1]), filepath.Join(d, p, "driver"))
		os.MkdirAll(filepath.Join(d, "class/drm", n), 0o755)
		os.Symlink(filepath.Join(d, p), filepath.Join(d, "class/drm", n, "device"))
	}
	put("class/drm/card0-DP-1/status", "connected")
	put("class/drm/renderD128/dev", "226:128")
	put("devices/pci/0000:0a:00.0/gpu_busy_percent", "37")
	for f, v := range map[string]string{"mem_info_vram_total": "8589934592", "mem_info_vram_used": "1024", "hwmon/hwmon3/temp1_input": "45000", "hwmon/hwmon3/power1_average": "31600000", "hwmon/hwmon3/fan1_input": "900", "hwmon/hwmon3/pwm1": "51", "pp_dpm_sclk": "0: 500Mhz\n1: 1500Mhz *"} {
		put("devices/pci/0000:0a:00.0/"+f, v)
	}
	put("class/drm/card0/gt_act_freq_mhz", "350")
	put("bus/event_source/devices/i915/type", "34")
	put("bus/event_source/devices/i915/cpumask", "0")
	for n, c := range map[string]string{"rcs0-busy": "config=0x0", "vcs0-busy": "config=0x2000", "vcs1-busy": "config=0x2010", "rcs0-wait": "config=0x1", "interrupts": "config=0x100002", "vcs0-busy.unit": "ns"} {
		put("bus/event_source/devices/i915/events/"+n, c)
	}
	closed, opened := 0, 0
	r := &Reader{Sys: d, Name: func(a string) string { return "Unit " + a }, Open: func(kind, cpu int, config uint64) (Counter, error) {
		if kind != 34 || cpu != 0 {
			return nil, errors.New("what is that")
		}
		opened++
		return toy{config + 5, &closed}, nil
	}}
	cs := r.Look()
	if len(cs) != 3 || cs[0].Name != "Unit 0000:00:02.0" || len(cs[0].Parts) != 2 || cs[0].Parts[0].Name != "3d" || cs[0].Parts[0].Busy != 5 || cs[0].Parts[1].Name != "video" || cs[0].Parts[1].Busy != 0x4010+10 {
		t.Fatal(cs)
	}
	if one, two := cs[0].Parts[0].Total, cs[0].Parts[1].Total; two != 2*one || len(cs[1].Parts) != 0 || *cs[2].Percent != 37 {
		t.Error(cs)
	}
	if a := cs[2]; a.Memory != 8<<30 || a.Used != 1024 || *a.Celsius != 45 || a.Watts != 32 || *a.RPM != 900 || *a.Fan != 20 || a.Clock != 1500 || a.Encode != nil || cs[0].Clock != 350 {
		t.Errorf("%+v", a)
	}
	if r.Look(); opened != 3 {
		t.Error("opened", opened)
	}
	if r.rest(); closed != 0 {
		t.Error("closed too early")
	}
	r.asked = time.Now().Add(-time.Minute)
	if r.rest(); closed != 3 {
		t.Error("closed", closed)
	}
	if c := (&Reader{Sys: t.TempDir()}).Look(); c == nil || len(c) != 0 {
		t.Error(c)
	}
}

// What is chosen is written where the maker's driver reads it, and nowhere else.
func TestLimits(t *testing.T) {
	d := t.TempDir()
	dev := func(a string) string { return filepath.Join(d, "bus/pci/devices", a) }
	put := func(p, s string) {
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(s+"\n"), 0o644)
	}
	amd, old, xe := "0000:0a:00.0", "0000:00:02.0", "0000:03:00.0"
	for f, v := range map[string]string{"": "220000000", "_min": "0", "_max": "250000000", "_default": "220000000"} {
		put(dev(amd)+"/hwmon/hwmon2/power1_cap"+f, v)
	}
	for f, v := range map[string]string{"max": "1550", "RPn": "300", "RP0": "1550"} {
		put(dev(old)+"/drm/card0/gt_"+f+"_freq_mhz", v)
	}
	for g, most := range map[string]string{"gt0": "2400", "gt1": "1300"} {
		for f, v := range map[string]string{"max": most, "rpn": "400", "rp0": most} {
			put(dev(xe)+"/tile0/"+g+"/freq0/"+f+"_freq", v)
		}
	}
	os.MkdirAll(dev(xe)+"/drm/card1", 0o755)
	see := func(a, drm string) (c Card) { c.sysfs(dev(a), dev(a)+drm); return c }
	if c := see(amd, "/drm/card2"); c.Limit != 220 || c.Least != 1 || c.Most != 250 || c.Usual != 220 || c.Built != 0 {
		t.Error(c)
	}
	if c := see(old, "/drm/card0"); c.Fastest != 1550 || c.Slowest != 300 || c.Built != 1550 || c.Most != 0 {
		t.Error(c)
	}
	if err := errors.Join(Power(d, amd, 180), Clock(d, old, 900), Clock(d, xe, 2000)); err != nil {
		t.Fatal(err)
	}
	if see(amd, "").Limit != 180 || see(old, "/drm/card0").Fastest != 900 || see(xe, "/drm/card1").Fastest != 2000 || text(dev(xe)+"/tile0/gt1/freq0/max_freq") != "1300" {
		t.Error(see(amd, ""), see(old, "/drm/card0"), see(xe, "/drm/card1"))
	}
	for _, bad := range []string{"", "..", "../../x", "0000:0b:00.0"} {
		if Power(d, bad, 100) == nil || Clock(d, bad, 100) == nil {
			t.Error(bad)
		}
	}
	if Clock(d, amd, 1000) == nil || Power(d, old, 10) == nil {
		t.Error("they can't do that")
	}
}
