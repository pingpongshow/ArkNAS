package programs

import (
	"os"
	"testing"
	"time"
)

func TestPast(t *testing.T) {
	r := t.TempDir()
	set := func(busy, sectors, bytes string) {
		put(t, r+"/proc/stat", "cpu  "+busy+" 0 0 100 0 0 0 0 0 0\ncpu0 1\n")
		put(t, r+"/proc/meminfo", "MemTotal: 100 kB\nMemAvailable: 40 kB\n")
		put(t, r+"/proc/diskstats", "8 0 sda 1 0 "+sectors+" 0 1 0 0 0\n8 1 sda1 1 0 "+sectors+" 0 1 0 0 0\n9 0 md1 1 0 "+sectors+" 0 1 0 0 0\n")
		put(t, r+"/sys/class/net/eth0/statistics/rx_bytes", bytes)
		put(t, r+"/sys/class/net/docker0/statistics/rx_bytes", bytes)
	}
	os.MkdirAll(r+"/sys/class/net/eth0/device", 0o755)
	p := &Past{Proc: r + "/proc", Sys: r + "/sys", Keep: time.Minute}
	set("100", "0", "0")
	p.Tick()
	if len(p.List()) != 0 {
		t.Error("one look says nothing")
	}
	p.was.at = p.was.at.Add(-10 * time.Second)
	put(t, r+"/proc/stat", "x")
	set("150", "20480", "5000")
	put(t, r+"/proc/stat", "cpu  150 0 0 150 0 0 0 0 0 0\n")
	p.Tick()
	l := p.List()
	if len(l) != 1 || l[0].CPU != 50 || l[0].Memory != 60<<10 || l[0].Read < 1<<20-9999 || l[0].Read > 1<<20 || l[0].In < 480 || l[0].In > 500 || l[0].Written != 0 {
		t.Errorf("%+v", l)
	}
	p.list[0].Time = p.list[0].Time.Add(-2 * time.Minute)
	p.Tick()
	p.Fresh(time.Minute)
	if len(p.List()) != 1 {
		t.Errorf("%d samples are kept", len(p.List()))
	}
	if (*Past)(nil).List() == nil {
		t.Error("nothing isn't a list")
	}
}
