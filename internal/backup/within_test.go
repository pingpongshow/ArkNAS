package backup

import "testing"

func TestWithin(t *testing.T) {
	for _, x := range []struct {
		p, q string
		is   bool
	}{
		{"/mnt/user/Papers", "/mnt/user/Papers", true}, {"/mnt/user/Papers/x", "/mnt/user/Papers", true}, {"/mnt/user/Papers2", "/mnt/user/Papers", false},
		{"/mnt/cache/Papers/x", "/mnt/user/Papers", true}, {"/mnt/user/Papers/x", "/mnt/cache/Papers", true}, {"/mnt/cache/Papers/x", "/mnt/disk1/Papers", false},
		{"/mnt/cache/back", "/mnt/user/Papers", false}, {"/boot/x", "/mnt/user/boot", false}, {"/mnt/cache", "/mnt/user/Papers", false}, {"arknas:settings", "/mnt/user/Papers", false},
	} {
		if within(x.p, x.q) != x.is {
			t.Errorf("%s within %s should be %v", x.p, x.q, x.is)
		}
	}
}
