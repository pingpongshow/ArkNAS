package manage

import (
	"slices"
	"strings"
	"sync"
	"time"
)

// SignIn is somebody who came in, or tried to. A password is never in it.
type SignIn struct {
	Time    time.Time
	User    string // only if it was right
	From    string
	Problem string // why it wasn't
}

// SignIns has the last ones since the server's start. Those in vain have a place of their own:
// anybody in the network can fill that one.
type SignIns struct {
	mu        sync.Mutex
	good, bad []SignIn
}

const keptSignIns = 1000

func clean(s string) string { return strings.ToValidUTF8(s[:min(len(s), 300)], "") }

// Add notes one.
func (l *SignIns) Add(e SignIn) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e.User, e.From, e.Problem = clean(e.User), clean(e.From), clean(e.Problem)
	to := &l.good
	if e.Problem != "" {
		to = &l.bad
	}
	if *to = append(*to, e); len(*to) > keptSignIns {
		*to = slices.Clone((*to)[len(*to)-keptSignIns:])
	}
}

// List has them all, oldest first.
func (l *SignIns) List() []SignIn {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := append(slices.Clone(l.good), l.bad...)
	slices.SortStableFunc(out, func(a, b SignIn) int { return a.Time.Compare(b.Time) })
	return out
}
