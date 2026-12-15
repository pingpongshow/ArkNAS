package placement

import "strings"

// This file holds every rule where Unraid's documentation is unclear or
// contradicts itself. Each is a guess until it's compared with a real server
// (task 4.3), and each can be changed here without touching the rest.
//
// "The docs" are the page named in placement.go. "The older docs" are the fuller
// version of that page, archived in January 2024:
// https://web.archive.org/web/20240110202700/https://docs.unraid.net/unraid-os/manual/shares/user-shares/

// maySplit: may a disk without this parent folder be given it?
//
// The docs number the share folder 1. Taken that way, "top level only" splits
// what sits directly in the share and keeps each Movies/Title on one disk, which
// is the use the docs suggest for it. The older docs' paragraph on that option
// would instead let files in Movies/Title split, but Unraid staff confirmed the
// first reading: https://forums.unraid.net/topic/60301-mover-ignoring-split-level/
//
// A share folder's own parent is level 0, so it can go anywhere, even on manual.
func maySplit(split int, parent string) bool {
	level := 0
	if parent != "" {
		level = strings.Count(parent, "/") + 1
	}
	return split == SplitAny || level <= split
}

// splitBeatsMinimum: the docs say that when splitting isn't allowed, files can
// fill a disk past the minimum free space. They also say the conflict "may" end
// in an out-of-space error. We read that as the disk really being full. If
// several disks have the folder, those above the minimum are still preferred.
const splitBeatsMinimum = true

// firstMark: half of the largest disk. The older docs say largest "in the array",
// so disks this share can't use count too. Forum answers disagree on that.
func firstMark(a Array) int64 {
	var largest int64
	for _, d := range a.Disks {
		largest = max(largest, d.Size)
	}
	return largest / 2
}

// aboveMark: a disk exactly at the mark is finished for this pass. In the docs'
// 8, 3 and 2 TB example the empty 2 TB disk isn't used at the 2 TB mark.
//
// The mark is worked out afresh each time from the disks that may be used. So
// deleting files can raise it again, and nothing has to be remembered.
func aboveMark(free, mark int64) bool { return free > mark }

// allowed: the docs say not to set both lists, then say included is checked
// before excluded, so a disk on both is excluded. They mention the global lists
// only for shares with no lists of their own. We always apply both, because
// writing to a disk the owner ruled out globally is the worse mistake.
func allowed(a Array, s Share, slot int) bool {
	return a.Global.Has(slot) && s.Disks.Has(slot)
}

// missingPart: split level is about array disks only. A folder that so far is only on a
// pool has to be made on the array first, so what is placed there is the topmost folder
// that's missing. The docs don't mention this case. Without it, files in a new folder
// could never leave the pool if the share doesn't split.
func missingPart(inArray func(string) bool, path string) string {
	for p := parentOf(path); p != "" && !inArray(p); p = parentOf(path) {
		path = p
	}
	return path
}

// poolMinimum: the docs name both a minimum for the pool and one for the share. Whichever
// is larger counts, because ending up on the array is the smaller mistake.
func poolMinimum(p Pool, s Share) int64 { return max(p.MinFree, s.MinFree) }
