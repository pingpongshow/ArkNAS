package manage

import (
	"testing"

	"arrayinspect/internal/api"
	"arrayinspect/internal/array"
)

func TestOnlyOther(t *testing.T) {
	stick := api.Disk{Other: "Unraid 7.4.1 boot stick", Refuse: []string{array.OtherStick, array.OtherBoots}}
	if !onlyOther(stick) {
		t.Error("another system's stick is offered")
	}
	used := stick
	used.Refuse = append(used.Refuse, "that disk is in use (sdf1)")
	if onlyOther(used) {
		t.Error("not while it's in use")
	}
	if onlyOther(api.Disk{Refuse: []string{"that disk belongs to the pool cache"}}) {
		t.Error("a pool's disk")
	}
}
