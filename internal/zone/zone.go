// Package zone keeps a running program at the server's time zone. Go looks it up only once.
package zone

import (
	"os"
	"sync"
	"time"
)

// File says which zone is used.
const File = "/etc/localtime"

var (
	mu   sync.Mutex
	last string
)

// Follow looks whether the server was given another time zone. Nothing else may be
// comparing local times at that moment, so call it from the place that does.
func Follow() { follow(File) }

func follow(file string) {
	mu.Lock()
	defer mu.Unlock()
	at, err := os.Readlink(file)
	if err != nil || at == last {
		return
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return
	}
	l, err := time.LoadLocationFromTZData("Local", b)
	if err != nil {
		return
	}
	if last != "" || l.String() != time.Local.String() || !same(l) {
		time.Local = l
	}
	last = at
}

func same(l *time.Location) bool {
	for _, t := range []time.Time{time.Now(), time.Now().AddDate(0, 6, 0)} {
		if _, a := t.In(l).Zone(); a != offset(t) {
			return false
		}
	}
	return true
}

func offset(t time.Time) int { _, o := t.In(time.Local).Zone(); return o }
