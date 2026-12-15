package takeover

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestSanoid(t *testing.T) {
	f := filepath.Join(t.TempDir(), "sanoid.conf")
	os.WriteFile(f, []byte(`# my plans
[tank/Photos]
	use_template = production
	recursive = yes
	yearly = 3 ; long
[tank/a b]
	use_template = quiet,production
[tank/usual]
[tank/off]
	autosnap = no
[template_production]
	frequently = 4
	hourly = 36
	daily = 30
	monthly = 3
	autoprune = yes
[template_quiet]
	autosnap = no
[../x]
	daily = 1
`), 0o600)
	got := sanoid(sanoidParts(f))
	for i := range got {
		if len(got[i].Notes) == 0 {
			got[i].Notes = nil
		}
	}
	few := []string{"it also made snapshots every few minutes. Here it's every hour at most"}
	want := []SnapRule{{Dataset: "tank/Photos", Hours: 36, Days: 30, Months: 3, Years: 3, Children: true, Notes: few}, {Dataset: "tank/usual", Hours: 48, Days: 90, Months: 6}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%+v", got)
	}
}
