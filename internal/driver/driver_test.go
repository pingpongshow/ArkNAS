package driver_test

import (
	"strings"
	"testing"

	"arrayinspect/internal/driver"
	"arrayinspect/internal/driver/sim"
)

// A damaged or shortened status must never be taken for a real one.
func TestParseRefusesDamage(t *testing.T) {
	text, _ := sim.Load("x", nil, nil).Status()
	if s, err := driver.Parse(text); err != nil || s.State != driver.Stopped || s.Width != 2 {
		t.Fatal(s, err)
	}
	lines := strings.Split(strings.TrimSpace(text), "\n")
	needed := 0
	for i := range lines {
		if _, err := driver.Parse(strings.Join(append(append([]string{}, lines[:i]...), lines[i+1:]...), "\n")); err != nil {
			needed++
		}
	}
	if needed < 30*12 {
		t.Error("only noticed ", needed, " missing lines")
	}
	for name, bad := range map[string]string{
		"empty": "", "cut off": text[:len(text)/2], "twice": text + "mdState=STARTED\n",
		"not a number": strings.Replace(text, "mdNumDisks=0", "mdNumDisks=x", 1),
	} {
		if _, err := driver.Parse(bad); err == nil {
			t.Error("accepted: ", name)
		}
	}
}
