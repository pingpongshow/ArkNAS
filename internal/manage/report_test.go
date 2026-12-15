package manage

import (
	"errors"
	"strings"
	"testing"
	"time"

	"arrayinspect/internal/api"
)

func TestReport(t *testing.T) {
	now := time.Date(2026, 5, 4, 8, 0, 0, 0, time.Local)
	a := api.Array{State: "started", Slots: []api.Slot{{Parity: true, Condition: "ok"}, {Condition: "ok", Room: 4e12, Used: 1e12}, {Condition: "missing", Room: 4e12, Used: 3e12, Errors: 2}}}
	f := report(a, nil, []api.Pool{{Name: "cache", Known: true, State: "open", Bytes: 1e12, Used: 25e10}, {Name: "x"}}, 7, []string{"A", "B"}, now, now.Add(-50*time.Hour))
	if f.Title != "Report: 7 things need attention" || f.Text != "A.\nB.\nAnd 5 more.\nArray: started, 2 of 3 disks in order, 4 TB of 8 TB used (50%), 2 errors.\nPool cache: open, 250 GB of 1 TB used (25%).\nRunning for 2 days." {
		t.Error(f)
	}
	if f := report(api.Array{State: "empty"}, nil, nil, 0, nil, now, now); f.Title != "Report: everything is in order" || f.Text != "" {
		t.Error(f)
	}
	if f := report(api.Array{}, errors.New("x"), nil, 1, []string{"A"}, now, now); !strings.Contains(f.Title, "doesn't answer") {
		t.Error(f)
	}
	for k, want := range map[string]string{"docker:updates": "containers", "server:update 5": "system", "plugins:updates": "plugins", "docker:": ""} {
		if sortOf(k) != want {
			t.Error(k, sortOf(k))
		}
	}
}
