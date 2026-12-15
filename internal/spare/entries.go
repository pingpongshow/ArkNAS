package spare

import (
	"regexp"
	"strings"
)

var entry = regexp.MustCompile(`(?m)^Boot([0-9A-Fa-f]{4})\*?\s+(.*)$`)

// Entries finds the numbers of this name in the computer's list of drives, and its order.
func Entries(list, label string) (nums []string, order string) {
	for _, m := range entry.FindAllStringSubmatch(list, -1) {
		if n, _, _ := strings.Cut(m[2], "\t"); strings.TrimSpace(n) == label {
			nums = append(nums, m[1])
		}
	}
	if _, o, ok := strings.Cut(list, "BootOrder: "); ok {
		order, _, _ = strings.Cut(o, "\n")
	}
	return nums, strings.TrimSpace(order)
}
