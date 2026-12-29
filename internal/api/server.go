package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"arrayinspect/internal/array"
	"arrayinspect/internal/driver"
	"arrayinspect/internal/guard"
	"arrayinspect/internal/guest"
	"arrayinspect/internal/health"
	"arrayinspect/internal/lan"
	"arrayinspect/internal/mnt"
	"arrayinspect/internal/mover"
	"arrayinspect/internal/pool"
	"arrayinspect/internal/rest"
	"arrayinspect/internal/share"
	"arrayinspect/internal/unlock"
	"arrayinspect/internal/users"
)

// Server answers requests.
type Server struct {
	E *array.Engine
	// Disks lists the drives outside the array. It reads them, so sleeping ones wake up.
	Disks func() ([]Disk, error)
	// EraseOther erases the boot stick of another system, after the serial number was repeated.
	EraseOther func(serial, confirm string) error
	// Reformat formats a drive anew that Linux can't read, after the serial number was repeated.
	Reformat func(serial, confirm string) error
	// Unready lists the drives that Linux can't read, without reading others.
	Unready func() []Disk
	// Health watches the drives. It may be nil.
	Health *health.Monitor
	// Pools looks after the drives outside the array. It may be nil.
	Pools *pool.Manager
	// Settings and SetSettings are the daemon's own settings.
	Settings    func() Settings
	SetSettings func(Settings) error
	// Every is how often watchers get a new look, if anything changed.
	Every time.Duration

	mu   sync.Mutex
	ops  []*Operation
	last int
	wake chan bool // closed and renewed when an operation ends
	runs sync.WaitGroup
	full map[string]Alert // disks of the array that are nearly full, by ID
	// Unlock knows the ways to open encrypted storage. It may be nil.
	Unlock *unlock.Keeper
	// Shares may be nil.
	Shares *share.Manager
	// Mover may be nil.
	Mover *mover.Manager
	// Users may be nil.
	Users *users.Manager
	// Offer gives the network services what has changed, and Unoffered says what they can't
	// have. Both may be nil.
	Offer     func() error
	Shift     *share.Shifter // may be nil
	Unoffered func() []string
	// Old says that the layout of the array and pools comes from a backup, and wasn't used
	// since. Otherwise it's empty. It may be nil.
	Old func() string
	// Refuse says why a command isn't possible now, or that a domain can't be joined, because
	// the server is only being tried. It may be nil.
	Refuse func(command string) error
	// Guests are other drives, and shares of other computers. It may be nil.
	Guests *guest.Manager
	Domain Realm // may be nil
	// Mnt is the folder in which disks and pools are mounted.
	Mnt string
}

// Route is one request that the API answers.
type Route struct {
	rest.Route
	do func(*Server, http.ResponseWriter, *http.Request) (any, error)
}

func route(method, path, says string, in, out any, kind string, do func(*Server, http.ResponseWriter, *http.Request) (any, error)) Route {
	r := Route{rest.Route{Method: method, Path: path, Says: says, In: in, Out: out, Type: kind}, do}
	switch path {
	case "/array/plans/{token}":
		r.Code = http.StatusAccepted
	case "/array/operations/{id}":
		r.Query = []string{"wait"}
	case "/place":
		r.Query = []string{"path"}
	}
	return r
}

var (
	send    = rest.Send
	read    = rest.Read
	invalid = rest.Invalid
)

// Routes is the whole API. The description in OpenAPI format is made from it.
var Routes []Route

func init() { // not a literal, because the last one refers back to it
	Routes = []Route{
		route("GET", "/array", "The array, its disks, what it's doing, and what isn't in order. It never wakes a sleeping disk.", nil, Array{}, "", (*Server).array),
		route("GET", "/array/events", "The same, as one line of JSON each time something changes, until the connection is closed.", nil, Array{}, "application/x-ndjson", (*Server).events),
		route("POST", "/array/plans", "Says what a command would do. Nothing is changed.", Ask{}, Plan{}, "", (*Server).plan),
		route("POST", "/array/plans/{token}", "Carries out a plan. The answer comes at once, and names an operation to follow.", nil, Operation{}, "", (*Server).confirm),
		route("GET", "/array/operations", "The operations since the daemon was started, newest last.", nil, []Operation{}, "", (*Server).operations),
		route("GET", "/array/operations/{id}", "One operation. With ?wait=SECONDS the answer comes when it has ended, or after that time.", nil, Operation{}, "", (*Server).operation),
		route("GET", "/array/checks", "The history of parity checks, oldest first.", nil, []Check{}, "", (*Server).checks),
		route("GET", "/array/journal", "Every change and its steps, oldest first.", nil, []Event{}, "", (*Server).journal),
		route("GET", "/array/diagnostics", "A report for someone who helps. It has no file names, serial numbers or keys.", nil, nil, "text/plain; charset=utf-8", (*Server).diagnostics),
		route("GET", "/array/header/{slot}", "A backup of an encrypted disk's header. With it and the key, the disk can be opened, so keep it safe.", nil, nil, "application/octet-stream", (*Server).header),
		route("GET", "/disks", "Drives that aren't in the array, and what is on them. It reads them, so sleeping ones wake up.", nil, []Disk{}, "", (*Server).disks),
		route("GET", "/disks/unready", "Drives that Linux can't read as they're formatted, such as with sectors of 520 bytes, and those being formatted anew. No other drive is read or woken.", nil, []Disk{}, "", (*Server).unready),
		route("POST", "/disks/{serial}/reformat", "Formats a drive anew that Linux can't read, such as one with sectors of 520 bytes, to 512 or 4096 bytes. It takes hours, and everything on it is lost; \"erase\" has to repeat its serial number.", Erase{}, []Disk{}, "", (*Server).reformat),
		route("POST", "/disks/{serial}/erase", "Erases the boot stick of another system, such as an old Unraid stick, so that it can be used here. Only such a drive, when nothing uses it, and \"erase\" has to repeat its serial number.", Erase{}, []Disk{}, "", (*Server).eraseOther),
		route("GET", "/drives", "Every connected drive and its health, as last read. It never wakes a sleeping drive.", nil, []Drive{}, "", (*Server).drives),
		route("POST", "/drives/spin", "Puts drives to sleep or wakes them. The answer says which ones stay awake, and why.", Spin{}, Spun{}, "", (*Server).spin),
		route("GET", "/drives/{id}/readings", "Everything a drive said about itself the last time it was asked. It never wakes a sleeping drive.", nil, Readings{}, "", (*Server).readings),
		route("POST", "/drives/{id}/accept", "Takes the drive's present numbers of bad sectors and transfer errors as normal. Only new ones raise an alert then.", nil, []Drive{}, "", (*Server).accept),
		route("GET", "/pools", "The pools, and drives that look like a part of one. Plans for them are made like those for the array, with commands such as \"pool open\".", nil, []Pool{}, "", (*Server).pools),
		route("GET", "/pools/journal", "What was done with each pool, and what happened to it, oldest first. The last 100 of each pool are kept.", nil, []pool.Event{}, "", (*Server).poolJournal),
		route("GET", "/shares", "Every share: those with settings, and every folder on a pool or disk.", nil, Shares{}, "", (*Server).shares),
		route("PUT", "/shares/{name}", "Changes a share's settings, or makes a new share. Files that are there already stay where they are.", share.Share{}, Shares{}, "", (*Server).setShare),
		route("PUT", "/shares", "Changes the settings of several shares that are there already: all of them, or none if one can't be changed.", Several{}, Shares{}, "", (*Server).setShares),
		route("PUT", "/shares/access/{user}", "Says what one user may do in some shares: no, read or write. Either all of it counts or nothing.", Allowed{}, Shares{}, "", (*Server).allow),
		route("GET", "/shares/{name}/empty", "Whether a share has nothing in it. This may wake a disk.", nil, Hollow{}, "", (*Server).hollow),
		route("POST", "/shares/{name}/rename", "Gives a share another name, with all its files.", NewName{}, Shares{}, "", (*Server).renameShare),
		route("DELETE", "/shares/{name}", "Removes an empty share. It never deletes a file.", nil, Shares{}, "", (*Server).removeShare),
		route("POST", "/shares/sizes", "Counts how much room shares take up, one after the other. It wakes sleeping disks. The sizes come with the list of shares.", Measuring{}, Shares{}, "", (*Server).measure),
		route("POST", "/shares/sizes/stop", "Ends calculating the sizes.", nil, Shares{}, "", (*Server).endMeasure),
		route("POST", "/shares/import", "Reads the share settings of an Unraid system, and says what becomes of them. Only with \"take\" are they saved. Shares that have settings already keep those.", Takeover{}, share.Offer{}, "", (*Server).importShares),
		route("GET", "/users", "Everybody who may use shares over the network, or the server's pages.", nil, People{}, "", (*Server).users),
		route("PUT", "/users", "Sets how many characters a password for the pages has at least. Shorter ones stay good until they're changed.", PeopleRules{}, People{}, "", (*Server).setPeopleRules),
		route("PUT", "/users/{name}", "Makes a user, or changes one. What isn't given stays as it was. There's always one administrator left.", Person{}, People{}, "", (*Server).setUser),
		route("DELETE", "/users/{name}", "Removes a user, also from the settings of all shares. Their files stay.", nil, People{}, "", (*Server).removeUser),
		route("POST", "/users/import", "Reads the users of an Unraid system. Only with \"take\" are they saved. Their numbers and passwords stay the same.", Takeover{}, users.Offer{}, "", (*Server).importUsers),
		route("GET", "/upkeep", "What the storage service does regularly by itself: moving files, parity checks, scrubs, freeing space of SSDs, and tests of drives. With the next and the last time.", nil, []Planned{}, "", (*Server).upkeep),
		route("GET", "/mover/runs", "The last runs of the mover since the computer was started, the newest first, each with the first names of what was moved.", nil, []mover.Run{}, "", (*Server).moverRuns),
		route("GET", "/mover", "What the mover does now, and what it did last time. It moves files between a share's two places.", nil, Mover{}, "", (*Server).mover),
		route("POST", "/mover/start", "Starts the mover now, for some shares or for all that have a direction.", Moving{}, Mover{}, "", (*Server).startMover),
		route("GET", "/shift", "Files that go between disks of the array: what is being done, and the latest plan.", nil, Shifting{}, "", (*Server).shifting),
		route("POST", "/shift/plan", "Looks at what would have to be moved. Nothing is changed. The plan is ready when nothing is being done any more.", share.Shift{}, Shifting{}, "", (*Server).planShift),
		route("DELETE", "/shift/plan", "Forgets the plan.", nil, Shifting{}, "", (*Server).forgetShift),
		route("POST", "/shift/start", "Carries out the plan. A file is removed only when its copy is safe. Files that are in use stay.", ShiftStart{}, Shifting{}, "", (*Server).startShift),
		route("POST", "/mover/stop", "Stops the mover. The file that is being copied stays where it is.", nil, Mover{}, "", (*Server).stopMover),
		route("GET", "/place", "Whether programs may use a folder, named with ?path=. It isn't ready while its pool or disk isn't there, or has failed.", nil, Place{}, "", (*Server).place),
		route("GET", "/pools/header/{drive}", "A backup of the header of an encrypted drive of a pool, named by its serial number. With it and the key, the drive can be opened, so keep it safe.", nil, nil, "application/octet-stream", (*Server).poolHeader),
		route("GET", "/unlock", "Encrypted storage that waits for a key, and the ways to open it without the passphrase.", nil, Unlocking{}, "", (*Server).ways),
		route("POST", "/unlock", "Opens what is waiting, with the passphrase, or else with the ways that have been set up.", Opening{}, Unlocking{}, "", (*Server).open),
		route("POST", "/unlock/try", "Says which encrypted storage a passphrase opens. Nothing is opened or changed. Only for the server itself.", Opening{}, Tried{}, "", (*Server).tryKey),
		route("POST", "/unlock/ways", "Sets up another way to open storage. It writes a small file to the USB stick, if there is one, and changes nothing else on it.", NewWay{}, Unlocking{}, "", (*Server).addWay),
		route("POST", "/unlock/helper", "Asks another device that runs Tang for the fingerprint of its key. Nothing is saved. Compare it with what that device shows, and give it when setting up a way.", AskHelper{}, HelperSeen{}, "", (*Server).askHelper),
		route("PUT", "/unlock/ways/{name}/lock", "Sets after how many minutes without an answer from TangE the server restarts, so that the storage is locked. 0 is never, which is also the start.", WayLock{}, Unlocking{}, "", (*Server).lockWay),
		route("DELETE", "/unlock/ways/{name}", "Ends a way to open storage.", nil, Unlocking{}, "", (*Server).removeWay),
		route("GET", "/unlock/sticks", "USB sticks that are plugged in, and whether they can hold a key.", nil, []unlock.Stick{}, "", (*Server).sticks),
		route("GET", "/array/settings", "How the array starts, when parity checks run, and how the drives are looked after.", nil, Settings{}, "", (*Server).settings),
		route("PUT", "/array/settings", "Changes these settings.", Settings{}, Settings{}, "", (*Server).setSettings),
		route("GET", "/openapi.json", "This description.", nil, nil, "application/json", (*Server).openapi),
	}
	Routes = append(append(Routes, guestRoutes()...), domainRoutes()...)
}

// Handler makes the routes into a web server.
func (s *Server) Handler() http.Handler {
	if s.Every == 0 {
		s.Every = 2 * time.Second
	}
	s.wake = make(chan bool)
	m := http.NewServeMux()
	for _, r := range Routes {
		m.HandleFunc(r.Method+" "+Base+r.Path, func(w http.ResponseWriter, q *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			q.Body = http.MaxBytesReader(w, q.Body, 1<<20)
			out, err := r.do(s, w, q)
			if err != nil {
				fail(w, err)
			} else if out != nil {
				send(w, http.StatusOK, out)
			}
		})
	}
	m.HandleFunc("/", func(w http.ResponseWriter, q *http.Request) {
		fail(w, rest.With(http.StatusNotFound, "unknown", fmt.Errorf("there is no %s %s", q.Method, q.URL.Path)))
	})
	return m
}

// Wait returns when every operation has ended.
func (s *Server) Wait() { s.runs.Wait() }

func fail(w http.ResponseWriter, err error) {
	p := rest.With(http.StatusInternalServerError, "failed", err)
	var no *array.Refused
	var not *pool.Refused
	var nor *unlock.Refused
	var nay *share.Refused
	var still *mover.Refused
	var nope *users.Refusal
	var away *guest.Refused
	switch {
	case errors.As(err, &p):
	case errors.As(err, &no) || errors.As(err, &not) || errors.As(err, &nor) || errors.As(err, &nay) || errors.As(err, &still) || errors.As(err, &nope) || errors.As(err, &away) || errors.Is(err, guard.ErrLeft):
		p.Status, p.Code = http.StatusConflict, "refused"
	case errors.Is(err, array.ErrBusy) || errors.Is(err, pool.ErrBusy):
		p.Status, p.Code = http.StatusConflict, "busy"
	case errors.Is(err, array.ErrToken) || errors.Is(err, pool.ErrToken):
		p.Status, p.Code = http.StatusNotFound, "unknown"
	case errors.Is(err, array.ErrExpired) || errors.Is(err, pool.ErrExpired):
		p.Status, p.Code = http.StatusGone, "expired"
	case errors.Is(err, array.ErrMoved) || errors.Is(err, pool.ErrMoved):
		p.Status, p.Code = http.StatusConflict, "changed"
	}
	rest.Refuse(w, p)
}

func name(i int) string { return array.SlotName(i) }

func names(is []int) []string {
	out := []string{}
	for _, i := range is {
		out = append(out, name(i))
	}
	return out
}

func portion(done, total uint64) int {
	if total == 0 {
		return 0
	}
	return int(min(done, total) * 100 / total)
}

// Look puts together everything about the array.
func (s *Server) Look() Array {
	v := s.E.View()
	a := Array{State: string(v.State), Busy: v.Busy, Cut: s.E.Finding(), Slots: []Slot{}, Jobs: []Work{}, Notices: []Notice{}, Commands: []string{}, Alerts: s.news()}
	if s.Settings != nil {
		a.Schedule = s.Settings().Parity
	}
	if v.Busy {
		a.Cut = ""
	}
	if v.Err != nil {
		a.Error = v.Err.Error()
	}
	for _, c := range array.Possible(v.State) {
		if v.State == array.Empty && !v.Laid && (c == array.CmdStart || c == array.CmdStartMaintenance) {
			continue // there is nothing to start: it would only be refused
		}
		a.Commands = append(a.Commands, string(c))
	}
	if v.Adrift != nil {
		a.Stick = v.Adrift.String()
	}
	for _, f := range v.Faults {
		n := Notice{Disk: f.ID, Text: f.Text}
		if f.ID != "" || f.Slot > 0 {
			n.Slot = name(f.Slot)
		}
		a.Notices = append(a.Notices, n)
	}
	if o := s.old(); o != "" {
		a.Notices = append(a.Notices, Notice{Text: o + ". Nothing starts by itself until you have started it once. If a disk was replaced, added or removed since then, set the array up anew instead"})
	}
	if d := v.Status; d != nil {
		a.Slots = s.slots(v)
		if w := v.Work(); w != "" {
			a.Work = &Work{What: w, Done: d.ResyncPosKB << 10, Total: d.ResyncSizeKB << 10, Percent: portion(d.ResyncPosKB, d.ResyncSizeKB), Paused: !d.Syncing(), Errors: d.SyncErrors}
		}
	}
	job := func(what, disk string, began bool, done, total uint64, ended bool, why string) {
		if began {
			a.Jobs = append(a.Jobs, Work{What: what, Disk: disk, Done: done << 10, Total: total << 10, Percent: portion(done, total), Ended: ended, Problem: why})
		}
	}
	for _, w := range v.Wipes {
		what := "erasing"
		if w.Check {
			what = "checking that it's empty"
		}
		job(what, w.ID, true, w.PosKB, w.Layout.KB(), !w.Ended.IsZero(), w.Why)
	}
	if r := v.Removing; r != nil {
		job("emptying "+name(r.Slot)+" before it leaves the array", r.ID, true, r.PosKB, r.SizeKB, r.Done, r.Why)
	}
	if w := v.Swap; w != nil {
		job("copying parity to the new disk", w.NewID, true, w.PosKB, w.SizeKB, w.Done, w.Why)
	}
	if r := v.Recrypt; r != nil {
		d := v.Status.Slot[r.Slot]
		job(r.String(), d.ID, true, d.SizeKB*uint64(r.Percent)/100, d.SizeKB, false, r.Why)
	}
	if r := v.Recovery; r != nil {
		o := &Recovery{Text: r.Text, Safe: names(r.Safe), FromParity: names(r.FromParity), Doubtful: names(r.Doubtful), Options: []Option{}}
		for _, x := range r.Options {
			o.Options = append(o.Options, Option{string(x.Command), x.Args, x.Text, x.Best})
		}
		a.Recovery = o
	}
	a.Alerts = append(a.Alerts, s.fullness(a.Slots)...)
	if cs, unclean, err := s.E.Checks(); err == nil {
		a.Unclean = !unclean.IsZero()
		if len(cs) > 0 {
			c := check(cs[len(cs)-1])
			a.LastRun = &c
		}
	}
	return a
}

func (s *Server) slots(v array.View) []Slot {
	out := []Slot{}
	files := map[int]array.DiskInfo{}
	if ds, err := s.E.Disks(); err == nil {
		for _, d := range ds {
			files[d.Slot] = d
		}
	}
	for i, d := range v.Status.Slot {
		configured, inUse, upToDate := v.Slot(i)
		if !configured && d.MemberKB == 0 {
			continue
		}
		x := Slot{Name: name(i), Parity: i == driver.SlotP || i == driver.SlotQ, Disk: d.ID, Device: d.MemberName, Bytes: d.SizeKB << 10, Reads: d.Reads, Writes: d.Writes, Errors: d.NumErrors}
		if d.MemberID != d.ID {
			x.Found = d.MemberID
		}
		running := v.Status.State == driver.Started
		switch {
		case !configured:
			x.Condition, x.Disk, x.Found, x.Bytes = "new", d.MemberID, "", d.MemberKB<<10
		case !inUse:
			x.Condition = "out of use"
		case !upToDate:
			x.Condition = "being rebuilt"
		case d.MemberKB == 0 && !running:
			x.Condition = "missing"
		case x.Found != "":
			x.Condition = "wrong"
		default:
			x.Condition = "ok"
		}
		if f, ok := files[i]; ok {
			x.Filesystem, x.Mounted, x.Encrypted, x.FromParity, x.Detail = f.FS, f.Where, f.Vault, f.Emulated, f.Detail
			x.Locked = f.Vault && f.Kind == array.Encrypted
			x.Room, x.Used = room(f.Where)
		}
		out = append(out, x)
	}
	return out
}

// room asks the kernel, which knows it without reading the disk.
func room(dir string) (all, used uint64) {
	var st syscall.Statfs_t
	if dir == "" || syscall.Statfs(dir, &st) != nil {
		return 0, 0
	}
	b := uint64(st.Bsize)
	all, used = uint64(st.Blocks)*b, uint64(st.Blocks-st.Bfree)*b
	if st.Type == 0x2fc12fc1 { // ZFS counts each dataset alone, and the free space for all of them
		t := mnt.Table()
		for at, from := range t {
			var x syscall.Statfs_t
			if strings.HasPrefix(from, t[dir]+"/") && !strings.Contains(from, "@") && syscall.Statfs(mnt.Plain(at), &x) == nil {
				n := uint64(x.Blocks-x.Bfree) * uint64(x.Bsize)
				all, used = all+n, used+n
			}
		}
	}
	return all, used
}

func (s *Server) array(http.ResponseWriter, *http.Request) (any, error) { return s.Look(), nil }

func (s *Server) events(w http.ResponseWriter, q *http.Request) (any, error) {
	w.Header().Set("Content-Type", "application/x-ndjson")
	t := time.NewTicker(s.Every)
	defer t.Stop()
	var last []byte
	for {
		b, err := json.Marshal(s.Look())
		if err != nil {
			return nil, err
		}
		if !bytes.Equal(b, last) {
			if _, err := w.Write(append(b, '\n')); err != nil {
				return nil, nil
			}
			http.NewResponseController(w).Flush()
			last = b
		}
		select {
		case <-q.Context().Done():
			return nil, nil
		case <-t.C:
		}
	}
}

func (s *Server) old() string {
	if s.Old == nil {
		return ""
	}
	return s.Old()
}

func (s *Server) plan(_ http.ResponseWriter, q *http.Request) (out any, err error) {
	var a Ask
	if err := read(q, &a); err != nil {
		return nil, err
	}
	if !slices.Contains(array.Commands(), array.Command(a.Command)) && !slices.Contains(pool.Commands(), pool.Command(a.Command)) {
		return nil, invalid("there is no command %q", a.Command)
	}
	if err := s.refused(a.Command); err != nil {
		return nil, err
	}
	if a.Key != "" && len(a.KeyFile) != 0 || a.NewKey != "" && len(a.NewKeyFile) != 0 {
		return nil, invalid("give a key or a key file, not both")
	}
	none := func(x []string) []string { return append([]string{}, x...) }
	if o := s.old(); o != "" && slices.Contains([]string{"array start", "array start --maintenance", "pool open", "unlock"}, a.Command) {
		defer func() {
			if p, ok := out.(Plan); ok {
				p.Risks = append([]string{o + ". If a disk was replaced, added or removed since then, files can be lost"}, p.Risks...)
				out = p
			}
		}()
	}
	if forPool(a.Command) {
		p, err := s.planPool(a)
		if err != nil {
			return nil, err
		}
		return Plan{p.Token, string(p.Command), none(p.Steps), none(p.Erases), none(p.Risks), int(p.Estimate.Seconds()), p.Expires}, nil
	}
	if a.Pool != "" || a.Degraded || a.Force || a.Profile != "" || a.Old != "" || len(a.Drives)+len(a.Lost) > 0 {
		return nil, invalid("there are choices in it that are only for commands about pools")
	}
	x := a.Args
	x.By = "" // only the daemon itself may say that it was the schedule
	x.Key, x.NewKey = append(array.Secret(a.Key), a.KeyFile...), append(array.Secret(a.NewKey), a.NewKeyFile...)
	p, err := s.E.Plan(array.Command(a.Command), x)
	if err != nil {
		return nil, err
	}
	return Plan{p.Token, string(p.Command), none(p.Steps), none(p.Erases), none(p.Risks), int(p.Estimate.Seconds()), p.Expires}, nil
}

func (s *Server) refused(command string) error {
	if s.Refuse != nil {
		if err := s.Refuse(command); err != nil {
			return rest.With(http.StatusConflict, "refused", err)
		}
	}
	return nil
}

const keptOps = 50

func (s *Server) confirm(w http.ResponseWriter, q *http.Request) (any, error) {
	token := q.PathValue("token")
	c, do, err := "", s.E.Confirm, error(nil)
	if s.Pools != nil && strings.HasPrefix(token, "pool-") {
		x, e := s.Pools.Planned(token)
		c, do, err = string(x), s.Pools.Confirm, e
	} else {
		x, e := s.E.Planned(token)
		c, err = string(x), e
	}
	if err == nil {
		err = s.refused(c) // the trial may have begun since it was planned
	}
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.last++
	o := &Operation{ID: strconv.Itoa(s.last), Command: c, Began: time.Now().UTC(), State: "running"}
	s.ops = append(s.ops, o)
	if n := len(s.ops); n > keptOps {
		s.ops = slices.Clone(s.ops[n-keptOps:])
	}
	first := *o
	s.mu.Unlock()
	s.runs.Add(1)
	go func() {
		defer s.runs.Done()
		// It doesn't depend on the connection: closing a page stops nothing.
		err := do(token)
		s.follow()
		s.mu.Lock()
		defer s.mu.Unlock()
		o.State, o.Ended = "done", time.Now().UTC()
		if err != nil {
			o.State, o.Error = "failed", err.Error()
		}
		close(s.wake)
		s.wake = make(chan bool)
	}()
	send(w, http.StatusAccepted, first)
	return nil, nil
}

func (s *Server) operations(http.ResponseWriter, *http.Request) (any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Operation{}
	for _, o := range s.ops {
		out = append(out, *o)
	}
	return out, nil
}

func (s *Server) operation(_ http.ResponseWriter, q *http.Request) (any, error) {
	wait := 0
	if t := q.URL.Query().Get("wait"); t != "" {
		n, err := strconv.Atoi(t)
		if err != nil || n < 0 || n > 600 {
			return nil, invalid("wait is a number of seconds up to 600")
		}
		wait = n
	}
	ctx, stop := context.WithTimeout(q.Context(), time.Duration(wait)*time.Second)
	defer stop()
	for {
		s.mu.Lock()
		i := slices.IndexFunc(s.ops, func(o *Operation) bool { return o.ID == q.PathValue("id") })
		if i < 0 {
			s.mu.Unlock()
			return nil, rest.With(http.StatusNotFound, "unknown", errors.New("there is no such operation since the daemon was started. The journal has the older ones"))
		}
		o, wake := *s.ops[i], s.wake
		s.mu.Unlock()
		if o.State != "running" || ctx.Err() != nil {
			return o, nil
		}
		select {
		case <-ctx.Done():
		case <-wake:
		}
	}
}

func check(c array.Check) Check {
	return Check{c.Began, c.Ended, c.By, c.Correct, portion(c.PosKB, c.SizeKB), c.Errors, c.Places, string(c.Outcome), c.Advice}
}

func (s *Server) checks(http.ResponseWriter, *http.Request) (any, error) {
	cs, _, err := s.E.Checks()
	out := []Check{}
	for _, c := range cs {
		out = append(out, check(c))
	}
	return out, err
}

func (s *Server) journal(http.ResponseWriter, *http.Request) (any, error) {
	out := []Event{}
	for _, r := range s.E.History() {
		out = append(out, Event{r.Time, r.Op, string(r.Kind), string(r.Command), r.Step, r.Text})
	}
	return out, nil
}

func (s *Server) diagnostics(w http.ResponseWriter, _ *http.Request) (any, error) {
	b, err := s.E.Diagnostics()
	if err != nil {
		return nil, err
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Write(b)
	return nil, nil
}

func (s *Server) header(w http.ResponseWriter, q *http.Request) (any, error) {
	i, err := array.ParseSlot(q.PathValue("slot"))
	if err != nil {
		return nil, invalid("%v", err)
	}
	b, err := s.E.Header(i)
	if err != nil {
		return nil, err
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Write(b)
	return nil, nil
}

func (s *Server) disks(http.ResponseWriter, *http.Request) (any, error) {
	if s.Disks == nil {
		return []Disk{}, nil
	}
	return s.Disks()
}

// Erase confirms that everything on a drive is lost.
type Erase struct {
	Erase string `json:"erase"` // its serial number once more
}

func (s *Server) eraseOther(w http.ResponseWriter, q *http.Request) (any, error) {
	if s.EraseOther == nil {
		return nil, invalid("drives can't be erased here")
	}
	var x Erase
	if err := read(q, &x); err != nil {
		return nil, err
	}
	if s.Refuse != nil {
		if err := s.Refuse("erase"); err != nil {
			return nil, err
		}
	}
	if err := s.EraseOther(q.PathValue("serial"), x.Erase); err != nil {
		return nil, invalid("%s", err.Error())
	}
	return s.disks(w, q)
}

func (s *Server) unready(http.ResponseWriter, *http.Request) (any, error) {
	if s.Unready == nil {
		return []Disk{}, nil
	}
	return s.Unready(), nil
}

func (s *Server) reformat(w http.ResponseWriter, q *http.Request) (any, error) {
	if s.Reformat == nil {
		return nil, invalid("drives can't be formatted here")
	}
	var x Erase
	if err := read(q, &x); err != nil {
		return nil, err
	}
	if s.Refuse != nil {
		if err := s.Refuse("erase"); err != nil {
			return nil, err
		}
	}
	if err := s.Reformat(q.PathValue("serial"), x.Erase); err != nil {
		return nil, invalid("%s", err.Error())
	}
	return s.unready(w, q)
}

func (s *Server) settings(http.ResponseWriter, *http.Request) (any, error) { return s.Settings(), nil }

func (s *Server) setSettings(_ http.ResponseWriter, q *http.Request) (any, error) {
	x := s.Settings()
	// Lists are replaced as a whole. They're also shared with the present settings, so
	// they mustn't be written into.
	old := x.Disks
	x.Disks.SleepOf, x.Disks.Groups, x.Disks.Hot, x.Disks.HotOf = nil, nil, nil, nil
	x.Disks.FullOf, x.Disks.Quiet, x.Disks.Also, x.Disks.Ask = nil, nil, nil, nil
	direct := x.Direct
	x.Direct = nil
	shares := x.Shares
	x.Shares.Include, x.Shares.Exclude, x.Shares.Empty = nil, nil, nil
	if err := read(q, &x); err != nil {
		return nil, err
	}
	if x.Disks.SleepOf == nil {
		x.Disks.SleepOf = old.SleepOf
	}
	if x.Disks.Groups == nil {
		x.Disks.Groups = old.Groups
	}
	if x.Disks.Hot == nil {
		x.Disks.Hot = old.Hot
	}
	if x.Disks.HotOf == nil {
		x.Disks.HotOf = old.HotOf
	}
	if x.Disks.FullOf == nil {
		x.Disks.FullOf = old.FullOf
	}
	if x.Disks.Quiet == nil {
		x.Disks.Quiet = old.Quiet
	}
	if x.Disks.Also == nil {
		x.Disks.Also = old.Also
	}
	if x.Disks.Ask == nil {
		x.Disks.Ask = old.Ask
	}
	if x.Direct == nil {
		x.Direct = direct
	}
	if x.Shares.Include == nil {
		x.Shares.Include = shares.Include
	}
	if x.Shares.Exclude == nil {
		x.Shares.Exclude = shares.Exclude
	}
	if x.Shares.Empty == nil {
		x.Shares.Empty = append([]string{}, shares.Empty...)
	}
	var was, will []string
	for _, d := range direct {
		was = append(append(was, d.Write...), d.Read...)
	}
	for _, d := range x.Direct {
		will = append(append(will, d.Write...), d.Read...)
	}
	if err := s.strangers(was, will); err != nil {
		return nil, err
	}
	if err := errors.Join(x.Parity.Valid(), x.Disks.Valid(), x.Pools.Valid(), x.Shares.Valid(), x.Mover.Valid(), x.SMB.Valid(), x.NFS.Valid(), lan.ValidDirect(x.Direct), filesystem(x.Filesystem), array.ValidWrites(x.Writes), x.Expert.Valid()); err != nil {
		return nil, invalid("%v", err)
	}
	err := s.SetSettings(x)
	s.offer()
	return x, err
}
