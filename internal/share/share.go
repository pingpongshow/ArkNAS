// Package share keeps the settings of shares, and shows every share below one folder,
// wherever its files are. What merges the disks and pools is mergerfs, with our rules for
// where new files go; see the package placement.
package share

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"

	"arrayinspect/internal/placement"
)

// Share is one share's settings, and also its file.
type Share struct {
	Name    string `toml:"name" json:"name"`
	Comment string `toml:"comment" json:"comment"`
	Place   Place  `toml:"placement" json:"placement"`
	SMB     SMB    `toml:"smb" json:"smb"`
	NFS     NFS    `toml:"nfs" json:"nfs"`
}

// Place says where a share's files are kept.
type Place struct {
	Primary     string   `toml:"primary" json:"primary"`           // where new files go: "array" or "pool:NAME"
	Secondary   string   `toml:"secondary" json:"secondary"`       // where they go when that is full, or "none"
	Mover       string   `toml:"mover" json:"mover"`               // "to-secondary", "to-primary" or "off"
	Allocation  string   `toml:"allocation" json:"allocation"`     // "high-water", "most-free" or "fill-up"
	SplitLevel  string   `toml:"split_level" json:"split_level"`   // "any", "manual" or a number
	MinimumFree string   `toml:"minimum_free" json:"minimum_free"` // such as "50GB"
	Include     []string `toml:"include_disks" json:"include_disks"`
	Exclude     []string `toml:"exclude_disks" json:"exclude_disks"`
}

// Usual is what a share gets that was made without settings, such as by a program that
// made a folder.
func Usual(name string) Share {
	return Share{Name: name, Place: Place{Primary: "array", Secondary: "none", Mover: "off", Allocation: "high-water", SplitLevel: "any", MinimumFree: "0"}, SMB: usualSMB(), NFS: usualNFS()}
}

var (
	methods = map[string]placement.Method{"high-water": placement.HighWater, "most-free": placement.MostFree, "fill-up": placement.FillUp}
	// These would be confused with something else that is below the same folder.
	taken = regexp.MustCompile(`(?i)^(disk[0-9]*|disks|user|user0|parity[0-9]*|remotes|rootshare|addons|flash|boot|global|homes|printers|ipc\$)$`)
	units = map[string]float64{"": 1, "B": 1, "KB": 1e3, "MB": 1e6, "GB": 1e9, "TB": 1e12, "KIB": 1 << 10, "MIB": 1 << 20, "GIB": 1 << 30, "TIB": 1 << 40}
	sized = regexp.MustCompile(`^([0-9]+(?:\.[0-9]+)?) ?([A-Za-z]*)$`)
)

// Size understands sizes such as 50GB.
func Size(s string) (int64, error) {
	m := sized.FindStringSubmatch(strings.TrimSpace(s))
	if m != nil {
		n, err := strconv.ParseFloat(m[1], 64)
		if u, ok := units[strings.ToUpper(m[2])]; ok && err == nil && n*u < math.MaxInt64/2 {
			return int64(n * u), nil
		}
	}
	return 0, fmt.Errorf("%q isn't a size such as 50GB", s)
}

func slots(names []string) (out []int, err error) {
	for _, n := range names {
		d, ok := strings.CutPrefix(strings.ReplaceAll(strings.ToLower(n), " ", ""), "disk")
		i, e := strconv.Atoi(d)
		if !ok || e != nil || i < 1 || i > 28 {
			return nil, fmt.Errorf("%q isn't a disk of the array, such as disk1", n)
		}
		out = append(out, i)
	}
	return out, nil
}

// named checks a share's name. Samba and Windows have to be able to use it too.
func named(n string) error {
	switch {
	case n == "" || len(n) > 80 || strings.HasPrefix(n, ".") || strings.TrimSpace(n) != n || strings.HasSuffix(n, "."):
		return fmt.Errorf("%q can't be a share's name. It has to be 1 to 80 characters long, and may not begin with a dot or end with a dot or space", n)
	case strings.ContainsAny(n, `/\:*?"<>|[];=,+%`) || strings.ContainsFunc(n, func(r rune) bool { return r < ' ' || r == 127 || r == '\ufffd' }):
		return fmt.Errorf("%q can't be a share's name. It may not contain any of / \\ : * ? \" < > | [ ] ; = , + %%", n)
	case taken.MatchString(n):
		return fmt.Errorf("the name %q is needed for something else", n)
	}
	return nil
}

func pool(where string) (string, bool) { return strings.CutPrefix(where, "pool:") }

// rule checks the settings, and gives them in the form that the placement rules have.
func (p Place) rule() (r placement.Share, err error) {
	bad := func(f string, a ...any) (placement.Share, error) { return placement.Share{}, fmt.Errorf(f, a...) }
	tier := func(w string) (string, error) {
		if n, ok := pool(w); ok && n != "" {
			return n, nil
		} else if w == "array" {
			return "", nil
		} else if w == "none" {
			return placement.Nowhere, nil
		}
		return "", fmt.Errorf("%q isn't a place. Use array, or pool:NAME", w)
	}
	if r.First, err = tier(p.Primary); err != nil {
		return r, err
	}
	if r.Then, err = tier(p.Secondary); err != nil {
		return r, err
	}
	switch {
	case p.Primary == "none":
		return bad("a share needs a first place: array, or pool:NAME")
	case p.Primary == p.Secondary:
		return bad("the first and the second place are the same")
	case p.Primary == "array" && p.Secondary != "none":
		return bad("a share that begins on the array can't have a second place. Make the pool the first place, and let the mover move to-secondary")
	case p.Mover != "off" && p.Mover != "to-secondary" && p.Mover != "to-primary":
		return bad("%q isn't a choice for the mover: to-secondary, to-primary or off", p.Mover)
	case p.Mover != "off" && p.Secondary == "none":
		return bad("without a second place, the mover has nothing to do. Choose off")
	}
	var ok bool
	if r.Method, ok = methods[p.Allocation]; !ok {
		return bad("%q isn't a way to choose a disk: high-water, most-free or fill-up", p.Allocation)
	}
	switch p.SplitLevel {
	case "any":
		r.Split = placement.SplitAny
	case "manual":
		r.Split = placement.SplitManual
	default:
		if r.Split, err = strconv.Atoi(p.SplitLevel); err != nil || r.Split < 1 || r.Split > 99 {
			return bad("%q isn't a split level: any, manual, or a number from 1", p.SplitLevel)
		}
	}
	if r.MinFree, err = Size(p.MinimumFree); err != nil {
		return r, err
	}
	if len(p.Include) > 0 && len(p.Exclude) > 0 {
		return bad("choose either the disks to use, or those not to use")
	}
	if r.Disks.Include, err = slots(p.Include); err != nil {
		return r, err
	}
	r.Disks.Exclude, err = slots(p.Exclude)
	return r, err
}

// Valid says what is wrong with the settings.
func (s Share) Valid() error {
	_, err := s.Place.rule()
	return errors.Join(named(s.Name), err, s.SMB.valid(), s.NFS.valid())
}

type file struct {
	Schema int `toml:"schema"`
	Share
}

func encode(s Share) ([]byte, error) {
	var b bytes.Buffer
	for _, l := range []*[]string{&s.Place.Include, &s.Place.Exclude, &s.SMB.Write, &s.SMB.Read, &s.NFS.Write, &s.NFS.Read} {
		if *l == nil {
			*l = []string{}
		}
	}
	err := toml.NewEncoder(&b).Encode(file{1, s})
	return b.Bytes(), err
}

func decode(b []byte) (Share, error) {
	f := file{Share: Usual("")}
	m, err := toml.Decode(string(b), &f)
	if err != nil {
		return Share{}, err
	}
	if u := m.Undecoded(); len(u) > 0 {
		return Share{}, fmt.Errorf("%q isn't a setting", u[0].String())
	}
	if f.Schema != 1 {
		return Share{}, fmt.Errorf("schema %d is from another version", f.Schema)
	}
	return f.Share, f.Share.Valid()
}

// fileName can be used on any computer, whatever the share is called.
func fileName(share string) string {
	var b strings.Builder
	for _, c := range []byte(strings.ToLower(share)) {
		if c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_' {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02x", c)
		}
	}
	return b.String() + ".toml"
}
