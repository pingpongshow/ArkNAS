package share

import "testing"

func TestUnset(t *testing.T) {
	pools := []Pool{{Name: "fast"}, {Name: "cache"}}
	for _, k := range []struct {
		st          Storage
		first, want string
	}{
		{Storage{Pools: pools}, "", "pool:cache"},         // only pools: the first one
		{Storage{Laid: true, Pools: pools}, "", "array"},  // an array that is stopped
		{Storage{Array: true, Pools: pools}, "", "array"}, // one that runs
		{Storage{}, "", "array"},                          // nothing at all
		{Storage{Pools: pools}, "pool:fast", "pool:fast"}, // as the owner set it
		{Storage{Laid: true}, "pool:fast", "pool:fast"},
	} {
		if got := unset("x", k.st, k.first).Place.Primary; got != k.want {
			t.Errorf("%+v %q: %s, not %s", k.st, k.first, got, k.want)
		}
	}
}
