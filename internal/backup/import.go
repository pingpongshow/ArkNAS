package backup

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"

	"arrayinspect/internal/keep"
)

// Offer is what a plugin for Unraid had set up, as it would be here.
type Offer struct {
	Settings
	Notes []string `json:"notes"`
	Here  bool     `json:"here"` // all of it is here already
	where map[string]map[string]string
}

type theirs struct {
	Settings struct {
		Notify   string   `json:"notify"`
		Freeze   *bool    `json:"zfsSnapshots"`
		Parity   *bool    `json:"skipDuringParity"`
		Close    *bool    `json:"unmountUsbAfter"`
		Stale    *int     `json:"staleDays"`
		Leave    []string `json:"excludes"`
		Internet struct {
			On      bool            `json:"enabled"`
			Budget  float64         `json:"budgetGB"`
			Day     int             `json:"resetDay"`
			Windows json.RawMessage `json:"windows"` // an empty list may have become something else
			Free    bool            `json:"freeWindows"`
			Speed   float64         `json:"bwlimitMBps"`
		} `json:"internet"`
	} `json:"settings"`
	Sets []struct {
		ID, Name string
		Items    []string
		Excludes []string
	} `json:"sets"`
	Places []struct {
		ID, Name, Type, Serial, Host, User, Path, Remote string
		Capacity                                         float64
		Port                                             int
		Metered, Compress                                bool
		Drives                                           []struct {
			Serial, Name string
			Capacity     float64
		}
	} `json:"destinations"`
	Jobs []struct {
		ID, Name      string
		SetID, DestID string
		Schedule      struct {
			Preset, Time, Cron string
			Dow, Dom           json.RawMessage
		}
		OnConnect bool
		Keep      int
		Priority  int
	} `json:"jobs"`
}

func digits(r json.RawMessage, usual int) int {
	if n, err := strconv.Atoi(strings.Trim(string(r), `"`)); err == nil {
		return n
	}
	return usual
}

func minutes(s string) (int, error) {
	h, m, ok := strings.Cut(s, ":")
	a, e1 := strconv.Atoi(h)
	b, e2 := strconv.Atoi(m)
	if !ok || e1 != nil || e2 != nil || a < 0 || a > 24 || b < 0 || b > 59 || a*60+b > 1440 {
		return 0, fmt.Errorf("%q isn't a time", s)
	}
	return a*60 + b, nil
}

// Read understands what the plugin has stored: its settings, and what it knew.
func Read(config, known []byte) (*Offer, error) {
	var t theirs
	if err := json.Unmarshal(config, &t); err != nil {
		return nil, fmt.Errorf("the settings of the backup plugin can't be read: %w", err)
	}
	if len(t.Sets)+len(t.Places)+len(t.Jobs) == 0 {
		return nil, errors.New("the backup plugin had nothing set up")
	}
	o := &Offer{Settings: clone(Usual), Notes: []string{}, where: map[string]map[string]string{}}
	note := func(s string, a ...any) { o.Notes = append(o.Notes, fmt.Sprintf(s, a...)) }
	r, n := &o.Rules, t.Settings.Internet
	if x := t.Settings.Notify; x == "all" || x == "problems" || x == "none" {
		r.Tell = x
	}
	for _, p := range []struct {
		to   *bool
		from *bool
	}{{&r.Freeze, t.Settings.Freeze}, {&r.Parity, t.Settings.Parity}, {&r.Close, t.Settings.Close}} {
		if p.from != nil {
			*p.to = *p.from
		}
	}
	if x := t.Settings.Stale; x != nil && *x >= 0 && *x <= 1000 {
		r.Stale = *x
	}
	pats := func(l []string, of string) (out []string) {
		for _, p := range l {
			if p = strings.TrimSpace(p); p == "" {
				continue
			} else if checkPattern(p) != nil {
				note("the pattern %q of %s can't be used here", p, of)
			} else {
				out = append(out, p)
			}
		}
		return out
	}
	if t.Settings.Leave != nil {
		r.Leave = pats(t.Settings.Leave, "the settings")
	}
	r.Internet = Internet{On: n.On, Budget: int64(n.Budget * 1e9), Day: max(1, min(28, n.Day)), Speed: int64(n.Speed * 1e6)}
	var ws []struct{ From, To string }
	json.Unmarshal(n.Windows, &ws)
	for _, w := range ws {
		a, e1 := minutes(w.From)
		b, e2 := minutes(w.To)
		if e1 != nil || e2 != nil || a == b || a == 1440 {
			note("the hours %s to %s can't be used here", w.From, w.To)
			continue
		}
		r.Internet.Hours = append(r.Internet.Hours, Hours{a, b})
	}
	if n.Free {
		r.Internet.Free = append([]Hours{}, r.Internet.Hours...)
	}
	for _, x := range t.Sets {
		s := Set{ID: x.ID, Name: x.Name, Leave: pats(x.Excludes, x.Name)}
		for _, p := range x.Items {
			p = strings.TrimRight(p, "/")
			if p == "/boot" || strings.HasPrefix(p, "/boot/") {
				note("in “%s”, Unraid's stick becomes the settings of this server", x.Name)
				p = OwnSettings
			}
			s.Items = append(s.Items, p)
		}
		if err := s.valid(); err != nil {
			note("the set “%s” can't be taken over: %v", x.Name, err)
			continue
		}
		o.Sets = append(o.Sets, s)
	}
	for _, x := range t.Places {
		p := Place{ID: x.ID, Name: x.Name, Metered: x.Metered}
		switch x.Type {
		case "local":
			p.Kind, p.Path = "folder", x.Path
		case "usb":
			p.Kind, p.Folder, p.Drives = "drive", "unraid-backup", []Drive{{Serial: x.Serial, Name: x.Name, Bytes: int64(x.Capacity)}}
		case "usbset":
			p.Kind, p.Folder = "drives", "unraid-backup"
			for i, d := range x.Drives {
				if d.Name == "" {
					d.Name = fmt.Sprintf("Drive %d", i+1)
				}
				p.Drives = append(p.Drives, Drive{Serial: d.Serial, Name: d.Name, Bytes: int64(d.Capacity)})
			}
		case "remote":
			p.Kind, p.Host, p.User, p.Port, p.Path, p.Press = "server", x.Host, x.User, x.Port, x.Path, x.Compress
			if p.User == "" {
				p.User = "root"
			}
			note("“%s”: confirm the key of that server under Destinations, and let this server in there. ArkNAS has a key of its own", x.Name)
		default:
			note("“%s” is a cloud. Its access was set up in rclone and isn't on the stick, so add it under Destinations", x.Name)
			continue
		}
		if err := p.valid(); err != nil {
			note("the destination “%s” can't be taken over: %v", x.Name, err)
			continue
		}
		o.Places = append(o.Places, p)
	}
	for _, x := range t.Jobs {
		j := Job{ID: x.ID, Name: x.Name, Set: x.SetID, Place: x.DestID, Plug: x.OnConnect, Keep: keep.Rule{Last: max(1, min(x.Keep, 1000))}, Rank: x.Priority, Taken: true}
		if o.set(j.Set) == nil || o.place(j.Place) == nil {
			note("the job “%s” can't be taken over, as its set or its destination can't", x.Name)
			continue
		}
		j.At = j.Dir()
		at, err := minutes(x.Schedule.Time)
		if err != nil {
			at = 120
		}
		h, m := at/60%24, at%60
		switch x.Schedule.Preset {
		case "hourly":
			j.When = fmt.Sprintf("%d * * * *", m)
		case "daily":
			j.When = fmt.Sprintf("%d %d * * *", m, h)
		case "weekly":
			j.When = fmt.Sprintf("%d %d * * %d", m, h, digits(x.Schedule.Dow, 0))
		case "monthly":
			j.When = fmt.Sprintf("%d %d %d * *", m, h, digits(x.Schedule.Dom, 1))
		case "custom":
			j.When = strings.Join(strings.Fields(x.Schedule.Cron), " ")
		}
		if err := planned(j.When); err != nil {
			note("the plan of “%s” can't be used here (%s), so choose a new one", x.Name, j.When)
			j.When = ""
		}
		o.Jobs = append(o.Jobs, j)
	}
	// On which drive each folder was. So nothing has to be copied to another one.
	var k struct {
		Where map[string]map[string]string `json:"assignments"`
	}
	json.Unmarshal(known, &k)
	for _, j := range o.Jobs {
		for u, serial := range k.Where[j.Place] {
			if path.Clean(u) != u || strings.HasPrefix(u, "/") || u == ".." || strings.HasPrefix(u, "../") {
				continue
			}
			if o.where[j.Place] == nil {
				o.where[j.Place] = map[string]string{}
			}
			o.where[j.Place][j.ID+":"+u] = serial
		}
	}
	if err := o.Settings.valid(); err != nil {
		return nil, err
	}
	return o, nil
}

// Look says whether everything of an offer is here.
func (m *Manager) Look(o *Offer) {
	m.mu.Lock()
	defer m.mu.Unlock()
	o.Here = true
	for _, x := range o.Jobs {
		o.Here = o.Here && m.set.job(x.ID) != nil
	}
	for _, x := range o.Places {
		o.Here = o.Here && m.set.place(x.ID) != nil
	}
	for _, x := range o.Sets {
		o.Here = o.Here && m.set.set(x.ID) != nil
	}
}

// Take takes it over. Jobs stay switched off until somebody says otherwise, as Unraid may still
// use the same drives. What is here already stays as it is.
func (m *Manager) Take(o *Offer) error {
	return m.change(func(s *Settings) error {
		if len(s.Jobs)+len(s.Places)+len(s.Sets) == 0 {
			s.Rules = o.Rules
		}
		// Names that are used here already get an addition.
		other := func(name string, used func(string) bool) string {
			for n := name; ; n += " (Unraid)" {
				if !used(strings.ToLower(n)) {
					return n
				}
			}
		}
		for _, x := range o.Sets {
			if s.set(x.ID) == nil {
				x.Name = other(x.Name, func(n string) bool {
					return slices.ContainsFunc(s.Sets, func(y Set) bool { return strings.ToLower(y.Name) == n })
				})
				s.Sets = append(s.Sets, x)
			}
		}
		for _, x := range o.Places {
			if s.place(x.ID) == nil {
				x.Name = other(x.Name, func(n string) bool {
					return slices.ContainsFunc(s.Places, func(y Place) bool { return strings.ToLower(y.Name) == n })
				})
				s.Places = append(s.Places, x)
			}
		}
		for _, x := range o.Jobs {
			if s.job(x.ID) == nil {
				x.On = false
				x.Name = other(x.Name, func(n string) bool {
					return slices.ContainsFunc(s.Jobs, func(y Job) bool { return strings.ToLower(y.Name) == n })
				})
				s.Jobs = append(s.Jobs, x)
			}
		}
		for p, w := range o.where {
			if m.st.Where[p] == nil {
				m.st.Where[p] = w
			}
		}
		return nil
	})
}
