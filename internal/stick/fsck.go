package stick

import (
	"regexp"
	"strings"
)

// What fsck.fat -n says that isn't damage: the flag of a filesystem that wasn't closed, which
// Linux keeps once it's set; a backup of the boot sector that differs only in that flag; and the
// count of free clusters, which is only a hint.
var harmless = []*regexp.Regexp{
	regexp.MustCompile(`^fsck\.fat \d`),
	regexp.MustCompile(`^There are differences between boot sector and its backup\.$`),
	regexp.MustCompile(`^This is mostly harmless\. Differences: \(offset:original/backup\)$`),
	regexp.MustCompile(`^65:[0-9a-f]{2}/[0-9a-f]{2}$`),
	regexp.MustCompile(`^Not automatically fixing this\.$`),
	regexp.MustCompile(`^Dirty bit is set\. Fs was not properly unmounted and some data may be corrupt\.$`),
	regexp.MustCompile(`^Automatically removing dirty bit\.$`),
	regexp.MustCompile(`^Free cluster summary wrong \(\d+ vs\. really \d+\)$`),
	regexp.MustCompile(`^Auto-correcting\.$`),
	regexp.MustCompile(`^Leaving filesystem unchanged\.$`),
	regexp.MustCompile(`^\S+: \d+ files, \d+/\d+ clusters$`),
}

// Damage is what fsck.fat -n found that is more than the flag. Nothing means that the
// filesystem is in order.
func Damage(out string) []string {
	var bad []string
	for _, l := range strings.Split(out, "\n") {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		ok := false
		for _, r := range harmless {
			if r.MatchString(l) {
				ok = true
				break
			}
		}
		if !ok {
			bad = append(bad, l)
		}
	}
	return bad
}

var ioError = regexp.MustCompile(`I/O error,? (?:on )?dev ([^\s,]+)`)

// IOErrors counts the lines of the kernel's log that say that reading or writing a drive, or
// one of its partitions, failed. The kernel's own counter of a USB drive (ioerr_cnt) also counts
// commands that the drive didn't know while it was looked at, so it says nothing about the drive.
func IOErrors(lines []string, disk string) int {
	n := 0
	for _, l := range lines {
		if m := ioError.FindStringSubmatch(l); m != nil && isPart(disk, m[1]) {
			n++
		}
	}
	return n
}

// isPart says whether d is the drive itself or one of its partitions: sdb1 of sdb, nvme0n1p1
// of nvme0n1, but not sdbc of sdb.
func isPart(disk, d string) bool {
	rest, ok := strings.CutPrefix(d, disk)
	if !ok {
		return false
	}
	if rest == "" {
		return true
	}
	if strings.ContainsAny(disk[len(disk)-1:], "0123456789") {
		if rest, ok = strings.CutPrefix(rest, "p"); !ok {
			return false
		}
	}
	return rest != "" && strings.Trim(rest, "0123456789") == ""
}
