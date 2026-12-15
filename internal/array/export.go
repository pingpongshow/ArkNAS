package array

import (
	"maps"
	"slices"
)

// Work names what the driver is doing, or would go on with, or "".
func (v View) Work() string {
	if v.Status == nil || !v.Status.Syncing() && !v.Status.Paused() {
		return ""
	}
	return work(v.Status)
}

// Possible lists the commands that make sense in a state. Each still checks more.
func Possible(s State) (out []Command) {
	for _, c := range slices.Sorted(maps.Keys(allowed)) {
		if builders[c] != nil && slices.Contains(allowed[c], s) {
			out = append(out, c)
		}
	}
	return out
}

// Commands lists every command that has been built.
func Commands() []Command { return slices.Sorted(maps.Keys(builders)) }

// Slot says what the state of a slot means.
func (v View) Slot(i int) (configured, inUse, upToDate bool) {
	d := v.Status.Slot[i]
	return d.SizeKB != 0 && d.State&active != 0, d.State&enabled != 0, d.State&valid != 0
}
