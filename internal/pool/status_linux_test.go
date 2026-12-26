package pool

import "testing"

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
