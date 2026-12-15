package api

import "testing"

func TestDisksThatAreFull(t *testing.T) {
	set := Settings{Disks: usual()}
	set.Disks.FullOf = map[string][]int{"own": {50, 0}, "never": {0, 0}}
	s := &Server{Settings: func() Settings { return set }}
	see := func(id string, percent uint64) string {
		for _, a := range s.fullness([]Slot{{Name: "disk 1", Disk: id, Room: 100, Used: percent}, {Parity: true, Disk: "p", Room: 100, Used: 100}}) {
			return a.Level
		}
		return ""
	}
	for _, x := range []struct {
		id      string
		percent uint64
		want    string
	}{{"a", 89, ""}, {"a", 90, "warning"}, {"a", 88, "warning"}, {"a", 87, ""}, {"a", 97, "urgent"}, {"a", 95, "urgent"}, {"a", 94, "warning"}, {"own", 49, ""}, {"own", 100, "warning"}, {"never", 100, ""}} {
		if got := see(x.id, x.percent); got != x.want {
			t.Errorf("%s with %d%%: %q and not %q", x.id, x.percent, got, x.want)
		}
	}
	if set.Disks.Valid() != nil {
		t.Error(set.Disks.Valid())
	}
	set.Disks.Ask = map[string]string{"a": "sat; reboot"}
	if set.Disks.Valid() == nil {
		t.Error("a command is taken for a way to talk to a drive")
	}
}
