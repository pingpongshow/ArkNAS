package array

import (
	"io"
	"regexp"
	"slices"

	"arrayinspect/internal/stick"
)

// What a drive is refused for when another system starts from it. Those drives can be
// erased on purpose, and only then used.
const (
	OtherStick = "that is the boot stick of another system"
	OtherBoots = "another system starts from that drive"
)

var unraidVersion = regexp.MustCompile(`(?i)version\s+(\d+\.\d+\.\d+[^\s,]*)`)

// otherSystem names the boot stick of another system, by the FAT partition on it.
func otherSystem(part io.ReaderAt) string {
	if b, err := stick.Peek(part, "changes.txt", 4096); err == nil {
		if m := unraidVersion.FindSubmatch(b); m != nil {
			return "Unraid " + string(m[1]) + " boot stick"
		}
	}
	return "Unraid boot stick"
}

// OnlyOther reports whether another system's boot stick is all that keeps a drive from
// being used. It may be erased then, once somebody confirms it.
func (c *Candidate) OnlyOther() bool {
	return c.Other != "" && len(c.Refuse) > 0 && !slices.ContainsFunc(c.Refuse, func(r string) bool { return r != OtherStick && r != OtherBoots })
}
