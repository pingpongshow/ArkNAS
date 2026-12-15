package manage

import "testing"

func TestUses(t *testing.T) {
	for _, c := range []struct {
		text, name string
		want       bool
	}{
		{"/mnt/user/appdata/web", "appdata", true}, {"/mnt/user/appdata", "appdata", true}, {"      - /mnt/user/My Films:/films", "My Films", true},
		{"/mnt/user/appdata2/web", "appdata", false}, {"/mnt/cache/appdata/web", "appdata", false}, {"webdata", "webdata", false}, {"DIR=/mnt/user/a.b\n", "a.b", true}, {"/mnt/user/axb/c", "a.b", false},
	} {
		if uses([]string{"", c.text}, c.name) != c.want {
			t.Errorf("%q in %q", c.name, c.text)
		}
	}
}
