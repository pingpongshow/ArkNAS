package script

import (
	"fmt"
	"testing"
	"time"
	_ "time/tzdata"
)

// A plan runs exactly once on the days on which the clocks change.
func TestClocks(t *testing.T) {
	z, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	runs := func(plan string, from time.Time, days int) (out []string) {
		for at := from; ; {
			n, err := Next(plan, at)
			if err != nil {
				t.Fatal(err)
			}
			if !n.After(at) {
				t.Fatalf("%s: %v isn't after %v", plan, n, at)
			}
			if at = n; n.After(from.AddDate(0, 0, days)) {
				return out
			}
			out = append(out, n.Format("02 15:04 -07"))
		}
	}
	spring, autumn := time.Date(2026, 3, 28, 12, 0, 0, 0, z), time.Date(2026, 10, 24, 12, 0, 0, 0, z)
	for _, c := range []struct {
		plan string
		from time.Time
		want string
	}{
		{"30 2 * * *", spring, "[29 03:00 +02 30 02:30 +02]"},
		{"30 2 * * *", autumn, "[25 02:30 +02 26 02:30 +01]"},
		{"10 3 * * *", spring, "[29 03:10 +02 30 03:10 +02]"},
		{"10 1,2 * * 0", spring, "[29 01:10 +01 29 03:00 +02]"},
		{"0 2 * * *", autumn, "[25 02:00 +02 26 02:00 +01]"},
		{"0 4 * * *", spring, "[29 04:00 +02 30 04:00 +02]"},
		{"0 4 * * *", autumn, "[25 04:00 +01 26 04:00 +01]"},
	} {
		if got := runs(c.plan, c.from, 2); fmt.Sprint(got) != c.want {
			t.Errorf("%s: %v, not %s", c.plan, got, c.want)
		}
	}
	if n := len(runs("5 * * * *", spring, 2)); n != 47 {
		t.Errorf("every hour: %d in 47 hours", n)
	}
	if n := len(runs("5 * * * *", autumn, 2)); n != 49 {
		t.Errorf("every hour: %d in 49 hours", n)
	}
}
