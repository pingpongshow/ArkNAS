package manage

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestChip(t *testing.T) {
	root := t.TempDir()
	put := func(f, s string) {
		f = filepath.Join(root, f)
		os.MkdirAll(filepath.Dir(f), 0o755)
		os.WriteFile(f, []byte(s+"\n"), 0o644)
	}
	cpu := "sys/devices/system/cpu/"
	put(cpu+"online", "0-5")
	for i, s := range []string{"0", "1", "2-3", "2-3", "4,5", "4,5"} { // the small ones are first here
		put(cpu+"cpu"+string(rune('0'+i))+"/topology/thread_siblings_list", s)
	}
	if l := coreList(root); len(l) != 4 || l[0].Kind != "" || !reflect.DeepEqual(l[2].Threads, []int{2, 3}) {
		t.Error(l)
	}
	put("sys/devices/cpu_core/cpus", "2-5")
	put("sys/devices/cpu_atom/cpus", "0-1")
	if l := coreList(root); !reflect.DeepEqual(l, []Core{{[]int{2, 3}, "fast"}, {[]int{4, 5}, "fast"}, {[]int{0}, "small"}, {[]int{1}, "small"}}) {
		t.Error(l)
	}
	if l := energyOf(root); len(l) != 0 {
		t.Error(l)
	}
	for n, name := range map[string]string{"intel-rapl:0": "package-0", "intel-rapl:0:0": "core", "intel-rapl:1": "psys"} {
		put("sys/class/powercap/"+n+"/name", name)
		put("sys/class/powercap/"+n+"/energy_uj", "1234")
		put("sys/class/powercap/"+n+"/max_energy_range_uj", "9999")
	}
	if l := energyOf(root); len(l) != 1 || l[0] != (Energy{1234, 9999}) {
		t.Error(l)
	}
}
