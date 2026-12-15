package share

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"arrayinspect/internal/unraidcfg"
)

// Offer is what an Unraid system's share settings become.
type Offer struct {
	Shares  []Share  `json:"shares"`
	Include []string `json:"include_disks"` // for all shares
	Exclude []string `json:"exclude_disks"`
	Notes   []string `json:"notes"`
}

// FromUnraid converts the settings in a copy of an Unraid config folder.
func FromUnraid(dir string) (*Offer, error) {
	if _, err := os.Stat(filepath.Join(dir, "config")); err == nil {
		dir = filepath.Join(dir, "config")
	}
	o := &Offer{Shares: []Share{}, Include: []string{}, Exclude: []string{}, Notes: []string{}}
	all, err := unraidcfg.ReadKV(filepath.Join(dir, "share.cfg"))
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	o.Include, o.Exclude = list(all["shareUserInclude"]), list(all["shareUserExclude"])
	files, _ := filepath.Glob(filepath.Join(dir, "shares", "*.cfg"))
	if len(files) == 0 && all == nil {
		return nil, fmt.Errorf("%s has no share settings of an Unraid system", dir)
	}
	slices.Sort(files)
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".cfg")
		if strings.HasPrefix(name, ".") { // left by a Mac
			continue
		}
		kv, err := unraidcfg.ReadKV(f)
		if err != nil {
			return nil, err
		}
		s, notes := convert(name, kv)
		if err := s.Valid(); err != nil {
			o.Notes = append(o.Notes, fmt.Sprintf("%s: left out, because %v", name, err))
			continue
		}
		o.Shares = append(o.Shares, s)
		for _, n := range notes {
			o.Notes = append(o.Notes, name+": "+n)
		}
	}
	return o, nil
}

func list(s string) []string {
	out := []string{}
	for _, d := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' }) {
		out = append(out, strings.ToLower(d))
	}
	return out
}

// convert never guesses silently: what it can't take over exactly is in the notes.
func convert(name string, kv unraidcfg.KV) (s Share, notes []string) {
	s = Usual(name)
	s.Comment = kv["shareComment"]
	p := &s.Place
	note := func(f string, a ...any) { notes = append(notes, fmt.Sprintf(f, a...)) }
	first := kv["shareCachePool"]
	if first == "" {
		first = "cache" // before there were several pools
	}
	second := "array"
	if n := kv["shareCachePool2"]; n != "" {
		second = "pool:" + n
	}
	switch kv["shareUseCache"] {
	case "", "no":
	case "only":
		p.Primary = "pool:" + first
	case "yes":
		p.Primary, p.Secondary, p.Mover = "pool:"+first, second, "to-secondary"
	case "prefer":
		p.Primary, p.Secondary, p.Mover = "pool:"+first, second, "to-primary"
	default:
		note("its storage setting %q isn't known, so new files go to the array", kv["shareUseCache"])
	}
	switch kv["shareAllocator"] {
	case "", "highwater":
	case "mostfree":
		p.Allocation = "most-free"
	case "fillup":
		p.Allocation = "fill-up"
	default:
		note("its allocation method %q isn't known, so it uses high-water", kv["shareAllocator"])
	}
	switch l := kv["shareSplitLevel"]; l {
	case "":
	case "0":
		p.SplitLevel = "manual"
	default:
		if n, err := strconv.Atoi(l); err == nil && n > 0 && n < 100 {
			p.SplitLevel = l
		} else {
			note("its split level %q isn't known, so folders may be split anywhere", l)
		}
	}
	if f := kv["shareFloor"]; f != "" && f != "0" {
		// A bare number is in units of 1024 bytes.
		if n, err := strconv.ParseInt(f, 10, 64); err == nil && n > 0 && n < 1<<50 {
			p.MinimumFree = strconv.FormatInt(n*1024, 10)
		} else if _, err := Size(f); err == nil {
			p.MinimumFree = f
		} else {
			note("its minimum free space %q isn't known, so there is none", f)
		}
	}
	p.Include, p.Exclude = list(kv["shareInclude"]), list(kv["shareExclude"])
	if len(p.Include) > 0 && len(p.Exclude) > 0 {
		// Included disks count first, and then the excluded ones are taken away.
		p.Include = slices.DeleteFunc(p.Include, func(d string) bool { return slices.Contains(p.Exclude, d) })
		if len(p.Include) == 0 {
			note("the disks it uses and the ones it doesn't use leave none, so it may use any. Please choose")
		}
		p.Exclude = []string{}
	}
	access(&s, kv, note)
	return s, notes
}
