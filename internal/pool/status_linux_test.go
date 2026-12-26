package pool

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"arrayinspect/internal/fsprobe"
)

// What ZFS 2.4 answers about a pool whose last scrub was made by another system.
func TestWhenScrubbed(t *testing.T) {
	const from = `{"pools":{"tank":{"state":"ONLINE","vdevs":{"tank":{"name":"tank","vdev_type":"root","guid":1,"state":"ONLINE"}},"scan_stats":`
	for in, want := range map[string][2]int64{
		`{"function":"SCRUB","state":"FINISHED","start_time":1797148801,"end_time":1797165390,"to_examine":31827555450880,"processed":0,"errors":0,"issued":32079281004544}`: {1797148801, 1797165390},
		`{"function":"SCRUB","state":"SCANNING","start_time":1797148801,"end_time":0,"errors":0}`:                                                                            {},
		`null`: {},
	} {
		s, err := readStatus([]byte(from+in+`}}}`), "tank")
		must(t, err)
		b, e := s.when()
		if want[0] == 0 && (!b.IsZero() || !e.IsZero()) || want[0] != 0 && (b.Unix() != want[0] || e.Unix() != want[1]) {
			t.Errorf("%s: %v %v", in, b, e)
		}
	}
}

func TestCleared(t *testing.T) {
	d := func(n string) Device { return Device{Node: n} }
	at := func(n, state string, done, all int) vdev {
		x := d("s" + n + "1")
		return vdev{GUID: json.Number(n), Path: x.path(), State: "ONLINE", Clear: state, Ready: json.Number(fmt.Sprint(done)), Whole: json.Number(fmt.Sprint(all))}
	}
	for _, c := range []struct {
		a, b  vdev
		want  Progress
		start []string
	}{
		{at("1", "UNINITIALIZED", 0, 0), at("2", "UNINITIALIZED", 0, 0), Progress{State: Running}, []string{"1", "2"}},
		{at("1", "ACTIVE", 50, 100), at("2", "ACTIVE", 30, 100), Progress{State: Running, Percent: 40}, nil},
		{at("1", "COMPLETE", 99, 100), at("2", "SUSPENDED", 51, 100), Progress{State: Running, Percent: 75}, []string{"2"}},
		{at("1", "COMPLETE", 99, 100), at("2", "COMPLETE", 99, 100), Progress{State: Done, Percent: 100}, nil},
	} {
		s := &zstatus{Vdevs: map[string]vdev{"p": {Under: map[string]vdev{"a": c.a, "b": c.b}}}}
		g, start := s.cleared([]Device{d("s11"), d("s21")})
		slices.Sort(start)
		if g != c.want || !slices.Equal(start, c.start) {
			t.Errorf("%+v %+v: %+v %v", c.a, c.b, g, start)
		}
	}
}

// The end of a drive that ZFS never uses begins after everything that it uses.
func TestBeyond(t *testing.T) {
	z := func(asize, shift uint64, kids int) Device {
		v := fsprobe.Vdev{Type: "raidz", Asize: asize, Shift: shift, Children: make([]fsprobe.Vdev, kids)}
		return Device{Info: fsprobe.Info{ZFS: &fsprobe.ZFSLabel{Tree: v}}}
	}
	if n := beyond(&Pool{Devices: []Device{z(4*1000<<20, 28, 4), {}}}); n != 960<<20 { // 15 parts of 256 MB on 4 drives
		t.Error(n >> 20)
	}
	if a := parts(&Pool{Devices: []Device{z(4*1000<<20, 28, 4), {}, z(4*1000<<20, 28, 4), z(9000<<20, 29, 3)}}); !slices.Equal(a, []string{"268435456", "4", "536870912", "3"}) {
		t.Error(a)
	}
	if n := beyond(&Pool{Devices: []Device{{}}}); n != 0 { // not known: all of it
		t.Error(n)
	}
}
