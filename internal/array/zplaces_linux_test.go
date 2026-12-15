package array

import (
	"slices"
	"strings"
	"testing"

	"arrayinspect/internal/fsprobe"
)

func TestZplaces(t *testing.T) {
	list := strings.Join([]string{
		"/mnt/disk1\ton\tnone\tdisk3", // it was disk 1 before
		"/mnt/disk1/Films\ton\tnone\tdisk3/Films",
		"/mnt/disk1/Films/a, b\ton\tnone\tdisk3/Films/a, b",
		"/etc\ton\tnone\tdisk3/evil",
		"/mnt/disk1/../../etc\ton\tnone\tdisk3/worse",
		"/mnt/disk10/x\ton\tnone\tdisk3/other",
		"/mnt/disk1/secret\ton\tunavailable\tdisk3/secret",
		"/mnt/disk1/off\toff\tnone\tdisk3/off",
		"none\ton\tnone\tdisk3/none",
		"legacy\ton\tnone\tdisk3/legacy",
	}, "\n")
	sets, notes := zplaces(list, "disk3", "/mnt/disk3")
	if want := []zset{{"disk3", "/mnt/disk3"}, {"disk3/Films", "/mnt/disk3/Films"}, {"disk3/Films/a, b", "/mnt/disk3/Films/a, b"}}; !slices.Equal(sets, want) {
		t.Error(sets)
	}
	if len(notes) != 4 {
		t.Error(notes)
	}
	// A pool without a place of its own still opens, with nothing below it.
	sets, notes = zplaces("none\toff\tnone\ttank\n/\ton\tnone\ttank/root", "tank", "/mnt/disk2")
	if len(sets) != 1 || sets[0].at != "/mnt/disk2" || len(notes) != 1 {
		t.Error(sets, notes)
	}
}

func TestSeveral(t *testing.T) {
	one := fsprobe.ZFSLabel{VdevCount: 1, Tree: fsprobe.Vdev{Type: "disk"}}
	if several(&one) != "" {
		t.Error("a pool with one drive is refused")
	}
	two := one
	two.VdevCount = 2
	half := one
	half.Tree.Children = []fsprobe.Vdev{{}, {}}
	cache := one
	cache.Role = "cache"
	for _, l := range []fsprobe.ZFSLabel{two, half, cache} {
		if several(&l) == "" {
			t.Errorf("%+v is taken", l)
		}
	}
}
