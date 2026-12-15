// Package script runs the owner's own scripts, by hand or by a plan. They may do everything
// with the server, so only administrators can make or start them.
package script

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// cron is a plan in the old notation: minute, hour, day, month and weekday.
type cron struct {
	at         [5]uint64
	anyD, anyW bool
}

var short = map[string]string{"@hourly": "0 * * * *", "@daily": "0 0 * * *", "@midnight": "0 0 * * *", "@weekly": "0 0 * * 0", "@monthly": "0 0 1 * *", "@yearly": "0 0 1 1 *", "@annually": "0 0 1 1 *"}

var named = [5][]string{3: {"", "jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "oct", "nov", "dec"}, 4: {"sun", "mon", "tue", "wed", "thu", "fri", "sat"}}

func parse(s string) (c cron, err error) {
	if x := short[strings.ToLower(strings.TrimSpace(s))]; x != "" {
		s = x
	}
	f := strings.Fields(strings.ToLower(s))
	if len(f) != 5 {
		return c, errors.New("a plan has five parts: minute, hour, day, month and weekday, such as 30 4 * * 1")
	}
	for i, r := range [5][2]int{{0, 59}, {0, 23}, {1, 31}, {1, 12}, {0, 7}} {
		num := func(s string) (int, error) {
			for n, w := range named[i] {
				if w != "" && w == s {
					return n, nil
				}
			}
			n, err := strconv.Atoi(s)
			if err != nil || n < r[0] || n > r[1] {
				return 0, fmt.Errorf("%q isn't possible as part %d of a plan", s, i+1)
			}
			return n, nil
		}
		for _, p := range strings.Split(f[i], ",") {
			p, by, stepped := strings.Cut(p, "/")
			step := 1
			if stepped {
				if step, err = strconv.Atoi(by); err != nil || step < 1 || step > 60 {
					return c, fmt.Errorf("%q isn't a step in a plan", by)
				}
			}
			low, high := r[0], r[1]
			if p != "*" {
				a, b, span := strings.Cut(p, "-")
				if low, err = num(a); err != nil {
					return c, err
				}
				if high = low; span {
					if high, err = num(b); err != nil {
						return c, err
					}
				} else if stepped {
					high = r[1]
				}
				if high < low {
					return c, fmt.Errorf("%q goes backwards", p)
				}
			}
			for n := low; n <= high; n += step {
				c.at[i] |= 1 << n
			}
		}
	}
	if c.at[4]&(1<<7) != 0 { // Sunday has two numbers
		c.at[4] |= 1
	}
	c.anyD, c.anyW = strings.HasPrefix(f[2], "*"), strings.HasPrefix(f[4], "*")
	if c.next(time.Date(2023, 12, 31, 0, 0, 0, 0, time.UTC)).IsZero() {
		return c, errors.New("there is no such day")
	}
	return c, nil
}

func (c cron) has(i, n int) bool { return c.at[i]&(1<<n) != 0 }

// day follows the old rule: if both the day and the weekday are limited, either is enough.
func (c cron) day(t time.Time) bool {
	d, w := c.has(2, t.Day()), c.has(4, int(t.Weekday()))
	if c.anyD || c.anyW {
		return d && w
	}
	return d || w
}

func (c cron) on(t time.Time) bool {
	return c.has(3, int(t.Month())) && c.day(t) && c.has(1, t.Hour()) && c.has(0, t.Minute())
}

// Next is when a plan's turn comes after a moment.
func Next(plan string, after time.Time) (time.Time, error) {
	c, err := parse(plan)
	if err != nil {
		return time.Time{}, err
	}
	return c.next(after), nil
}

// next is the first time after t, or none within nine years, which is the longest time
// between two leap days.
//
// When the clocks change, a plan for certain hours still runs exactly once: an hour that is
// left out counts at its end, and one that comes twice only the first time.
func (c cron) next(t time.Time) time.Time {
	const every = 1<<24 - 1
	if c.at[1] == every {
		return c.first(t)
	}
	n := c.first(t)
	for !n.IsZero() && twice(n) {
		n = c.first(n)
	}
	if g := c.gap(t, n); !g.IsZero() {
		return g
	}
	return n
}

// twice says whether the clocks showed the same an hour or less before, on this day.
func twice(t time.Time) bool {
	_, now := t.Zone()
	_, was := t.Add(-3 * time.Hour).Zone()
	if now >= was {
		return false
	}
	e := t.Add(-time.Duration(was-now) * time.Second)
	_, z := e.Zone()
	return z == was && e.Hour() == t.Hour() && e.Minute() == t.Minute()
}

// gap finds the end of an hour that the clocks left out, if the plan's time was in it. It's
// looked for between two moments.
func (c cron) gap(from, to time.Time) time.Time {
	if to.IsZero() || to.Sub(from) > 400*24*time.Hour {
		to = from.AddDate(1, 1, 0)
	}
	for d := from; d.Before(to); {
		n := d.Add(12 * time.Hour)
		_, a := d.Zone()
		_, b := n.Zone()
		if b <= a {
			d = n
			continue
		}
		low, high := d, n // the change is between these
		for high.Sub(low) > time.Second {
			m := low.Add(high.Sub(low) / 2)
			if _, z := m.Zone(); z == a {
				low = m
			} else {
				high = m
			}
		}
		at := high.Truncate(time.Minute)
		if at.After(from) && at.Before(to) {
			// Every minute that no clock showed, as if it was one of a place without changes.
			for x := at.Add(-time.Minute).In(time.FixedZone("", a)); ; {
				x = x.Add(time.Minute)
				if !x.Before(at.Add(time.Duration(b-a) * time.Second)) {
					break
				}
				if c.on(x) {
					return at
				}
			}
		}
		d = n
	}
	return time.Time{}
}

func (c cron) first(t time.Time) time.Time {
	end := t.AddDate(9, 0, 0)
	for t = t.Truncate(time.Minute).Add(time.Minute); t.Before(end); {
		was := t
		switch {
		case !c.has(3, int(t.Month())) || !c.day(t):
			t = time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, t.Location())
		case !c.has(1, t.Hour()):
			t = t.Add(time.Duration(60-t.Minute()) * time.Minute)
		case !c.has(0, t.Minute()):
			t = t.Add(time.Minute)
		default:
			return t
		}
		if !t.After(was) { // the clocks were changed at midnight
			t = was.Add(time.Hour)
		}
	}
	return time.Time{}
}
