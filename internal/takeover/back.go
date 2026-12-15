package takeover

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"arrayinspect/internal/api"
	"arrayinspect/internal/array"
	"arrayinspect/internal/superblock"
)

// Back says whether the server may be started with Unraid's stick again. Unraid believes
// what its stick says about the disks, also if that isn't true any more, and then damages
// files. So everything that the stick says is compared with what is.
type Back struct {
	Answer string   `json:"answer"` // "yes", "first" if something has to be done first, or "no"
	Why    []string `json:"why"`    // why not
	First  []string `json:"first"`  // what has to be done first, here or there
	Look   []string `json:"look"`   // what will be different there
}

func (b *Back) no(f string, a ...any)    { b.Why = append(b.Why, fmt.Sprintf(f, a...)) }
func (b *Back) first(f string, a ...any) { b.First = append(b.First, fmt.Sprintf(f, a...)) }
func (b *Back) look(f string, a ...any)  { b.Look = append(b.Look, fmt.Sprintf(f, a...)) }

func sameID(a, b string) bool {
	n := func(s string) string { return strings.Join(strings.Fields(strings.ReplaceAll(s, "_", " ")), "_") }
	return a != "" && n(a) == n(b)
}

// Compare looks at all of it.
func (f *Found) Compare(a api.Array, pools []api.Pool) (b Back) {
	b = Back{Why: []string{}, First: []string{}, Look: []string{}}
	f.compareArray(a, &b)
	f.comparePools(a, pools, &b)
	b.look("Changes of shares, users, containers, virtual machines and settings that you made here aren't known there. Files are the same")
	b.look("A container that was updated here may have changed its own files so that the older one there can't read them. Update it there too")
	switch {
	case len(b.Why) > 0:
		b.Answer = "no"
	case len(b.First) > 0:
		b.Answer = "first"
	default:
		b.Answer = "yes"
	}
	return b
}

func (f *Found) compareArray(a api.Array, b *Back) {
	raw, err := read(f.file("super.dat"), mostFile)
	var old *superblock.Superblock
	if err == nil {
		old, err = superblock.Parse(raw)
	}
	switch {
	case !f.there("super.dat"):
		if a.State != "empty" {
			b.no("Unraid's stick knows no array, but there is one here")
		}
		return
	case err != nil:
		b.no("what the stick says about the array can't be read (%v)", err)
		return
	case a.State == "empty": // it was never taken over, so it's as it was
		return
	case a.Error != "" || a.Busy || a.Cut != "":
		b.no("the array is being changed right now, or a change was cut short. Finish that first")
		return
	}
	if w := a.Work; w != nil && !w.Ended {
		b.no("the array is busy: %s. Wait for its end", w.What)
	}
	for _, j := range a.Jobs {
		if !j.Ended {
			b.no("something hasn't ended: %s. Wait for its end", strings.TrimSpace(j.What+" "+j.Disk))
		}
	}
	here := map[string]api.Slot{}
	for _, s := range a.Slots {
		here[s.Name] = s
	}
	parity := false
	for i, d := range old.Disks {
		n := array.SlotName(i)
		s, have := here[n]
		was := d.ID != "" || d.SizeKB != 0
		parity = parity || have && s.Parity
		switch {
		case !was && !have:
		case !was:
			b.no("%s was added here, and Unraid's stick doesn't know it: %s", n, s.Disk)
		case !have:
			b.no("%s was removed here, and Unraid's stick still has it: %s", n, d.ID)
		case !sameID(d.ID, s.Disk) && s.Disk != "":
			b.no("%s is another disk now: %s, and no longer %s", n, s.Disk, d.ID)
		case d.SizeKB<<10 != s.Bytes:
			b.no("the size of %s has changed", n)
		case (s.Condition == "ok") != d.Healthy():
			if s.Condition == "ok" {
				b.no("%s is in use again here, but out of use on Unraid's stick", n)
			} else {
				b.no("%s is %s here. Unraid would take its old contents for the right ones", n, s.Condition)
			}
		case !s.Parity && s.Filesystem != "":
			kind := f.Disk["diskFsType."+strconv.Itoa(i)]
			b.kind(n, kind, s.Filesystem, s.Encrypted)
		}
	}
	if parity {
		if c := a.LastRun; a.Unclean {
			b.first("Since the last crash or power cut, there was no complete parity check. Run one here, or one in Unraid as the first thing there. Unraid doesn't know that it's needed")
		} else if c != nil && c.Errors > 0 && !c.Correct {
			b.first("The last parity check found errors and didn't correct them. Clear that up here")
		}
	}
}

// kind compares a filesystem with what Unraid expects. Unraid offers to format what it
// doesn't recognise.
func (b *Back) kind(name, was, fs string, vault bool) {
	if was == "" || was == "auto" {
		if vault {
			b.look("Unraid asks for the key of %s before it starts the array", name)
		}
		return
	}
	plain, dark := strings.CutPrefix(was, "luks:")
	if plain, _, _ = strings.Cut(plain, "-"); (plain == fs || plain == "") && dark == vault {
		return
	}
	now := fs
	if vault {
		now += " - encrypted"
	}
	b.first("In Unraid, before you start the array there, change the file system of %s to \"%s\". Until then, Unraid can't read it, and offers to format it. Don't do that", name, now)
}

func (f *Found) comparePools(a api.Array, pools []api.Pool, b *Back) {
	type want struct {
		name, fs, uuid string
		ids            []string
	}
	var all []*want
	for _, p := range f.Pools { // further drives of a ZFS pool have settings of their own, named POOL~ROLE
		n, _, more := strings.Cut(p.Name, "~")
		i := slices.IndexFunc(all, func(w *want) bool { return w.name == n })
		if i < 0 {
			all, i = append(all, &want{name: n}), len(all)
		}
		if all[i].ids = append(all[i].ids, p.DiskIDs...); !more {
			all[i].fs, all[i].uuid = p.FSType, p.UUID
		}
	}
	known := map[string]bool{}
	for _, w := range all {
		i := slices.IndexFunc(pools, func(p api.Pool) bool {
			return p.Known && (p.Name == w.name || w.uuid != "" && p.UUID == w.uuid)
		})
		if i < 0 { // it was never taken over, or given up here
			for _, id := range w.ids {
				if at := user(id, a, pools); at != "" {
					b.no("the drive %s belongs to %s here, but to the pool %s on Unraid's stick", id, at, w.name)
				}
			}
			continue
		}
		p := pools[i]
		known[p.Name] = true
		var have []string
		for _, d := range p.Drives {
			have = append(have, d.ID)
		}
		have = append(have, p.Missing...)
		in := func(l []string, id string) bool {
			return slices.ContainsFunc(l, func(x string) bool { return sameID(x, id) })
		}
		changed := false
		for _, id := range w.ids {
			if !in(have, id) {
				b.no("the pool %s doesn't use the drive %s any more, but Unraid's stick says so", w.name, id)
				changed = true
			}
		}
		for _, id := range have {
			if !in(w.ids, id) {
				b.no("the pool %s has the drive %s now, which Unraid's stick doesn't know", w.name, id)
				changed = true
			}
		}
		switch {
		case p.Busy || p.Work != "":
			b.no("the pool %s is being changed. Wait for its end", p.Name)
		case p.State == "unusable" || len(p.Missing) > 0 || p.Degraded:
			b.no("the pool %s isn't in order. Repair it first", p.Name)
		case !changed && p.Filesystem != "":
			b.kind("the pool "+w.name, w.fs, p.Filesystem, p.Encrypted)
		}
		if p.Name != w.name {
			b.look("The pool %s is called %s there", p.Name, w.name)
		}
	}
	for _, p := range pools {
		if p.Known && !known[p.Name] {
			b.look("Unraid doesn't know the pool %s. Don't format its drives there", p.Name)
			if p.Filesystem == "zfs" && old(f.Version, 7) {
				b.look("The ZFS pool %s was made for Unraid 7. An older one may only be able to read it", p.Name)
			}
		}
	}
}

// user says what uses a drive now.
func user(id string, a api.Array, pools []api.Pool) string {
	for _, s := range a.Slots {
		if sameID(s.Disk, id) {
			return "the array, as " + s.Name
		}
	}
	for _, p := range pools {
		if p.Known && slices.ContainsFunc(p.Drives, func(d api.PoolDrive) bool { return sameID(d.ID, id) }) {
			return "the pool " + p.Name
		}
	}
	return ""
}

// old reports whether a version of Unraid is known and older than a main number.
func old(version string, than int) bool {
	n, err := strconv.Atoi(strings.SplitN(version, ".", 2)[0])
	return err == nil && n < than
}
