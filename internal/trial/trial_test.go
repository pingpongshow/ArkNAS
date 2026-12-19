package trial

import (
	"os"
	"testing"
	"time"

	"arrayinspect/internal/array"
	"arrayinspect/internal/pool"
)

func TestState(t *testing.T) {
	d := t.TempDir()
	if Now(d) != nil || Set(d, nil) != nil {
		t.Fatal("a new server is in no trial")
	}
	at := time.Now().UTC().Truncate(time.Second)
	if err := Set(d, &State{Since: at}); err != nil || Now(d) == nil || !Now(d).Since.Equal(at) || !Now(d).Ended.IsZero() {
		t.Fatal(err, Now(d))
	}
	os.WriteFile(file(d), []byte("\x00damaged"), 0o600)
	if Now(d) == nil {
		t.Fatal("a damaged file must not end the protection")
	}
	if err := Set(d, nil); err != nil || Now(d) != nil {
		t.Fatal(err)
	}
}

// Whatever changes drives has to be refused, and every name in the list has to exist.
func TestCommands(t *testing.T) {
	all := map[string]bool{}
	for _, c := range array.Commands() {
		all[string(c)] = true
	}
	for _, c := range pool.Commands() {
		all[string(c)] = true
	}
	for _, c := range harmless {
		if !all[c] {
			t.Errorf("there is no command %q", c)
		}
	}
	n := 0
	for c := range all {
		if !Allows(c) {
			n++
		}
		t.Log(Allows(c), c)
	}
	for _, c := range []string{"disk add", "disk replace", "disk unassign", "disk rebuild", "disk restore", "disk clear", "disk format", "disk encrypt", "disk decrypt", "disk remove", "parity swap", "key change", "header restore", "config new", "config restore",
		"pool create", "pool add", "pool replace", "pool remove", "pool convert", "pool encrypt", "pool decrypt", "pool key", "pool header restore", "pool move", "pool move --stop"} {
		if !all[c] || Allows(c) {
			t.Errorf("%q: exists %v, allowed %v", c, all[c], Allows(c))
		}
	}
}
