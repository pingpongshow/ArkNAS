package manage

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"arrayinspect/internal/about"
	"arrayinspect/internal/access"
	"arrayinspect/internal/api"
	"arrayinspect/internal/docker"
	"arrayinspect/internal/gear"
	"arrayinspect/internal/notify"
	"arrayinspect/internal/rest"
	"arrayinspect/internal/share"
	"arrayinspect/internal/vm"
)

// Finding is something that isn't in order, or could be better.
type Finding struct {
	Key   string `json:"key"`   // the same as long as it's the same one
	Level string `json:"level"` // "bad", "warn" or "tip"
	Title string `json:"title"`
	Why   string `json:"why,omitempty"` // it matters
	Do    string `json:"do,omitempty"`
	Page  string `json:"page,omitempty"`  // where it can be settled
	Guide string `json:"guide,omitempty"` // that helps, such as "trouble"
}

// Problems is what was found when somebody looked.
type Problems struct {
	At     time.Time `json:"at"`
	List   []Finding `json:"list"`   // the worst first
	Looked []string  `json:"looked"` // what was looked at: "storage", "shares", "containers" and so on
	Not    []string  `json:"not"`    // what didn't answer
	Weekly bool      `json:"weekly"` // it looks by itself once a week too, and says if there is something new
}

// ProblemsSet changes whether it looks by itself.
type ProblemsSet struct {
	Weekly bool `json:"weekly"`
}

type problemBook struct {
	Off  bool      `json:"off,omitempty"`
	At   time.Time `json:"at,omitzero"`
	Keys []string  `json:"keys,omitempty"` // of what was told
}

// told is what the parts of the server say. Nil is when one didn't answer.
type answers struct {
	facts   []notify.Fact
	array   *api.Array
	pools   []api.Pool
	shares  []share.Seen
	apps    []docker.Seen
	about   *about.Info
	devices []gear.Device
	nets    []gear.Net
	without []vm.Device
	faults  []DriverFault
	ways    int // by which messages are sent
	jobs    int // backups that run by themselves
	failed  []string
	stale   int // days since the last good one
	ssh     bool
	full    int // percent of the memory that the system's own files may take
	gate    bool
	kept    bool // devices are reserved for machines
}

func problems(a answers, now time.Time) []Finding {
	out := []Finding{}
	add := func(key, level, title, why, do, page, guide string) {
		out = append(out, Finding{key, level, title, why, do, page, guide})
	}
	for _, f := range a.facts {
		l, guide := "warn", ""
		switch {
		case f.Level == notify.Urgent:
			l = "bad"
		case f.Level == notify.Note:
			l = "tip"
		}
		if strings.HasPrefix(f.Key, "storage:") {
			guide = "trouble"
		}
		add(f.Key, l, f.Title, f.Text, f.Do, f.Page, guide)
	}
	if x := a.array; x != nil {
		parity, data := 0, 0
		for _, s := range x.Slots {
			if s.Disk == "" {
				continue
			}
			if s.Parity {
				parity++
			} else {
				data++
			}
		}
		switch {
		case parity == 0 && data > 1:
			add("array:parity", "warn", "The array has no parity disk", "If a disk fails, the files on it are lost.", "Add a drive that is at least as large as the largest one", "/main", "")
		case parity > 0 && x.Schedule.Every == "off":
			add("array:check", "tip", "Parity is never checked by itself", "A fault that nobody notices shows only when a disk has to be rebuilt, and then it's too late.", "Choose a plan. Once a month or a quarter is usual", "/settings/storage", "")
		case parity > 0 && x.LastRun != nil && !x.LastRun.Ended.IsZero() && now.Sub(x.LastRun.Ended) > 200*24*time.Hour:
			add("array:check old", "warn", fmt.Sprintf("The last parity check was %d days ago", int(now.Sub(x.LastRun.Ended).Hours()/24)), "A fault that nobody notices shows only when a disk has to be rebuilt.", "Start a check when the server has little to do", "/main", "")
		}
		if x.Unclean {
			add("array:unclean", "warn", "The array wasn't stopped properly once", "Parity may not fit to the disks in a few places since then.", "Let a whole parity check run", "/main", "trouble")
		}
	}
	pools := map[string]bool{}
	for _, p := range a.pools {
		if p.Known {
			pools[p.Name] = true
		}
		if p.State == "open" && len(p.Drives) == 1 {
			n := 0
			for _, s := range a.shares {
				if s.Place.Primary == "pool:"+p.Name && s.Place.Mover != "to-secondary" {
					n++
				}
			}
			if n > 0 {
				add("pool:alone "+p.Name, "tip", "The pool "+p.Name+" has only one drive", "Shares that stay there are lost if it fails. Parity doesn't protect pools.", "Add a second drive, or make backups of these shares", "/main", "")
			}
		}
	}
	names := map[string]string{}
	for _, s := range a.shares {
		low := strings.ToLower(s.Name)
		if o := names[low]; o != "" {
			add("share:twice "+low, "warn", "The shares "+o+" and "+s.Name+" differ only in small and capital letters", "Windows and Macs show only one of them, and files seem to be lost.", "Move the files of one of them into the other", "/shares", "")
		}
		names[low] = s.Name
		for _, w := range []string{s.Place.Primary, s.Place.Secondary} {
			if n, ok := strings.CutPrefix(w, "pool:"); ok && a.pools != nil && !pools[n] {
				add("share:pool "+s.Name, "warn", "The share "+s.Name+" uses the pool "+n+", which isn't there", "New files can't go where they should.", "Choose another place for it", "/shares", "")
			}
		}
		if s.SMB.Export != "no" && s.SMB.Security == "public" {
			add("share:open "+s.Name, "tip", "Everybody in the network may change and remove files in "+s.Name, "That's also true for a virus on any computer at home.", "Say who may use it, if that isn't wanted", "/shares", "")
		}
		if low == "appdata" && len(pools) > 0 && s.Place.Primary == "array" {
			add("share:appdata", "tip", "The data of containers is on the array", "Every little change wakes the disk and parity, and containers are slow.", "Keep the share "+s.Name+" on a pool", "/shares", "")
		}
	}
	for _, x := range a.apps {
		if x.State != "running" {
			continue
		}
		for _, f := range x.Folders {
			if strings.HasPrefix(f.Outside, "/mnt/") {
				if p := strings.Split(f.Outside, "/"); len(p) > 2 && p[2] != "user" && p[2] != "user0" && p[2] != "disks" && p[2] != "remotes" && !strings.HasPrefix(p[2], "disk") && a.pools != nil && !pools[p[2]] {
					add("docker:folder "+x.Name, "warn", "The container "+x.Name+" uses "+f.Outside+", which is on no drive", "There is no pool with this name, so its files are only in memory and are gone after a restart.", "Choose a folder on storage", "/docker", "")
				}
			}
		}
	}
	if a.about != nil {
		if a.kept && !a.about.IOMMU {
			add("hardware:iommu", "warn", "Devices can't be given to machines", "Some are reserved for that, but the board doesn't do it. Mostly it's switched off in the BIOS (VT-d, AMD-Vi or IOMMU).", "Switch it on in the BIOS", "/tools/devices", "")
		}
		slow, could := 0, 0
		for _, m := range a.about.Memory.Modules {
			if m.Rated > m.Speed && m.Speed > 0 {
				slow, could = m.Speed, m.Rated
			}
		}
		if slow > 0 && slow*4 < could*3 {
			add("hardware:memory", "tip", "The memory runs slower than it could", fmt.Sprintf("It does %d MT/s of %d. Many boards only use the full speed after XMP or EXPO is switched on in the BIOS.", slow, could), "For a server the slower speed is the safer choice, so nothing has to be done", "/tools/hardware", "")
		}
	}
	for _, d := range a.devices {
		if d.Link == nil || d.Link.Slow == "" || d.By != "" || d.Held {
			continue
		}
		add("hardware:slot "+d.ID, slotLevel(d.Link), d.Name+" is slower than it could be", slotWhy(d.Link), slotDo(d.Link), "/tools/hardware", "")
	}
	for _, n := range a.nets {
		if n.Slow == "cable" && n.Mbit > 0 {
			add("hardware:cable "+n.Name, "warn", fmt.Sprintf("The network card %s runs with only %d Mbit/s", n.Name, n.Mbit), "Both ends could do more, so mostly the cable is the reason.", "Try another cable, or another socket of the switch", "/tools/hardware", "")
		}
	}
	for _, d := range a.without {
		add("hardware:driver "+d.ID, "tip", d.Name+" has no driver", "The server can't use it. If you don't miss anything, that's no problem.", "", "/tools/drivers", "")
	}
	for _, f := range a.faults {
		add("hardware:fault "+f.Driver, "warn", "The driver "+f.Driver+" has reported faults since the start", "It can be a cable, the card or a drive behind it.", "Read what it said", "/tools/drivers", "")
	}
	switch {
	case a.jobs == 0:
		add("backup:none", "warn", "There is no backup", "Parity and pools with two drives help when a drive fails. They don't help against deleting by mistake, viruses, fire and theft.", "Back up at least what can't be replaced", "/backup", "")
	case len(a.failed) > 0:
		add("backup:failed", "warn", "The last backup didn't work: "+strings.Join(a.failed, ", "), "", "Look why, and start it again", "/backup", "")
	case a.stale > 30:
		add("backup:old", "warn", fmt.Sprintf("The last good backup is %d days old", a.stale), "", "Look why nothing has run since then", "/backup", "")
	}
	if a.ways == 0 {
		add("server:ways", "tip", "Nobody is told when something goes wrong", "Problems are only shown on these pages. A failed disk may stay unnoticed for weeks.", "Choose a way to be told, such as e-mail or your phone", "/settings/notices", "")
	}
	if a.ssh {
		add("server:ssh", "tip", "SSH lets people in with a password", "Passwords can be guessed. Keys can't.", "Add a key, and then switch the password off", "/settings/access", "")
	}
	if a.full >= 85 {
		add("server:room", "warn", fmt.Sprintf("The system's own files fill %d %% of their room in memory", a.full), "If it's full, programs stop. Mostly a program writes to a folder that isn't on storage.", "Look which container or script writes there. A restart empties it", "/tools/processes", "")
	}
	if !a.gate {
		add("server:gateway", "warn", "The server has no way to the internet", "No router is set. Updates, messages and images for containers can't be loaded.", "Look at the address and gateway", "/settings/net", "")
	}
	rank := map[string]int{"bad": 0, "warn": 1, "tip": 2}
	slices.SortStableFunc(out, func(x, y Finding) int { return rank[x.Level] - rank[y.Level] })
	return out
}

// gateway says whether there is a way out, from the kernel's table.
func gateway(table string) bool {
	for _, l := range strings.Split(table, "\n")[1:] {
		if f := strings.Fields(l); len(f) > 7 && f[1] == "00000000" && f[7] == "00000000" {
			return true
		}
	}
	return false
}

func (s *Server) problemsFile() string { return filepath.Join(s.Config, "problems.json") }

func (s *Server) problemBook() (b problemBook) {
	if t, err := os.ReadFile(s.problemsFile()); err == nil {
		json.Unmarshal(t, &b)
	}
	return b
}

func (s *Server) problemWrite(b problemBook) error {
	t, _ := json.Marshal(b)
	if err := put(s.problemsFile(), string(t)+"\n", 0o600); err != nil {
		return err
	}
	return s.Persist()
}

// look asks all parts of the server. It changes nothing and wakes no drive.
func (s *Server) problems(ctx context.Context) Problems {
	out := Problems{At: time.Now().UTC().Truncate(time.Second), Looked: []string{}, Not: []string{}, Weekly: !s.problemBook().Off}
	a := answers{gate: true}
	part := func(name string, ok bool) {
		if ok {
			out.Looked = append(out.Looked, name)
		} else {
			out.Not = append(out.Not, name)
		}
	}
	a.facts, _ = s.Facts(ctx, time.Now()) // not what is only told once
	var arr api.Array
	ok := s.api.Do("GET", "/array", nil, &arr) == nil
	if ok {
		a.array = &arr
	}
	ok = s.api.Do("GET", "/pools", nil, &a.pools) == nil && ok
	part("storage", ok)
	if !ok {
		a.pools = nil
	} else if a.pools == nil {
		a.pools = []api.Pool{}
	}
	var sh api.Shares
	ok = s.api.Do("GET", "/shares", nil, &sh) == nil
	a.shares = sh.Shares
	part("shares", ok)
	if v, err := s.Docker.Look(ctx, ""); err == nil {
		a.apps = v.Apps
		part("containers", true)
	} else {
		part("containers", false)
	}
	x := s.Host.About()
	a.about = &x
	if ds, _, err := s.gear(); err == nil {
		a.devices, a.nets = ds, s.netCards(ctx, ds)
		if v, err := s.driversView(ctx); err == nil {
			a.without, a.faults = v.Without, v.Faults
		}
		part("hardware", true)
	} else {
		part("hardware", false)
	}
	if s.Boot != nil {
		a.kept = len(s.Boot.See(ctx).Settings.Devices) > 0
	}
	if s.Backups != nil {
		v := s.Backups.View()
		last := time.Time{}
		for _, j := range v.Jobs {
			if !j.On {
				continue
			}
			a.jobs++
			if j.Kept.Last != nil && j.Kept.Last.State == "failed" {
				a.failed = append(a.failed, j.Name)
			}
			if j.Kept.Good.After(last) {
				last = j.Kept.Good
			}
		}
		if !last.IsZero() {
			a.stale = int(time.Since(last).Hours() / 24)
		}
		part("backups", true)
	}
	if s.Notices != nil {
		for _, w := range s.Notices.Settings().Ways {
			if w.On {
				a.ways++
			}
		}
	}
	if s.SSH != nil {
		v := s.SSH.View()
		a.ssh = v.On && v.Password
	}
	if b, err := os.ReadFile("/proc/net/route"); err == nil {
		six, _ := os.ReadFile("/proc/net/ipv6_route")
		a.gate = gateway(string(b)) || strings.Contains(string(six), "00000000000000000000000000000000 00 00000000000000000000000000000000 00 fe80")
		part("network", true)
	}
	a.full = fullness("/")
	out.List = problems(a, time.Now())
	return out
}

var looking sync.Mutex

// weekly looks once a week, and says if there is something that it hasn't said before.
func (s *Server) weekly(ctx context.Context, now time.Time) {
	if s.Start != "" && time.Since(started) < 15*time.Minute || !looking.TryLock() {
		return
	}
	b := s.problemBook()
	if b.Off || now.Sub(b.At) < 7*24*time.Hour {
		looking.Unlock()
		return
	}
	go func() {
		defer looking.Unlock()
		v := s.problems(ctx)
		fresh := news(v.List, b.Keys)
		b.At, b.Keys = now.UTC().Truncate(time.Second), nil
		for _, p := range v.List {
			b.Keys = append(b.Keys, p.Key)
		}
		if err := s.problemWrite(b); err != nil {
			log.Printf("what was found can't be noted: %v", err)
			return
		}
		if len(fresh) == 0 {
			return
		}
		l, title := notify.Note, "The weekly look found something"
		for _, p := range fresh {
			if p.Level == "bad" || p.Level == "warn" {
				l = notify.Warning
			}
		}
		if l == notify.Note { // only tips: the page has them
			log.Printf("the weekly look found %d tips", len(fresh))
			return
		}
		t := []string{}
		for _, p := range fresh[:min(len(fresh), 5)] {
			t = append(t, p.Title)
		}
		if n := len(fresh) - len(t); n > 0 {
			t = append(t, fmt.Sprintf("and %d more", n))
		}
		s.Notices.Once(notify.Fact{Key: "problems " + b.At.Format(time.RFC3339), Level: l, Title: title, Text: strings.Join(t, ". ") + ".", Page: "/tools/problems"})
	}()
}

var started = time.Now()

// news is what wasn't there the last time, without what was told by a notice of its own.
func news(list []Finding, before []string) []Finding {
	out := []Finding{}
	for _, p := range list {
		own := strings.HasPrefix(p.Key, "array:") || strings.HasPrefix(p.Key, "pool:") || strings.HasPrefix(p.Key, "share:") || strings.HasPrefix(p.Key, "hardware:") || strings.HasPrefix(p.Key, "backup:") || slices.Contains([]string{"server:ways", "server:ssh", "server:room", "server:gateway"}, p.Key) || strings.HasPrefix(p.Key, "docker:folder ")
		if own && !slices.Contains(before, p.Key) {
			out = append(out, p)
		}
	}
	return out
}

func problemRoutes() []Route {
	r := func(method, path, says string, right Right, in, out any, do func(*Server, http.ResponseWriter, *http.Request, access.Who) (any, error)) Route {
		return Route{rest.Route{Method: method, Path: path, Says: says, In: in, Out: out}, right, do}
	}
	return []Route{
		r("GET", "/system/problems", "Looks for what isn't in order or could be better, with why it matters and where it can be settled. It only reads.", Right{Group: "system", Admin: true}, nil, Problems{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			return s.problems(q.Context()), nil
		}),
		r("PUT", "/system/problems", "Says whether the server looks by itself once a week.", commander, ProblemsSet{}, Problems{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x ProblemsSet
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			b := s.problemBook()
			b.Off = !x.Weekly
			if err := s.problemWrite(b); err != nil {
				return nil, err
			}
			return s.problems(q.Context()), nil
		}),
	}
}

// slotLevel: a card that doesn't sit firmly can be helped. A slot with fewer lanes is how the
// board is.
func slotLevel(l *gear.Link) string {
	if l.Slow == "seat" {
		return "warn"
	}
	return "tip"
}

func slotWhy(l *gear.Link) string {
	gb := func(x float64) string { return strconv.FormatFloat(x, 'f', 1, 64) }
	switch {
	case l.Need == 0:
		return fmt.Sprintf("It runs with %d of %d lanes, about %s GB/s.", l.Width, l.MostWidth, gb(l.GBs))
	case l.Need < l.GBs*1.25:
		return fmt.Sprintf("It runs with %d of %d lanes, about %s GB/s. What is on it could use up to %s GB/s, so large copies may be slightly limited.", l.Width, l.MostWidth, gb(l.GBs), gb(l.Need))
	}
	return fmt.Sprintf("It runs with %d of %d lanes, about %s GB/s. What is on it could use up to %s GB/s, so it's limited.", l.Width, l.MostWidth, gb(l.GBs), gb(l.Need))
}

func slotDo(l *gear.Link) string {
	switch {
	case l.Slow == "seat":
		return "Often the card doesn't sit firmly, or another slot takes some of them"
	case l.SlotWidth == l.Width:
		return fmt.Sprintf("The slot has only %d lanes. A slot with more would help", l.SlotWidth)
	}
	return "The slot is slower than the card. A faster one would help"
}
