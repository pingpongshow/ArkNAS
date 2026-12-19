package sysdir

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPick(t *testing.T) {
	pools := []Spot{{"vm", "/mnt/vm", true}, {"docker", "/mnt/docker", true}, {"data", "/mnt/data", true}}
	disks := []Spot{{"disk2", "/mnt/disk2", false}, {"disk1", "/mnt/disk1", false}}
	for _, c := range []struct {
		spots  []Spot
		docker string
		have   string
		want   string
	}{
		{pools, "docker", "", "/mnt/docker/system"},                                                            // with Docker's files
		{pools, "", "", "/mnt/data/system"},                                                                    // the first pool by name
		{disks, "", "", "/mnt/disk2/system"},                                                                   // the first disk of the array
		{append(pools, disks...), "", "/mnt/disk1/system", "/mnt/disk1/system"},                                // it's there already
		{pools, "docker", "/mnt/data/system /mnt/docker/system", "/mnt/docker/system"},                         // both: Docker's pool first
		{pools, "docker", "/mnt/data/system /mnt/data/system/packages /mnt/docker/system", "/mnt/data/system"}, // ours is in it
		{[]Spot{{"data", "", true}, {"vm", "/mnt/vm", true}}, "", "", "data isn't open yet"},
		{[]Spot{{"data", "", true}, {"vm", "/mnt/vm", true}}, "", "/mnt/vm/system", "/mnt/vm/system"},
		{nil, "", "", "there is no pool or array yet"},
	} {
		got, err := Pick(c.spots, c.docker, func(p string) bool { return strings.Contains(" "+c.have+" ", " "+p+" ") })
		if err != nil {
			got = err.Error()
		}
		if !strings.Contains(got, c.want) {
			t.Errorf("%+v: %s", c, got)
		}
	}
}

func TestNote(t *testing.T) {
	d := t.TempDir()
	if err := Note(d); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(d, Readme))
	for _, w := range []string{"Nvidia", "Don't delete, move or rename", "Don't share it", "Packages"} {
		if !strings.Contains(string(b), w) {
			t.Errorf("no %q in %s", w, b)
		}
	}
	if strings.Contains(string(b), "Unraid") {
		t.Error(string(b))
	}
	os.WriteFile(filepath.Join(d, Readme), []byte("own"), 0o644)
	if Note(d) != nil {
		t.Error("written again")
	}
	if b, _ := os.ReadFile(filepath.Join(d, Readme)); string(b) != "own" {
		t.Error("replaced")
	}
	os.Remove(filepath.Join(d, Readme)) // refreshed if it's missing
	if err := Note(d); err != nil {
		t.Fatal(err)
	}
	other := t.TempDir()
	os.Remove(filepath.Join(d, Readme))
	os.Symlink(filepath.Join(other, "x"), filepath.Join(d, Readme))
	Note(d)
	if _, err := os.Stat(filepath.Join(other, "x")); err == nil {
		t.Error("followed a link")
	}
}
