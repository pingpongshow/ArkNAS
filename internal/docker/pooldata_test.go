package docker

import (
	"errors"
	"strings"
	"testing"
)

// A pool's top folder can hold the programs' own files, one folder for each.
func TestPoolData(t *testing.T) {
	s := Usual
	for d, ok := range map[string]bool{"/mnt/apps": true, "/mnt/apps/x": true, "/mnt/user/appdata": true, "/mnt": false, "/mnt/user": false, "/mnt/disk1": false, "/mnt/disks": false, "/mnt/remotes": false, "/srv/apps": false, "/mnt/apps/.arknas-docker": false} {
		if s.Data = d; (s.Valid() == nil) != ok {
			t.Errorf("%s: %v", d, s.Valid())
		}
	}
	m, _ := start(t)
	s = m.Settings()
	s.Data = "/mnt/apps"
	m.Pool = func(name string) error {
		if name != "apps" {
			return errors.New("there is no pool named " + name)
		}
		return nil
	}
	if err := m.SetSettings(s); err != nil || m.Settings().Data != "/mnt/apps" {
		t.Fatal(err)
	}
	s.Data = "/mnt/other"
	if err := m.SetSettings(s); err == nil || !strings.Contains(err.Error(), "no pool named other") {
		t.Error(err)
	}
	m.Pool = func(string) error { return errors.New("the pool is closed") }
	s.Data = "/mnt/apps"
	if err := m.SetSettings(s); err != nil { // kept as it was; a closed pool is handled like a missing share
		t.Error(err)
	}
	a, _, err := FromLine("docker run --name web -v /config nginx", "/mnt/apps")
	if f := (nature{Volumes: map[string]struct{}{"/config": {}}}).found("x", "b", "/mnt/apps"); err != nil || f.Folders[0].Outside != "/mnt/apps/b" || a.Folders[0].Outside != "/mnt/apps/web/config" {
		t.Errorf("%v %+v %+v", err, f.Folders, a.Folders)
	}
}
