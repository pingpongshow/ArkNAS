package manage

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"arrayinspect/internal/bootopt"
)

// Core is one core of the processor, with its threads.
type Core struct {
	Threads []int `json:"threads"`
	// Kind is "fast" or "small" if the processor has two kinds, or else "".
	Kind string `json:"kind,omitempty"`
}

// coreList reads them from below root. They're in the order of their first threads, the fast ones first.
func coreList(root string) []Core {
	get := func(f string) []int {
		b, _ := os.ReadFile(filepath.Join(root, f))
		l, _ := bootopt.Threads(strings.TrimSpace(string(b)))
		return l
	}
	fast, small := get("sys/devices/cpu_core/cpus"), get("sys/devices/cpu_atom/cpus")
	out, seen := []Core{}, map[int]bool{}
	for _, i := range get("sys/devices/system/cpu/online") {
		if seen[i] {
			continue
		}
		c := Core{Threads: get("sys/devices/system/cpu/cpu" + strconv.Itoa(i) + "/topology/thread_siblings_list")}
		if !slices.Contains(c.Threads, i) {
			c.Threads = []int{i}
		}
		for _, t := range c.Threads {
			seen[t] = true
		}
		switch {
		case len(fast) == 0 || len(small) == 0:
		case slices.Contains(fast, i):
			c.Kind = "fast"
		case slices.Contains(small, i):
			c.Kind = "small"
		}
		out = append(out, c)
	}
	slices.SortStableFunc(out, func(a, b Core) int { return strings.Compare(a.Kind, b.Kind) })
	return out
}

// Energy is what the processor has used so far, in millionths of a joule. The power is worked out
// between two looks. The count begins again at Most.
type Energy struct {
	Used uint64 `json:"used"`
	Most uint64 `json:"most"`
}

// energyOf has one for each processor, if it measures that itself. Intel's and AMD's do, and Linux
// calls both by the same name. Those of virtual machines don't.
func energyOf(root string) []Energy {
	out := []Energy{}
	fs, _ := filepath.Glob(filepath.Join(root, "sys/class/powercap/intel-rapl:*"))
	for _, f := range fs {
		if strings.Count(filepath.Base(f), ":") != 1 { // a part of one
			continue
		}
		get := func(n string) (uint64, bool) {
			b, err := os.ReadFile(filepath.Join(f, n))
			x, bad := strconv.ParseUint(strings.TrimSpace(string(b)), 10, 64)
			return x, err == nil && bad == nil
		}
		if b, _ := os.ReadFile(filepath.Join(f, "name")); !strings.HasPrefix(string(b), "package") {
			continue // such as the whole computer, where the processor is in again
		}
		used, ok := get("energy_uj")
		most, has := get("max_energy_range_uj")
		if ok && has {
			out = append(out, Energy{used, most})
		}
	}
	return out
}

var chipCores = sync.OnceValue(func() []Core { return coreList("/") })
