package manage

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"arrayinspect/internal/access"
	"arrayinspect/internal/trial"
)

// In a trial, Unraid's machines run, but nothing changes them or their disks. Snapshots can be
// made, but datasets stay as they are.
func TestTrialVMs(t *testing.T) {
	s := &Server{Config: t.TempDir()}
	if err := trial.Set(s.Config, &trial.State{}); err != nil {
		t.Fatal(err)
	}
	ran := false
	call := func(method, path, do string) error {
		ran = false
		h := trialGuard(method, path, func(*Server, http.ResponseWriter, *http.Request, access.Who) (any, error) {
			ran = true
			return nil, nil
		})
		q := httptest.NewRequest(method, "/x", nil)
		q.SetPathValue("do", do)
		_, err := h(s, nil, q, access.Who{})
		return err
	}
	for _, do := range []string{"start", "stop", "end", "pause", "resume", "restart", "reset"} {
		if err := call("POST", "/vms/machines/{id}/{do}", do); err != nil || !ran {
			t.Error(do, err)
		}
	}
	for _, c := range [][2]string{{"POST", "/vms/machines/{id}/disc"}, {"POST", "/vms/machines/{id}/plug"}, {"POST", "/vms/all/{do}"}, {"PUT", "/vms/machines/{id}/start"}, {"GET", "/vms/machines/{id}/screen"}, {"POST", "/zfs/snapshots"}, {"POST", "/zfs/datasets"}, {"PUT", "/shares/{name}"}, {"POST", "/zfs/snapshots/remove"}, {"POST", "/zfs/snapshots/back"}, {"POST", "/zfs/snapshots/hold"}} {
		if err := call(c[0], c[1], "start"); err != nil || !ran {
			t.Error(c, err)
		}
	}
	for _, c := range [][3]string{{"PUT", "/vms/machines", ""}, {"PUT", "/vms/text", ""}, {"POST", "/vms/new", ""}, {"DELETE", "/vms/machines/{id}", ""}, {"POST", "/vms/machines/{id}/grow", ""}, {"POST", "/vms/machines/{id}/copy", ""}, {"POST", "/vms/machines/{id}/snapshots", ""}, {"POST", "/vms/machines/{id}/snapshots/{name}/back", ""}, {"DELETE", "/vms/machines/{id}/snapshots/{name}", ""}, {"POST", "/vms/machines/{id}/{do}", "save"}, {"POST", "/zfs/datasets/remove", ""}, {"POST", "/zfs/datasets/rename", ""}, {"POST", "/zfs/snapshots/clone", ""}, {"POST", "/zfs/folders", ""}} {
		if err := call(c[0], c[1], c[2]); err == nil || ran {
			t.Error(c, "is allowed")
		}
	}
	// Each refused one is a route that there is.
	for _, c := range []string{"/zfs/datasets/rename", "/zfs/snapshots/clone", "/zfs/folders", "/vms/machines", "/vms/text", "/vms/new", "/vms/machines/{id}/grow", "/vms/machines/{id}/copy", "/vms/machines/{id}/snapshots/{name}/back"} {
		if !slices.ContainsFunc(Routes, func(r Route) bool { return r.Path == c }) {
			t.Error(c, "isn't a route")
		}
	}
	trial.Set(s.Config, nil)
	if err := call("PUT", "/vms/machines", ""); err != nil || !ran {
		t.Error("refused without a trial", err)
	}
}
