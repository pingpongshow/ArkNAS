package placement

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Rules writes the rules of every share for our mergerfs policy, which describes the
// format in src/policy_share.hpp. Shares without rules of their own get those of rest.
func Rules(slots []int, global DiskSet, pools []Pool, shares map[string]Share, rest Share) string {
	slots = slices.Sorted(slices.Values(slots))
	var b strings.Builder
	b.WriteString("array")
	for _, n := range slots {
		fmt.Fprintf(&b, "\tdisk%d", n)
	}
	b.WriteString("\n")
	for _, p := range slices.SortedFunc(slices.Values(pools), func(x, y Pool) int { return cmp.Compare(x.Name, y.Name) }) {
		fmt.Fprintf(&b, "pool\t%s\t%d\n", p.Name, p.MinFree)
	}
	one := func(name string, s Share) {
		where := func(w string) string { return cmp.Or(w, "array") }
		fmt.Fprintf(&b, "share\t%s\t%s\t%d\t%d\t%s\t%s", name, [...]string{"highwater", "mostfree", "fillup"}[s.Method], s.Split, s.MinFree, where(s.First), where(s.Then))
		for _, n := range slots {
			if allowed(Array{Global: global}, s, n) {
				fmt.Fprintf(&b, "\tdisk%d", n)
			}
		}
		b.WriteString("\n")
	}
	one("*", rest)
	for _, n := range slices.Sorted(maps.Keys(shares)) {
		one(escape(n), shares[n])
	}
	return b.String()
}

func escape(name string) string {
	var b strings.Builder
	for _, c := range []byte(name) {
		if c <= ' ' || c == '%' || c == '*' || c >= 127 {
			fmt.Fprintf(&b, "%%%02X", c)
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}
