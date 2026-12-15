package main

import (
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"arrayinspect/internal/array"
	"arrayinspect/internal/pool"
)

// aging remembers that the layout of the array and the pools came from a backup.
type aging struct {
	file    string
	persist func() error

	mu sync.Mutex
}

func (a *aging) text() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	b, err := os.ReadFile(a.file)
	if err != nil {
		return ""
	}
	day := "an unknown day"
	if t, err := time.Parse(time.RFC3339, strings.TrimSpace(string(b))); err == nil {
		day = t.Format("2 January 2006")
	}
	return "This layout comes from a backup of " + day
}

// over reports whether nobody has started anything with that layout yet. As soon as
// somebody has, it's the present one.
func (a *aging) over(e *array.Engine, pools *pool.Manager) bool {
	if a.text() == "" {
		return false
	}
	used := slices.Contains([]array.State{array.Started, array.Working, array.Paused, array.Maintenance}, e.View().State)
	ps, _ := pools.List()
	for _, p := range ps {
		used = used || p.Listed && p.Where != ""
	}
	if !used {
		return true
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if os.Remove(a.file) == nil {
		a.persist() // the watcher repeats it if the stick isn't there
	}
	return false
}
