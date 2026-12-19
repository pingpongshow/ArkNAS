package docker

import (
	"testing"
	"time"
)

// A way that couldn't be made, because the server had no address yet, is made once it has one,
// and one that something else removed is made again.
func TestReachAgain(t *testing.T) {
	m, d := start(t)
	tick(t, m)
	s := m.Settings()
	s.Networks, s.Reach = []Network{{Name: "home", Driver: "macvlan", Parent: "eth0", Subnet: "10.0.0.0/24"}}, true
	if err := m.SetSettings(s); err != nil {
		t.Fatal(err)
	}
	reachLook = 0
	defer func() { reachLook = time.Minute }()
	var b Box
	b.Names, b.State = []string{"/pihole"}, "running"
	b.NetworkSettings.Networks = map[string]struct{ IPAddress, MacAddress string }{"home": {IPAddress: "10.0.0.2"}}
	d.mu.Lock()
	d.bare, d.ways, d.reaches = true, nil, 0
	d.mu.Unlock()
	for range 3 {
		if err := m.reach([]Box{b}); err != nil {
			t.Fatal(err)
		}
	}
	if d.ways != nil || d.reaches != 1 {
		t.Error("made without an address, or tried each time", d.ways, d.reaches)
	}
	d.bare = false // the address came
	m.reach([]Box{b})
	if len(d.ways) != 1 || d.ways[0].To[0] != "10.0.0.2" || d.reaches != 2 {
		t.Fatal("not made once there is an address", d.ways, d.reaches)
	}
	m.reach([]Box{b})
	if d.reaches != 2 {
		t.Error("made again, although it's there", d.reaches)
	}
	d.ways = nil // removed by something else
	m.reach([]Box{b})
	if len(d.ways) != 1 || d.reaches != 3 {
		t.Error("not made again", d.ways, d.reaches)
	}
	reachLook = time.Hour // only looked at now and then
	d.ways = nil
	m.reach([]Box{b})
	if d.reaches != 3 {
		t.Error("looked at each time", d.reaches)
	}
}
