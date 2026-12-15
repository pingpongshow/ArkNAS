package array

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"arrayinspect/internal/driver"
)

// The disks can be used by Unraid in between, and that is fine: parity stays right. But if a
// disk failed there, or was replaced, only Unraid's stick knows, and we would take old
// contents for the right ones. So at each clean stop we note what the start of every data
// disk looks like. Whoever mounts one changes that.

// mark identifies a disk in its place.
func mark(slot int, id string) string { return fmt.Sprintf("%d %s", slot, id) }

// marked notes what the disks look like, after the array was stopped.
func (e *Engine) marked() (m map[string]string, at time.Time) {
	_ = e.with(func(s *driver.Status) error {
		for i, h := range e.host.Marks(s) {
			if m == nil {
				m = map[string]string{}
			}
			m[mark(i, s.Slot[i].ID)] = h
		}
		return nil
	})
	return m, e.Now()
}

// strange lists the disks that something else has used since the array was stopped here.
func (e *Engine) strange(s *driver.Status) (slots []string, since time.Time) {
	e.bookMu.Lock()
	var old map[string]string
	if e.loadBook() == nil && !e.book.Started {
		old, since = e.book.Marks, e.book.Marked
	}
	e.bookMu.Unlock()
	if len(old) == 0 || s.State == driver.Started {
		return nil, since
	}
	now := e.host.Marks(s)
	for i := range s.Slot {
		if h := now[i]; h != "" {
			if was := old[mark(i, s.Slot[i].ID)]; was != "" && was != h {
				slots = append(slots, SlotName(i))
			}
		}
	}
	return slots, since
}

// visited is what people have to know before such a start.
func visited(slots []string, since time.Time) string {
	are := "were"
	if len(slots) == 1 {
		are = "was"
	}
	return fmt.Sprintf("%s %s used by another system since this server stopped the array on %s. If a disk failed, was replaced or was added there, don't start the array here: this server would take old contents for the right ones. "+
		"With Unraid's stick plugged in, the page \"Coming from Unraid\" compares both. If nothing like that has happened, you can start it, and a parity check follows",
		capital(strings.Join(slots, ", ")), are, since.Format("2 January 2006, 15:04"))
}

// forget the marks before a command that may write to the disks while the array is stopped.
func (e *Engine) unmark(c Command) error {
	if slices.Contains(passing, c) || slices.Contains(stickless, c) {
		return nil
	}
	e.bookMu.Lock()
	none := e.loadBook() != nil || e.book.Marks == nil
	e.bookMu.Unlock()
	if none {
		return nil
	}
	return e.edit(func(b *book) { b.Marks = nil })
}
