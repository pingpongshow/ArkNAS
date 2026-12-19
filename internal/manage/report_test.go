package manage

import (
	"errors"
	"strings"
	"testing"
	"time"

	"arrayinspect/internal/api"
	"arrayinspect/internal/notify"
)

func TestReport(t *testing.T) {
	now := time.Date(2026, 5, 4, 8, 0, 0, 0, time.Local)
	a := api.Array{State: "started", Slots: []api.Slot{{Parity: true, Condition: "ok"}, {Condition: "ok", Room: 4e12, Used: 1e12}, {Condition: "missing", Room: 4e12, Used: 3e12, Errors: 2}}}
	f := report(a, nil, []api.Pool{{Name: "cache", Known: true, State: "open", Bytes: 1e12, Used: 25e10}, {Name: "x"}}, 7, []string{"A", "B"}, now, now.Add(-50*time.Hour))
	if f.Title != "Report: 7 things need attention" || f.Level != notify.Warning || f.Text != "A.\nB.\nAnd 5 more.\nArray: started, 2 of 3 disks in order, 4 TB of 8 TB used (50%), 2 errors.\nPool cache: open, 250 GB of 1 TB used (25%).\nRunning for 2 days." {
		t.Error(f)
	}
	if f := report(api.Array{State: "empty"}, nil, nil, 0, nil, now, now); f.Title != "Report: everything is in order" || f.Text != "" || f.Level != notify.Note {
		t.Error(f)
	}
	if f := report(api.Array{}, errors.New("x"), nil, 1, []string{"A"}, now, now); !strings.Contains(f.Title, "doesn't answer") || f.Level != notify.Warning {
		t.Error(f)
	}
	for k, want := range map[string]string{"docker:updates": "containers", "server:update 5": "system", "plugins:updates": "plugins", "docker:": ""} {
		if sortOf(k) != want {
			t.Error(k, sortOf(k))
		}
	}
}

// Only what matters is a notice. The rest is on the pages, or in the log.
func TestNoticed(t *testing.T) {
	fs := []notify.Fact{{Key: "docker:updates"}, {Key: "plugins:updates"}, {Key: "server:terms"}, {Key: "server:nvidia new"}, {Key: "server:update 5"}, {Key: "storage:disk sda"}, {Key: "docker:card"}}
	l, _ := Noticed(fs, nil)
	var keys []string
	for _, f := range l {
		keys = append(keys, f.Key)
	}
	if strings.Join(keys, "|") != "server:update 5|storage:disk sda|docker:card" {
		t.Error(keys)
	}
	for _, c := range []struct {
		key  string
		l    notify.Level
		gone bool
	}{
		{"started 2026-12-01T08:00:00Z", notify.Note, true}, {"started 2026-12-01T08:00:00Z", notify.Warning, false},
		{"check 2026-12-01T08:00:00Z", notify.Note, true}, {"check 2026-12-01T08:00:00Z", notify.Warning, false},
		{"docker backup x", notify.Note, true}, {"docker backup x", notify.Warning, false}, {"docker renewed x", notify.Note, true},
		{"docker port53 dns x", notify.Note, true}, {"docker card emby", notify.Note, true}, {"report x", notify.Note, true},
		{"backup 7", notify.Note, true}, {"backup 7", notify.Warning, false}, {"problems x", notify.Note, true},
		{"docker:updates", notify.Note, true}, {"server:tailscale package new", notify.Note, true},
		{"server:update 5", notify.Note, false}, {"server:certificate 2027-01-01", notify.Note, false}, {"docker:app x", notify.Warning, false},
	} {
		if Retired(c.key, c.l) != c.gone {
			t.Error(c)
		}
	}
}
