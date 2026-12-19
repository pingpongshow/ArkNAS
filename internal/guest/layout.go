package guest

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// layout describes a drive's partitions as the kernel knows them: where each one begins and
// how large it is. It changes when they are written anew.
func layout(sys, name string) string {
	ps, _ := filepath.Glob(filepath.Join(sys, "block", name, name+"*", "partition"))
	slices.Sort(ps)
	var b strings.Builder
	for _, p := range ps {
		d := filepath.Dir(p)
		read := func(f string) string { x, _ := os.ReadFile(filepath.Join(d, f)); return strings.TrimSpace(string(x)) }
		b.WriteString(" " + filepath.Base(d) + ":" + read("start") + "+" + read("size"))
	}
	return b.String()
}
