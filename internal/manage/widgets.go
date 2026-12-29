package manage

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"arrayinspect/internal/access"
	"arrayinspect/internal/api"
	"arrayinspect/internal/home"
	"arrayinspect/internal/notify"
	"arrayinspect/internal/rest"
)

// The widgets of the home page. What they show is worked out here, kept for a while, and the
// page for everybody gets only what may be seen there.

// WidgetSeen is one widget with what it shows now.
type WidgetSeen struct {
	home.Widget
	Data any    `json:"data,omitempty"`
	Why  string `json:"why,omitempty"` // what it shows can't be found out
}

// HomeWidgets are those of one page.
type HomeWidgets struct {
	Widgets []WidgetSeen `json:"widgets"`
	AppsAt  *home.Spot   `json:"apps_at,omitempty"` // where the programs are on this page
}

// WidgetDraft are widgets that aren't kept yet.
type WidgetDraft struct {
	Widgets  []home.Widget `json:"widgets"`
	Everyone bool          `json:"everyone,omitempty"` // as on the page for everybody
}

// What the widgets show.
type (
	StatusData struct {
		Since    time.Time `json:"since"`
		Version  string    `json:"version,omitempty"`
		Level    string    `json:"level"` // the worst of what isn't in order: "" when all is well
		Count    int       `json:"count"`
		Running  int       `json:"running"` // apps
		Apps     int       `json:"apps"`
		Array    string    `json:"array,omitempty"`
		Checking int       `json:"checking,omitempty"` // percent of a parity check or rebuild that runs
	}
	SpaceData struct {
		Places []Space `json:"places"`
	}
	Space struct {
		Name  string `json:"name"`
		Bytes uint64 `json:"bytes"`
		Used  uint64 `json:"used"`
		State string `json:"state"`
	}
	LoadData struct {
		CPU     []*float64 `json:"cpu"` // the last hour, a value a minute
		Temp    *float64   `json:"celsius,omitempty"`
		Memory  uint64     `json:"memory"`
		Used    uint64     `json:"memory_used"`
		Percent *float64   `json:"percent,omitempty"`
	}
	NetData struct {
		In     float64   `json:"in"` // bytes a second
		Out    float64   `json:"out"`
		Cards  []NetCard `json:"cards"`
		Public string    `json:"public,omitempty"`
	}
	NetCard struct {
		Name      string   `json:"name"`
		Up        bool     `json:"up"`
		Mbit      int      `json:"mbit,omitempty"`
		Addresses []string `json:"addresses,omitempty"`
	}
	ListData struct {
		Count  int        `json:"count"`
		Levels []string   `json:"levels,omitempty"` // the worst first, one for each of Count
		Items  []ListItem `json:"items,omitempty"`  // not on the page for everybody, unless allowed
	}
	ListItem struct {
		Title string    `json:"title"`
		Says  string    `json:"says,omitempty"`
		Level string    `json:"level,omitempty"`
		Time  time.Time `json:"time,omitzero"`
		Page  string    `json:"page,omitempty"`
	}
	BackupData struct {
		Jobs   int        `json:"jobs"`
		Failed int        `json:"failed"`
		Good   time.Time  `json:"good,omitzero"` // the newest that worked
		Next   time.Time  `json:"next,omitzero"`
		Items  []ListItem `json:"items,omitempty"`
	}
	DriveData struct {
		Good  int        `json:"good"`
		Watch int        `json:"watch"`
		Bad   int        `json:"bad"`
		Items []ListItem `json:"items,omitempty"`
	}
	MediaData struct {
		Count   int            `json:"count"`
		Playing []home.Playing `json:"playing,omitempty"`
	}
)

type shownData struct {
	at   time.Time
	data any
	why  string
}

// widgetCache keeps what widgets showed, so that a page that many have open asks little.
type widgetCache struct {
	mu   sync.Mutex
	m    map[string]shownData
	busy map[string]*sync.Mutex
}

// lasts says how long a widget's data is kept.
func lasts(kind string) time.Duration {
	switch kind {
	case "drives":
		return 10 * time.Minute
	case "clock":
		return 30 * time.Minute
	case "pihole", "storage", "backups", "apps":
		return time.Minute
	case "media", "downloads":
		return 20 * time.Second
	}
	return 10 * time.Second
}

var widgetCaches sync.Map // *Server → *widgetCache

func (s *Server) widgetCache() *widgetCache {
	c, _ := widgetCaches.LoadOrStore(s, &widgetCache{m: map[string]shownData{}, busy: map[string]*sync.Mutex{}})
	return c.(*widgetCache)
}

// cached works it out once in a while. The key has all that changes what is shown.
func (c *widgetCache) get(key string, keep time.Duration, now time.Time, work func() (any, error)) (any, string) {
	c.mu.Lock()
	one := c.busy[key]
	if one == nil {
		one = &sync.Mutex{}
		c.busy[key] = one
	}
	c.mu.Unlock()
	one.Lock() // somebody else may be asking just now
	defer one.Unlock()
	c.mu.Lock()
	k, ok := c.m[key]
	c.mu.Unlock()
	if ok && now.Sub(k.at) < keep {
		return k.data, k.why
	}
	d, err := work()
	k = shownData{at: now, data: d}
	if err != nil {
		k.data, k.why = nil, err.Error()
	}
	c.mu.Lock()
	for x, y := range c.m { // old ones go
		if now.Sub(y.at) > time.Hour {
			delete(c.m, x)
		}
	}
	c.m[key] = k
	c.mu.Unlock()
	return k.data, k.why
}

// homeWidgets works out a page's widgets. admin is the administrator's page.
func (s *Server) homeWidgets(ctx context.Context, admin bool) HomeWidgets {
	x := s.Home.Settings()
	out := s.lookWidgets(ctx, x.Widgets, admin)
	if out.AppsAt = x.AppsAtPublic; admin {
		out.AppsAt = x.AppsAt
	}
	return out
}

// draftWidgets works them out before they're kept. A program is only asked as it was set up:
// its key must not go to an address that somebody only tries.
func (s *Server) draftWidgets(ctx context.Context, x WidgetDraft) HomeWidgets {
	kept := s.Home.Settings().Widgets
	return s.lookWidgets(ctx, x.Widgets, !x.Everyone, func(w home.Widget) string {
		if err := w.Valid(); err != nil {
			return err.Error()
		}
		same := func(k home.Widget) bool {
			return k.ID == w.ID && k.Kind == w.Kind && k.Service == w.Service && k.To == w.To && k.User == w.User
		}
		if (w.Kind == "media" || w.Kind == "downloads") && (w.Secret != "" || !slices.ContainsFunc(kept, same)) {
			return "it's shown after it was saved"
		}
		return ""
	})
}

func (s *Server) lookWidgets(ctx context.Context, widgets []home.Widget, admin bool, not ...func(home.Widget) string) HomeWidgets {
	out := HomeWidgets{Widgets: []WidgetSeen{}}
	now := time.Now()
	c := s.widgetCache()
	var wg sync.WaitGroup
	for _, w := range widgets {
		if !w.Shows(admin) {
			continue
		}
		seen := WidgetSeen{Widget: w}
		if !admin {
			seen.Widget = w.Plain()
		}
		seen.Widget.Secret = ""
		out.Widgets = append(out.Widgets, seen)
		i := len(out.Widgets) - 1
		for _, f := range not {
			out.Widgets[i].Why = cmp.Or(out.Widgets[i].Why, f(w))
		}
		if out.Widgets[i].Why != "" {
			continue
		}
		if w.Kind == "search" || w.Kind == "bookmarks" || w.Kind == "clock" && !w.Weather {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, done := context.WithTimeout(ctx, 8*time.Second)
			defer done()
			key := w.ID + "|" + w.Kind + "|" + w.To + "|" + w.Service + "|" + w.User
			if w.Kind == "clock" {
				key = "weather|" + strconv.FormatFloat(w.Lat, 'f', 2, 64) + "," + strconv.FormatFloat(w.Lon, 'f', 2, 64)
			}
			d, why := c.get(key, lasts(w.Kind), now, func() (any, error) { return s.widgetData(ctx, w) })
			out.Widgets[i].Data, out.Widgets[i].Why = plainData(w, d, admin), why
		}()
	}
	wg.Wait()
	return out
}

// plainData leaves out what only the administrator may see. What is kept is never changed: it
// is shared by both pages.
func plainData(w home.Widget, d any, admin bool) any {
	if admin || d == nil {
		return d
	}
	switch v := d.(type) {
	case StatusData:
		v.Version = ""
		return v
	case NetData:
		v.Public = ""
		cards := make([]NetCard, 0, len(v.Cards))
		for _, c := range v.Cards {
			cards = append(cards, NetCard{Name: c.Name, Up: c.Up, Mbit: c.Mbit})
		}
		v.Cards = cards
		return v
	case ListData:
		if !w.Details {
			v.Items = nil
		} else {
			v.Items = slices.Clone(v.Items)
			for i := range v.Items {
				v.Items[i].Page = ""
			}
		}
		return v
	case BackupData:
		if !w.Details {
			v.Items = nil
		}
		return v
	case DriveData:
		if !w.Details {
			v.Items = nil
		}
		return v
	case MediaData:
		if !w.Details {
			v.Playing = nil
		} else {
			v.Playing = slices.Clone(v.Playing)
			for i := range v.Playing {
				v.Playing[i].Who = ""
			}
		}
		return v
	case home.Transfers:
		if !w.Details {
			v.Items = nil
		}
		return v
	}
	return d
}

func (s *Server) widgetData(ctx context.Context, w home.Widget) (any, error) {
	switch w.Kind {
	case "status":
		return s.statusData(ctx), nil
	case "storage":
		return s.spaceData()
	case "load":
		return s.loadData()
	case "network":
		return s.netData(w.Public)
	case "apps":
		return s.appsData(ctx)
	case "notices":
		return s.noticesData(), nil
	case "backups":
		return s.backupData(), nil
	case "drives":
		return s.drivesData(), nil
	case "clock":
		return home.Forecast(ctx, s.outside(), w.Lat, w.Lon)
	case "pihole":
		if s.Names == nil {
			return nil, errNo("Pi-hole isn't linked under Local names")
		}
		return s.Names.Today(ctx)
	case "media":
		l, err := home.NowPlaying(ctx, homeClient, w.Service, w.To, s.Home.Secret(w.ID))
		return MediaData{Count: len(l), Playing: l}, err
	case "downloads":
		return home.Downloading(ctx, homeClient, w.Service, w.To, w.User, s.Home.Secret(w.ID))
	}
	return nil, nil
}

// homeClient asks programs at home, at the address the administrator gave.
var homeClient = &http.Client{Timeout: 6 * time.Second, Transport: &http.Transport{DisableKeepAlives: true, Proxy: nil},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

type errNo string

func (e errNo) Error() string { return string(e) }

func (s *Server) statusData(ctx context.Context) StatusData {
	d := StatusData{Version: s.Version}
	if sys, err := s.Host.System(s.Version); err == nil {
		d.Since = sys.Booted
	}
	rank := map[notify.Level]int{notify.Note: 1, notify.Warning: 2, notify.Urgent: 3}
	if s.Notices != nil {
		worst := notify.Level("")
		for _, n := range s.Notices.View().Notices {
			if n.Lasts && n.Level != notify.Note {
				d.Count++
				if rank[n.Level] > rank[worst] {
					worst = n.Level
				}
			}
		}
		d.Level = string(worst)
	}
	if s.Docker != nil {
		if v, err := s.Docker.Look(ctx, ""); err == nil {
			for _, a := range v.Apps {
				d.Apps++
				if a.State == "running" {
					d.Running++
				}
			}
		}
	}
	var arr api.Array
	if s.api != nil && s.api.Do("GET", "/array", nil, &arr) == nil {
		d.Array = arr.State
		if arr.Work != nil && !arr.Work.Ended {
			d.Checking = arr.Work.Percent
		}
	}
	return d
}

func (s *Server) spaceData() (SpaceData, error) {
	d := SpaceData{Places: []Space{}}
	if s.api == nil {
		return d, errNo("the storage service doesn't answer")
	}
	var arr api.Array
	var pools []api.Pool
	errA, errP := s.api.Do("GET", "/array", nil, &arr), s.api.Do("GET", "/pools", nil, &pools)
	if errA != nil && errP != nil {
		return d, errNo("the storage service doesn't answer")
	}
	if errA == nil && len(arr.Slots) > 0 {
		a := Space{Name: "array", State: arr.State}
		for _, x := range arr.Slots {
			if !x.Parity {
				a.Bytes += x.Room
				a.Used += x.Used
			}
		}
		d.Places = append(d.Places, a)
	}
	for _, p := range pools {
		d.Places = append(d.Places, Space{Name: p.Name, Bytes: p.Bytes, Used: p.Used, State: p.State})
	}
	return d, nil
}

// latest is the newest value of a series of the last minutes.
func (s *Server) latest(k string, now time.Time) *float64 {
	if s.Graphs == nil || s.Graphs.Store == nil {
		return nil
	}
	l, ok := s.Graphs.Store.Get(k, 5*time.Minute, now, 5)
	if !ok {
		return nil
	}
	for i := len(l.Values) - 1; i >= 0; i-- {
		if l.Values[i] != nil {
			return l.Values[i]
		}
	}
	return nil
}

func (s *Server) loadData() (LoadData, error) {
	now := time.Now()
	d := LoadData{CPU: []*float64{}}
	if s.Graphs != nil && s.Graphs.Store != nil {
		if l, ok := s.Graphs.Store.Get("cpu.load", time.Hour, now, 60); ok {
			d.CPU = l.Values
		}
	}
	d.Percent, d.Temp = s.latest("cpu.load", now), s.latest("cpu.temp", now)
	sys, err := s.Host.System(s.Version)
	if err != nil {
		return d, err
	}
	d.Memory, d.Used = sys.Memory.Total, sys.Memory.Total-sys.Memory.Available
	return d, nil
}

func (s *Server) netData(public bool) (NetData, error) {
	now := time.Now()
	d := NetData{Cards: []NetCard{}}
	sys, err := s.Host.System(s.Version)
	if err != nil {
		return d, err
	}
	for _, n := range sys.Nets {
		if n.Name == "lo" || strings.HasPrefix(n.Name, "veth") || strings.HasPrefix(n.Name, "docker") || strings.HasPrefix(n.Name, "br-") || strings.HasPrefix(n.Name, "virbr") || strings.HasPrefix(n.Name, "vnet") {
			continue
		}
		if in := s.latest("net."+n.Name+".in", now); in != nil {
			d.In += *in
		}
		if out := s.latest("net."+n.Name+".out", now); out != nil {
			d.Out += *out
		}
		if n.Up && len(n.Addresses) > 0 {
			d.Cards = append(d.Cards, NetCard{Name: n.Name, Up: n.Up, Mbit: n.Mbit, Addresses: n.Addresses})
		}
	}
	if public && s.DDNS != nil {
		v := s.DDNS.View()
		d.Public = cmp.Or(v.IP4, v.IP6)
	}
	return d, nil
}

func (s *Server) appsData(ctx context.Context) (ListData, error) {
	d := ListData{}
	if s.Docker == nil {
		return d, nil
	}
	v, err := s.Docker.Look(ctx, "")
	if err != nil {
		return d, err
	}
	for _, a := range v.Apps {
		it := ListItem{Title: a.Name, Page: "/docker"}
		switch {
		case a.Fault != "":
			it.Says, it.Level = "doesn't start", string(notify.Urgent)
		case a.Start && a.State != "running" && a.State != "waiting":
			it.Says, it.Level = "stopped", string(notify.Warning)
		case a.Update:
			it.Says, it.Level = "update available", string(notify.Note)
		default:
			continue
		}
		d.Items = append(d.Items, it)
	}
	sortItems(d.Items)
	d.Count = len(d.Items)
	for _, it := range d.Items {
		d.Levels = append(d.Levels, it.Level)
	}
	return d, nil
}

func sortItems(l []ListItem) {
	rank := map[string]int{string(notify.Urgent): 0, string(notify.Warning): 1, string(notify.Note): 2}
	slices.SortStableFunc(l, func(a, b ListItem) int { return cmp.Compare(rank[a.Level], rank[b.Level]) })
}

func (s *Server) noticesData() ListData {
	d := ListData{}
	if s.Notices == nil {
		return d
	}
	for _, n := range s.Notices.View().Notices { // the newest first
		if n.Away {
			continue
		}
		d.Count++
		d.Levels = append(d.Levels, string(n.Level))
		if len(d.Items) < 5 {
			d.Items = append(d.Items, ListItem{Title: n.Title, Level: string(n.Level), Time: n.Time, Page: n.Page})
		}
	}
	return d
}

func (s *Server) backupData() BackupData {
	d := BackupData{}
	if s.Backups == nil {
		return d
	}
	for _, j := range s.Backups.View().Jobs {
		if !j.On {
			continue
		}
		d.Jobs++
		it := ListItem{Title: j.Name, Time: j.Kept.Good, Page: "/backups"}
		if j.Kept.Last != nil && j.Kept.Last.State == "failed" {
			d.Failed++
			it.Says, it.Level = "failed", string(notify.Warning)
		}
		d.Good = later(d.Good, j.Kept.Good)
		if !j.Next.IsZero() && (d.Next.IsZero() || j.Next.Before(d.Next)) {
			d.Next = j.Next
		}
		d.Items = append(d.Items, it)
	}
	sortItems(d.Items)
	return d
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

func (s *Server) drivesData() DriveData {
	d := DriveData{}
	if s.Graphs == nil {
		return d
	}
	h := &s.Graphs.drives
	h.mu.Lock()
	ids := make([]string, 0, len(h.latest))
	for id := range h.latest {
		ids = append(ids, id)
	}
	h.mu.Unlock()
	slices.Sort(ids)
	for _, id := range ids {
		v := s.driveHealth(id)
		it := ListItem{Title: id, Says: v.Verdict, Page: "/main"}
		switch v.Verdict {
		case "bad":
			d.Bad++
			it.Level = string(notify.Urgent)
		case "watch":
			d.Watch++
			it.Level = string(notify.Warning)
		default:
			d.Good++
		}
		d.Items = append(d.Items, it)
	}
	sortItems(d.Items)
	return d
}

func widgetRoutes() []Route {
	r := func(method, path, says string, right Right, in, out any, do func(*Server, http.ResponseWriter, *http.Request, access.Who) (any, error)) Route {
		return Route{rest.Route{Method: method, Path: path, Says: says, In: in, Out: out}, right, do}
	}
	return []Route{
		r("GET", "/home/widgets", "What the widgets of the home page show. With ?admin=1 those of the administrator's page, for administrators. The page for everybody gets only counts of troubles, no addresses, keys or names of people.", Open, nil, HomeWidgets{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			if q.URL.Query().Get("admin") == "1" {
				who, err := s.who(q)
				if err != nil {
					return nil, err
				}
				if who.Role != "admin" {
					return nil, rest.Fail(http.StatusForbidden, "forbidden", "only administrators see these")
				}
				return s.homeWidgets(q.Context(), true), nil
			}
			if err := s.visitor(q); err != nil {
				return nil, err
			}
			return s.homeWidgets(q.Context(), false), nil
		}),
		r("POST", "/home/widgets", "What widgets would show, before they're kept. It changes nothing. Programs that play or download are only asked as they were kept.", Right{Group: "settings", Change: true, Admin: true}, WidgetDraft{}, HomeWidgets{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x WidgetDraft
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			if len(x.Widgets) > 40 {
				return nil, rest.Invalid("at most 40 widgets")
			}
			return s.draftWidgets(q.Context(), x), nil
		}),
	}
}
