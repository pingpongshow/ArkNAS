package manage

import (
	"os"
	"strings"
	"time"

	"arrayinspect/internal/notify"
)

// Mark is a file among the settings that is there while the server runs. If one from an
// earlier start is still there, the server went off without being shut down.
type Mark struct {
	File    string
	Persist func() error
}

// Begin reports whether this is the first look since the server was started, and whether it
// had gone off without being shut down before that. The kernel gives each start a number.
func (m Mark) Begin(start string) (first, cut bool, err error) {
	b, err := os.ReadFile(m.File)
	if err != nil && !os.IsNotExist(err) {
		return true, false, err
	}
	had := err == nil
	if strings.TrimSpace(string(b)) == start {
		return false, false, nil
	}
	if err := os.WriteFile(m.File, []byte(start+"\n"), 0o600); err != nil {
		return true, had, err
	}
	return true, had, m.Persist()
}

// End is for when the server is shut down.
func (m Mark) End() error {
	if err := os.Remove(m.File); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	return m.Persist()
}

// Started is what people are told after a start. lost is the number of the run before, if its
// log is kept although it was cut off.
func Started(booted time.Time, cut bool, lost string) notify.Fact {
	f := notify.Fact{Key: "started " + booted.UTC().Format(time.RFC3339), Level: notify.Note, Title: "The server has started", Page: "/"}
	if cut {
		f.Level, f.Title = notify.Warning, "The server has started again after it went off by itself"
		f.Text, f.Do = "It wasn't shut down before. The power may have failed, or the server may have crashed.", "If the power was fine, let the server write its log to the stick all the time, under Settings, Logs. Then the next crash leaves a trace"
		f.Page = "/settings/logs"
		if lost != "" {
			f.Do, f.Page = "If the power was fine, look at the last lines of its log", "/tools/logs?run="+lost
		}
	}
	return f
}
