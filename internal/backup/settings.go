// Package backup copies what the owner chose to another place, by a plan, and brings it back.
// Each version is a whole tree of folders: what didn't change since the version before is the
// same file with one more name, so it needs no more room.
package backup

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"arrayinspect/internal/keep"
	"arrayinspect/internal/script"
)

// Set is what is backed up.
type Set struct {
	ID    string   `toml:"id" json:"id"`
	Name  string   `toml:"name" json:"name"`
	Items []string `toml:"items" json:"items"` // folders, or Own ones
	Leave []string `toml:"leave,omitempty" json:"leave,omitempty"`
}

// Things of the server itself that can be part of a set.
const (
	OwnSettings   = "arknas:settings"
	OwnContainers = "arknas:containers"
)

// Place is where it goes.
type Place struct {
	ID   string `toml:"id" json:"id"`
	Name string `toml:"name" json:"name"`
	Kind string `toml:"kind" json:"kind"` // "folder", "drive", "drives", "pool", "server" or "cloud"

	Path   string  `toml:"path,omitempty" json:"path,omitempty"`     // the folder here or there, or the dataset of a pool
	Drives []Drive `toml:"drives,omitempty" json:"drives,omitempty"` // one, or a set over which everything is spread
	// On drives it's in a folder. The plugin for Unraid had another one.
	Folder string `toml:"folder,omitempty" json:"folder,omitempty"`

	Host  string `toml:"host,omitempty" json:"host,omitempty"`
	Port  int    `toml:"port,omitempty" json:"port,omitempty"`
	User  string `toml:"user,omitempty" json:"user,omitempty"`
	Known string `toml:"known,omitempty" json:"known,omitempty"` // the other server's key, which has to stay the same
	Press bool   `toml:"compress,omitempty" json:"compress,omitempty"`

	Cloud   string `toml:"cloud,omitempty" json:"cloud,omitempty"` // which kind, such as "s3"
	Encrypt bool   `toml:"encrypt,omitempty" json:"encrypt,omitempty"`
	// The key was saved by the owner somewhere else.
	Saved bool `toml:"key_saved,omitempty" json:"key_saved,omitempty"`

	Metered bool `toml:"internet,omitempty" json:"internet,omitempty"` // it's reached through the internet, so its limits count
}

// Drive is a drive that is connected from time to time.
type Drive struct {
	Serial string `toml:"serial" json:"serial"`
	Name   string `toml:"name,omitempty" json:"name,omitempty"`
	Bytes  int64  `toml:"bytes,omitempty" json:"bytes,omitempty"`
	Locked bool   `toml:"encrypted,omitempty" json:"encrypted,omitempty"`
}

// Job is one backup: what, where to, and when.
type Job struct {
	ID    string    `toml:"id" json:"id"`
	Name  string    `toml:"name" json:"name"`
	Set   string    `toml:"set" json:"set"`
	At    string    `toml:"folder,omitempty" json:"folder,omitempty"` // its folder at the destination. It stays when the name changes
	Place string    `toml:"place" json:"place"`
	On    bool      `toml:"on" json:"on"`
	When  string    `toml:"when,omitempty" json:"when,omitempty"` // a plan, or none: only by hand
	Plug  bool      `toml:"when_connected,omitempty" json:"when_connected,omitempty"`
	Keep  keep.Rule `toml:"keep" json:"keep"`
	Room  bool      `toml:"make_room,omitempty" json:"make_room,omitempty"`   // when the destination is full, the oldest versions go. Two always stay
	Rank  int       `toml:"rank,omitempty" json:"rank,omitempty"`             // lower ones first, if several wait for the internet
	Proof string    `toml:"proof,omitempty" json:"proof,omitempty"`           // a plan for reading the newest version again completely
	Taken bool      `toml:"taken_over,omitempty" json:"taken_over,omitempty"` // it goes on with folders that the plugin for Unraid made
}

// Hours are a part of the day, in minutes since midnight. From may be later than To.
type Hours struct {
	From int `toml:"from" json:"from"`
	To   int `toml:"to" json:"to"`
}

func (h Hours) on(t time.Time) bool {
	m := t.Hour()*60 + t.Minute()
	if h.From <= h.To {
		return m >= h.From && m < h.To
	}
	return m >= h.From || m < h.To
}

// Internet limits what goes through it.
type Internet struct {
	On     bool    `toml:"on" json:"on"`
	Budget int64   `toml:"budget_bytes" json:"budget_bytes"`       // each month. 0 is no limit
	Day    int     `toml:"day" json:"day"`                         // on which the month begins anew
	Hours  []Hours `toml:"hours,omitempty" json:"hours,omitempty"` // in which it may be used, or always
	Free   []Hours `toml:"free,omitempty" json:"free,omitempty"`   // in which nothing is counted
	Speed  int64   `toml:"speed_bytes" json:"speed_bytes"`         // each second. 0 is as fast as possible
}

// Rules are for all jobs.
type Rules struct {
	Tell     string   `toml:"tell" json:"tell"`                   // "all", "problems" or "none"
	Freeze   bool     `toml:"freeze" json:"freeze"`               // copy from a snapshot, where there can be one
	Parity   bool     `toml:"wait_parity" json:"wait_parity"`     // rest while the array is checked
	Close    bool     `toml:"close_drives" json:"close_drives"`   // so they can be unplugged
	Stale    int      `toml:"stale_days" json:"stale_days"`       // remind after so many days without a backup. 0 is never
	Brake    int      `toml:"brake_percent" json:"brake_percent"` // if more of the files in a folder are gone or changed, somebody is asked
	Reread   bool     `toml:"reread" json:"reread"`               // a part of the copies after each run
	Leave    []string `toml:"leave" json:"leave"`
	Internet Internet `toml:"internet" json:"internet"`
}

// Settings are all choices.
type Settings struct {
	Sets   []Set   `toml:"sets" json:"sets"`
	Places []Place `toml:"places" json:"places"`
	Jobs   []Job   `toml:"jobs" json:"jobs"`
	Rules  Rules   `toml:"rules" json:"rules"`
}

var Usual = Settings{Sets: []Set{}, Places: []Place{}, Jobs: []Job{}, Rules: Rules{Tell: "problems", Freeze: true, Parity: true, Close: true, Stale: 14, Brake: 50, Reread: true,
	Leave: []string{".Trash-*", ".Recycle.Bin", "*.tmp", "*.partial~", ".DS_Store", "Thumbs.db"}, Internet: Internet{Budget: 500e9, Day: 1}}}

var (
	validID   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,39}$`)
	validDir  = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,140}$`)
	validHost = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.:-]{0,250}[A-Za-z0-9])?$`)
	validUser = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9._-]{0,60}$`)
	notInName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)
)

func tidyName(s *string, what string) error {
	*s = strings.TrimSpace(*s)
	if *s == "" || len(*s) > 80 || strings.ContainsFunc(*s, func(r rune) bool { return r < ' ' || r == 127 }) {
		return fmt.Errorf("%s needs a name of at most 80 characters", what)
	}
	return nil
}

// Dir is the job's folder at its destination.
func (j *Job) Dir() string {
	if j.At != "" {
		return j.At
	}
	s := strings.Trim(notInName.ReplaceAllString(j.Name, "-"), "-")
	if s == "" {
		s = "job"
	}
	return s + "-" + j.ID
}

func (p *Place) base() string {
	if p.Folder != "" {
		return p.Folder
	}
	return "arknas-backup"
}

// UnitName is the folder of something in a version.
func UnitName(item string) string {
	switch item {
	case OwnSettings:
		return "settings"
	case OwnContainers:
		return "containers"
	case "/boot":
		return "flash"
	}
	if r, ok := strings.CutPrefix(item, "/mnt/user/"); ok {
		return r
	}
	return strings.TrimPrefix(strings.TrimPrefix(item, "/mnt/"), "/")
}

func validFolder(p string) error {
	if !strings.HasPrefix(p, "/mnt/") || path.Clean(p) != p || strings.ContainsFunc(p, func(r rune) bool { return r < ' ' || r == 127 }) {
		return fmt.Errorf("%q isn't a folder below /mnt", p)
	}
	if n := strings.Count(p, "/"); n < 3 && (slices.Contains([]string{"/mnt/user", "/mnt/disks", "/mnt/remotes", "/mnt/user0", "/mnt/addons"}, p)) {
		return fmt.Errorf("%s is no single place. Choose a folder in it", p)
	}
	return nil
}

func (s *Set) valid() error {
	if err := tidyName(&s.Name, "each set"); err != nil {
		return err
	}
	if len(s.Items) == 0 {
		return errors.New("choose what is part of the set")
	}
	for i, x := range s.Items {
		if x == OwnSettings || x == OwnContainers {
			continue
		}
		x = strings.TrimRight(strings.TrimSpace(x), "/")
		s.Items[i] = x
		if err := validFolder(x); err != nil {
			return err
		}
	}
	slices.Sort(s.Items)
	s.Items = slices.Compact(s.Items)
	for _, a := range s.Items {
		for _, b := range s.Items {
			if strings.HasPrefix(b, a+"/") {
				return fmt.Errorf("%s is a part of %s, so it would be there twice", b, a)
			}
			if a != b && UnitName(a) == UnitName(b) {
				return fmt.Errorf("%s and %s can't be in the same set, because they would have the same name in the backup", a, b)
			}
		}
	}
	return patterns(&s.Leave)
}

func patterns(l *[]string) error {
	var out []string
	for _, p := range *l {
		if p = strings.TrimSpace(p); p == "" {
			continue
		}
		if err := checkPattern(p); err != nil {
			return err
		}
		out = append(out, p)
	}
	*l = out
	return nil
}

func (p *Place) valid() error {
	if err := tidyName(&p.Name, "each destination"); err != nil {
		return err
	}
	if p.Folder != "" && !validID.MatchString(p.Folder) {
		return errors.New("this isn't a name for a folder on a drive")
	}
	switch p.Kind {
	case "folder":
		p.Path = strings.TrimRight(strings.TrimSpace(p.Path), "/")
		return validFolder(p.Path)
	case "drive", "drives":
		if len(p.Drives) == 0 || p.Kind == "drive" && len(p.Drives) > 1 {
			return errors.New("choose the drive")
		}
		seen := map[string]bool{}
		for i := range p.Drives {
			d := &p.Drives[i]
			if d.Serial == "" || len(d.Serial) > 200 || seen[d.Serial] {
				return errors.New("each drive needs a serial number of its own")
			}
			seen[d.Serial] = true
			if d.Name == "" {
				d.Name = d.Serial
			}
			if err := tidyName(&d.Name, "each drive"); err != nil {
				return err
			}
			p.Encrypt = p.Encrypt || d.Locked
		}
	case "pool":
		p.Path = strings.Trim(strings.TrimSpace(p.Path), "/")
		if !validDataset.MatchString(p.Path) {
			return errors.New("choose a pool with ZFS, or a dataset of it")
		}
	case "server":
		if !validHost.MatchString(p.Host) || !validUser.MatchString(p.User) || p.Port < 0 || p.Port > 65535 {
			return errors.New("the other server needs an address, a user and a port")
		}
		p.Path = strings.TrimRight(strings.TrimSpace(p.Path), "/")
		if !strings.HasPrefix(p.Path, "/") || path.Clean(p.Path) != p.Path || strings.ContainsFunc(p.Path, func(r rune) bool { return r < ' ' || r == 127 }) {
			return errors.New("the folder on the other server has to be a whole path, such as /mnt/user/backups")
		}
	case "cloud":
		p.Path = strings.Trim(strings.TrimSpace(p.Path), "/")
		if strings.ContainsFunc(p.Path, func(r rune) bool { return r < ' ' || r == 127 }) || slices.Contains(strings.Split(p.Path, "/"), "..") {
			return errors.New("this isn't a folder")
		}
	default:
		return fmt.Errorf("%q isn't a kind of destination", p.Kind)
	}
	return nil
}

var validDataset = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.:-]*(/[A-Za-z0-9][A-Za-z0-9_.: -]*)*$`)

// Versioned says whether a destination keeps whole trees that can be read here.
func (p *Place) local() bool { return p.Kind == "folder" || p.Kind == "drive" || p.Kind == "drives" }

func planned(w string) error {
	if w == "" {
		return nil
	}
	_, err := script.Next(w, time.Now())
	return err
}

func (s *Settings) valid() error {
	ids := func(what string, n int, id func(int) (*string, *string)) error {
		names, used := map[string]bool{}, map[string]bool{}
		for i := range n {
			x, name := id(i)
			if !validID.MatchString(*x) || used[*x] {
				return fmt.Errorf("%s has no number of its own", *name)
			}
			if names[strings.ToLower(*name)] {
				return fmt.Errorf("there are two %s with the name %s", what, *name)
			}
			used[*x], names[strings.ToLower(*name)] = true, true
		}
		return nil
	}
	for i := range s.Sets {
		if err := s.Sets[i].valid(); err != nil {
			return err
		}
	}
	for i := range s.Places {
		if err := s.Places[i].valid(); err != nil {
			return err
		}
	}
	for i := range s.Jobs {
		j := &s.Jobs[i]
		if err := tidyName(&j.Name, "each job"); err != nil {
			return err
		}
		set, at := s.set(j.Set), s.place(j.Place)
		if set == nil || at == nil {
			return fmt.Errorf("%s needs something to back up, and a destination", j.Name)
		}
		if j.At != "" && !validDir.MatchString(j.At) {
			return fmt.Errorf("the folder of %s has a name that can't be used", j.Name)
		}
		if err := errors.Join(planned(j.When), planned(j.Proof)); err != nil {
			return err
		}
		if j.Keep == (keep.Rule{}) {
			j.Keep.Last = 5
		}
		if err := j.Keep.Valid(); err != nil {
			return err
		}
		if at.Kind == "folder" {
			for _, x := range set.Items {
				if within(x, at.Path) || within(at.Path, x) {
					return fmt.Errorf("%s can't be backed up into itself", x)
				}
			}
		}
		if at.Kind == "pool" {
			for _, x := range set.Items {
				if strings.HasPrefix(x, "arknas:") {
					return errors.New("only datasets can go to a pool by snapshots. Choose a folder on that pool as the destination for the rest")
				}
			}
		}
	}
	r := &s.Rules
	if !slices.Contains([]string{"all", "problems", "none"}, r.Tell) {
		return errors.New("messages are for all, for problems or for none")
	}
	if r.Stale < 0 || r.Stale > 1000 {
		return errors.New("a reminder comes after 0 to 1000 days")
	}
	if r.Brake == 0 {
		r.Brake = 50
	}
	if r.Brake < 5 || r.Brake > 95 {
		return errors.New("the safety brake works from 5 to 95 percent")
	}
	n := &r.Internet
	if n.Day == 0 {
		n.Day = 1
	}
	if n.Budget < 0 || n.Speed < 0 || n.Day < 1 || n.Day > 28 {
		return errors.New("the month begins on day 1 to 28, and limits can't be below zero")
	}
	for _, h := range append(slices.Clone(n.Hours), n.Free...) {
		if h.From < 0 || h.From >= 1440 || h.To < 0 || h.To > 1440 || h.From == h.To {
			return errors.New("hours are from 00:00 to 24:00, and their end isn't their beginning")
		}
	}
	return errors.Join(patterns(&r.Leave),
		ids("sets", len(s.Sets), func(i int) (*string, *string) { return &s.Sets[i].ID, &s.Sets[i].Name }),
		ids("destinations", len(s.Places), func(i int) (*string, *string) { return &s.Places[i].ID, &s.Places[i].Name }),
		ids("jobs", len(s.Jobs), func(i int) (*string, *string) { return &s.Jobs[i].ID, &s.Jobs[i].Name }))
}

func (s *Settings) set(id string) *Set {
	if i := slices.IndexFunc(s.Sets, func(x Set) bool { return x.ID == id }); i >= 0 {
		return &s.Sets[i]
	}
	return nil
}

func (s *Settings) place(id string) *Place {
	if i := slices.IndexFunc(s.Places, func(x Place) bool { return x.ID == id }); i >= 0 {
		return &s.Places[i]
	}
	return nil
}

func (s *Settings) job(id string) *Job {
	if i := slices.IndexFunc(s.Jobs, func(x Job) bool { return x.ID == id }); i >= 0 {
		return &s.Jobs[i]
	}
	return nil
}

// within says whether p is q, or somewhere below it. A share can also be seen on the disks and
// pools that have a part of it, so /mnt/cache/Papers/x lies within /mnt/user/Papers.
func within(p, q string) bool {
	if strings.HasPrefix(p+"/", strings.TrimSuffix(q, "/")+"/") {
		return true
	}
	split := func(s string) (where, rest string) {
		where, rest, _ = strings.Cut(strings.TrimPrefix(s, "/mnt/"), "/")
		return
	}
	if !strings.HasPrefix(p, "/mnt/") || !strings.HasPrefix(q, "/mnt/") {
		return false
	}
	a, x := split(p)
	b, y := split(q)
	return (a == "user" || b == "user") && y != "" && strings.HasPrefix(x+"/", y+"/")
}
