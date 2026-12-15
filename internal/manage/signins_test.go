package manage

import (
	"strings"
	"testing"
	"time"
)

// Strangers can't push out who was signed in, and can't fill the memory.
func TestSignIns(t *testing.T) {
	l, now := &SignIns{}, time.Now()
	for i := range 6 {
		l.Add(SignIn{Time: now.Add(time.Duration(i) * time.Second), User: "anna"})
	}
	for i := range 5000 {
		l.Add(SignIn{Time: now.Add(time.Duration(i) * time.Millisecond), Problem: strings.Repeat("x", 100000)})
	}
	n, last := 0, time.Time{}
	for _, e := range l.List() {
		if e.User == "anna" {
			n++
		}
		if len(e.Problem) > 300 || e.Time.Before(last) {
			t.Fatal(len(e.Problem), e.Time, last)
		}
		last = e.Time
	}
	if n != 6 || len(l.List()) != 6+keptSignIns {
		t.Error(n, len(l.List()))
	}
}
