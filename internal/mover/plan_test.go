package mover

import (
	"testing"
	"time"
)

func TestNextByPlan(t *testing.T) {
	at := func(s string) time.Time { x, _ := time.ParseInLocation("2006-01-02 15:04", s, time.UTC); return x }
	now := at("2027-01-30 04:00") // a Saturday
	for _, x := range []struct {
		c          Care
		next, last string
	}{
		{Care{Every: "hour", Weekday: "sunday", At: "03:40"}, "2027-01-30 04:40", "2027-01-30 03:40"},
		{Care{Every: "hour", Weekday: "sunday", At: "03:00"}, "2027-01-30 05:00", "2027-01-30 04:00"},
		{Care{Every: "day", Weekday: "sunday", At: "03:40"}, "2027-01-31 03:40", "2027-01-30 03:40"},
		{Care{Every: "week", Weekday: "monday", At: "05:00"}, "2027-02-01 05:00", "2027-01-25 05:00"},
		{Care{Every: "month", Weekday: "sunday", Day: 31, At: "05:00"}, "2027-01-31 05:00", "2026-12-31 05:00"},
		{Care{Every: "month", Weekday: "sunday", Day: 30, At: "04:00"}, "2027-02-28 04:00", "2027-01-30 04:00"},
	} {
		if n, l := x.c.Next(now), x.c.last(now); !n.Equal(at(x.next)) || !l.Equal(at(x.last)) || x.c.Valid() != nil {
			t.Error(x.c, n, l, x.c.Valid())
		}
	}
	if !(Care{Every: "never", Weekday: "sunday", At: "03:40"}).Next(now).IsZero() || (Care{Every: "month", Weekday: "sunday", At: "03:40"}).Valid() == nil {
		t.Error("never, or a month without a day")
	}
}
