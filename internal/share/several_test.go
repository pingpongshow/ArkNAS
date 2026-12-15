package share

import (
	"errors"
	"os"
	"slices"
	"testing"
)

// Several shares are changed at once, or none.
func TestSeveral(t *testing.T) {
	m, _, st := world(t)
	for _, n := range []string{"Films", "Photos"} {
		s := Usual(n)
		s.Comment = "my " + n
		s.SMB.Read = []string{"anna", "ben"}
		must(t, m.Set(s))
	}
	must(t, os.Mkdir(st.Disks[0].Dir+"/found", 0o755))
	must(t, m.Allow("anna", map[string]string{"Films": "write", "Photos": "no", "found": "read"}))
	m.Load()
	if a, b, c := find(t, m, "Films"), find(t, m, "Photos"), find(t, m, "found"); !slices.Equal(a.SMB.Write, []string{"anna"}) || !slices.Equal(a.SMB.Read, []string{"ben"}) || a.Comment != "my Films" || !slices.Equal(b.SMB.Read, []string{"ben"}) || !slices.Equal(c.SMB.Read, []string{"anna"}) || !c.Set {
		t.Errorf("%+v %+v %+v", a, b, c)
	}
	refuses(t, "there is no share", m.Allow("ben", map[string]string{"Films": "no", "gone": "read"}))
	refuses(t, "isn't a right", m.Allow("ben", map[string]string{"Films": "no", "Photos": "all"}))
	a, b := find(t, m, "Films").Share, find(t, m, "Photos").Share
	a.SMB.Security, b.Place.Primary = "public", "pool:gone"
	refuses(t, "no open pool", m.SetAll([]Share{a, b}))
	refuses(t, "named twice", m.SetAll([]Share{a, a}))
	b.Place.Primary = "array"
	m.Persist = func() error { return errors.New("no stick") }
	if m.SetAll([]Share{a, b}) == nil {
		t.Error("it was saved without a stick")
	}
	m.Persist = func() error { return nil }
	m.Load()
	if a := find(t, m, "Films"); a.SMB.Security == "public" || !slices.Equal(a.SMB.Read, []string{"ben"}) {
		t.Errorf("something was changed: %+v", a)
	}
	if e, err := m.Empty("found"); !e || err != nil {
		t.Error(e, err)
	}
	must(t, os.WriteFile(st.Disks[0].Dir+"/found/x", nil, 0o644))
	if e, err := m.Empty("found"); e || err != nil {
		t.Error(e, err)
	}
}
