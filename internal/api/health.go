package api

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"arrayinspect/internal/health"
	"arrayinspect/internal/rest"
)

// Care is how the drives are looked after. 0 means never.
type Care struct {
	Sleep    int                   `json:"sleep_after_minutes" toml:"sleep_after_minutes"` // only hard disks sleep
	SleepOf  map[string]int        `json:"sleep_after" toml:"sleep_after,omitempty"`       // the same for single drives, by ID
	Groups   [][]string            `json:"groups" toml:"groups,omitempty"`                 // drives that sleep and wake together, by ID
	Read     int                   `json:"read_every_minutes" toml:"read_every_minutes"`
	Short    int                   `json:"short_test_days" toml:"short_test_days"`
	Extended int                   `json:"extended_test_days" toml:"extended_test_days"`
	Hot      map[health.Kind][]int `json:"too_hot" toml:"too_hot"`                 // two limits in degrees Celsius: too hot, and far too hot
	HotOf    map[string][]int      `json:"too_hot_of" toml:"too_hot_of,omitempty"` // the same for single drives, by ID
	// Full and Urgent are how full a disk of the array may be, in percent, before people are
	// warned. 0 means never. FullOf has both for single disks, by ID.
	Full   int              `json:"full_percent" toml:"full_percent"`
	Urgent int              `json:"urgent_percent" toml:"urgent_percent"`
	FullOf map[string][]int `json:"full_of" toml:"full_of,omitempty"`
	// Quiet are signs of wear that give no message: "replaced", "pending", "lost", "slow",
	// "cable" or "test". Also are more numbers of SATA drives that are watched.
	Quiet []string `json:"quiet_signs" toml:"quiet_signs,omitempty"`
	Also  []int    `json:"more_signs" toml:"more_signs,omitempty"`
	// Ask is how smartctl has to talk to single drives, by ID, if it doesn't find that out.
	Ask map[string]string `json:"controllers" toml:"controllers,omitempty"`
}

func usual() Care {
	s := health.Defaults()
	c := Care{Sleep: int(s.Rest / time.Minute), Read: int(s.Every / time.Minute), Short: int(s.Short / day), Extended: int(s.Extended / day), Hot: map[health.Kind][]int{}, Full: 90, Urgent: 97}
	for k, l := range s.Hot {
		c.Hot[k] = l[:]
	}
	return c
}

const day = 24 * time.Hour

// Valid says what is wrong with the choices, if anything.
func (c Care) Valid() error {
	const year = 366
	if c.Read < 5 || c.Read > 24*60 {
		return errors.New("read_every_minutes must be from 5 to 1440")
	}
	if c.Short < 0 || c.Short > year || c.Extended < 0 || c.Extended > 5*year {
		return errors.New("the days between two tests are out of range")
	}
	sleep := func(m int) error {
		if m != 0 && (m < 5 || m > 24*60) { // stopping and starting wears a drive out
			return errors.New("a drive can sleep after 5 to 1440 minutes, or 0 for never")
		}
		return nil
	}
	if err := sleep(c.Sleep); err != nil {
		return err
	}
	for _, m := range c.SleepOf {
		if err := sleep(m); err != nil {
			return err
		}
	}
	in := map[string]bool{}
	for _, g := range c.Groups {
		for _, id := range g {
			if in[id] {
				return fmt.Errorf("%s is in two groups", id)
			}
			in[id] = true
		}
	}
	for k, l := range c.Hot {
		if !slices.Contains([]health.Kind{health.HDD, health.SSD, health.NVMe}, k) {
			return fmt.Errorf("%q isn't a kind of drive", k)
		}
		if len(l) != 2 || l[0] < 30 || l[1] <= l[0] || l[1] > 110 {
			return fmt.Errorf("too_hot for %s needs two temperatures from 30 to 110, the lower one first", k)
		}
	}
	for id, l := range c.HotOf {
		if len(l) != 2 || l[0] < 30 || l[1] <= l[0] || l[1] > 110 {
			return fmt.Errorf("%s needs two temperatures from 30 to 110, the lower one first", id)
		}
	}
	full := func(l []int) bool {
		return len(l) == 2 && l[0] >= 0 && l[0] <= 100 && l[1] >= 0 && l[1] <= 100 && (l[0] == 0 || l[1] == 0 || l[0] <= l[1])
	}
	if !full([]int{c.Full, c.Urgent}) {
		return errors.New("a disk is full from 1 to 100 percent on, and the first warning comes before the second. 0 means never")
	}
	for id, l := range c.FullOf {
		if !full(l) {
			return fmt.Errorf("%s needs two numbers of percent, the lower one first", id)
		}
	}
	for _, s := range c.Quiet {
		if !slices.Contains(health.Signs, s) {
			return fmt.Errorf("%q isn't a sign of wear", s)
		}
	}
	if len(c.Also) > 20 || slices.ContainsFunc(c.Also, func(n int) bool { return n < 1 || n > 255 }) {
		return errors.New("at most 20 more numbers can be watched, from 1 to 255")
	}
	for id, a := range c.Ask {
		if !asking.MatchString(a) {
			return fmt.Errorf("%q isn't a way to talk to %s. Such as sat, sat,12, scsi, or megaraid,3", a, id)
		}
	}
	return nil
}

// asking is what smartctl takes behind -d.
var asking = regexp.MustCompile(`^(auto|ata|scsi|nvme|sat(,auto)?(,(12|16))?|sntasmedia|sntjmicron|sntrealtek|usb(jmicron|prolific|sunplus|cypress|asm1352r)(,[0-9a-fx]{1,6}){0,2}|marvell|(megaraid|3ware|areca|cciss|hpt|aacraid)(,[0-9]{1,4}(/[0-9]{1,4}){0,2}){1,3})$`)

// Health gives the choices to what watches the drives.
func (c Care) Health() health.Settings {
	s := health.Defaults()
	s.Rest, s.Every = time.Duration(c.Sleep)*time.Minute, time.Duration(c.Read)*time.Minute
	s.Short, s.Extended, s.Groups = time.Duration(c.Short)*day, time.Duration(c.Extended)*day, c.Groups
	s.RestOf = map[string]time.Duration{}
	for id, m := range c.SleepOf {
		s.RestOf[id] = time.Duration(m) * time.Minute
	}
	for k, l := range c.Hot {
		if len(l) == 2 {
			s.Hot[k] = [2]int{l[0], l[1]}
		}
	}
	s.HotOf = map[string][2]int{}
	s.Quiet, s.Also, s.Ask = c.Quiet, c.Also, c.Ask
	for id, l := range c.HotOf {
		if len(l) == 2 {
			s.HotOf[id] = [2]int{l[0], l[1]}
		}
	}
	return s
}

func alerts(as []health.Alert, names map[string]string) []Alert {
	out := []Alert{}
	for _, a := range as {
		out = append(out, Alert{a.What, a.Drive, names[a.Drive], a.Since, string(a.Level), a.Text, a.Do})
	}
	return out
}

// news lists every alert, with the names people use.
func (s *Server) news() []Alert {
	if s.Health == nil {
		return []Alert{}
	}
	names := map[string]string{}
	for _, d := range s.Health.List() {
		names[d.ID] = d.Label
	}
	return alerts(s.Health.Alerts(), names)
}

func (s *Server) drives(http.ResponseWriter, *http.Request) (any, error) {
	out := []Drive{}
	if s.Health == nil {
		return out, nil
	}
	for _, d := range s.Health.List() {
		x := Drive{ID: d.ID, Device: d.Name, WWN: d.WWN, Kind: string(d.Kind), Name: d.Label, Power: string(d.Power), Since: d.Since, Restless: d.Restless,
			Trouble: d.Trouble, Tests: []DiskTest{}, Wakes: []Wake{}, Alerts: alerts(d.Alerts, map[string]string{d.ID: d.Label})}
		if r := d.Reading; r != nil {
			x.Read, x.Silent, x.Celsius, x.Hours, x.Failing = r.At, r.Silent, r.Temp, r.Hours, r.Judged && r.Failing
			x.Replaced, x.Pending, x.Lost, x.Cable, x.Left = r.Counts.Replaced, r.Counts.Pending, r.Counts.Lost, r.Counts.Cable, r.Left
			if r.Wear >= 0 && d.Kind != health.HDD && !r.Silent {
				x.Wear = &r.Wear
			}
		}
		if d.Test != nil {
			x.Testing = string(d.Test.Kind)
		}
		for _, r := range d.Results {
			x.Tests = append(x.Tests, DiskTest{string(r.Kind), r.By, r.Began, r.Ended, string(r.Outcome), r.Text})
		}
		for _, w := range d.Wakes {
			x.Wakes = append(x.Wakes, Wake{w.At, w.Who, int(w.Slept / time.Second)})
		}
		out = append(out, x)
	}
	return out, nil
}

// Spin says which drives should sleep or wake up.
type Spin struct {
	Drives []string `json:"drives"` // by ID; none means all
	Asleep bool     `json:"asleep"`
}

// Spun says which drives stay awake, and why.
type Spun struct {
	Stay map[string]string `json:"stay"`
}

func (s *Server) spin(_ http.ResponseWriter, q *http.Request) (any, error) {
	var x Spin
	if err := read(q, &x); err != nil {
		return nil, err
	}
	if s.Health == nil {
		return nil, invalid("nothing watches the health of the drives now")
	}
	stay, err := s.Health.Spin(x.Drives, x.Asleep)
	if err != nil {
		return nil, rest.With(http.StatusNotFound, "unknown", err)
	}
	return Spun{stay}, nil
}

// Readings is everything that a drive said about itself the last time it was asked.
type Readings struct {
	Read   time.Time      `json:"read,omitzero"`
	Values []health.Value `json:"values"`
}

func (s *Server) readings(_ http.ResponseWriter, q *http.Request) (any, error) {
	if s.Health != nil {
		for _, d := range s.Health.List() {
			if d.ID == q.PathValue("id") {
				out := Readings{Values: []health.Value{}}
				if d.Reading != nil {
					out.Read = d.Reading.At
					out.Values = append(out.Values, d.Reading.Values...)
				}
				return out, nil
			}
		}
	}
	return nil, rest.With(http.StatusNotFound, "unknown", fmt.Errorf("the drive %s isn't connected", q.PathValue("id")))
}

func (s *Server) accept(w http.ResponseWriter, q *http.Request) (any, error) {
	if s.Health == nil {
		return nil, invalid("nothing watches the health of the drives now")
	}
	id, found := q.PathValue("id"), ""
	for _, d := range s.Health.List() {
		if d.ID == id || strings.HasSuffix(d.ID, "_"+id) {
			if found != "" {
				return nil, invalid("more than one drive has the number %s", id)
			}
			found = d.ID
		}
	}
	if found == "" {
		return nil, rest.With(http.StatusNotFound, "unknown", fmt.Errorf("the drive %s isn't connected", id))
	}
	if err := s.Health.Accept(found); err != nil {
		return nil, err
	}
	return s.drives(w, q)
}

// fullness warns before a disk of the array is full. A warning ends only when there is clearly
// more room again.
func (s *Server) fullness(slots []Slot) (out []Alert) {
	if s.Settings == nil {
		return nil
	}
	c := s.Settings().Disks
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.full == nil {
		s.full = map[string]Alert{}
	}
	for _, d := range slots {
		if d.Parity || d.Room == 0 || d.Disk == "" {
			continue
		}
		lim := []int{c.Full, c.Urgent}
		if l := c.FullOf[d.Disk]; len(l) == 2 {
			lim = l
		}
		was, percent := s.full[d.Disk], float64(d.Used)/float64(d.Room)*100
		over := func(limit int, level health.Level) bool {
			less := 0.0
			if was.Level == string(level) || was.Level == string(health.Urgent) {
				less = 2
			}
			return limit > 0 && percent >= float64(limit)-less
		}
		a := Alert{What: "full", Drive: d.Disk, Name: d.Name, Since: was.Since, Text: fmt.Sprintf("The disk is %.0f%% full", percent), Do: "Delete or move files, or let shares use other disks as well. A full disk gets slower, and programs that write there stop working"}
		switch {
		case over(lim[1], health.Urgent):
			a.Level = string(health.Urgent)
		case over(lim[0], health.Warning):
			a.Level = string(health.Warning)
		default:
			delete(s.full, d.Disk)
			continue
		}
		if a.Since.IsZero() {
			a.Since = time.Now().UTC().Truncate(time.Second)
		}
		s.full[d.Disk] = a
		out = append(out, a)
	}
	return out
}
