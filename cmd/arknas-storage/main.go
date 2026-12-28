//go:build linux

// Command arknas-storage is the storage daemon. It's the only program that talks to
// the array driver. Others ask it through a socket; see the package api.
package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"arrayinspect/internal/api"
	"arrayinspect/internal/array"
	"arrayinspect/internal/disk"
	"arrayinspect/internal/driver"
	"arrayinspect/internal/guest"
	"arrayinspect/internal/health"
	"arrayinspect/internal/lan"
	"arrayinspect/internal/match"
	"arrayinspect/internal/mnt"
	"arrayinspect/internal/mover"
	"arrayinspect/internal/parttable"
	"arrayinspect/internal/pool"
	"arrayinspect/internal/share"
	"arrayinspect/internal/stick"
	"arrayinspect/internal/trial"
	"arrayinspect/internal/unlock"
	"arrayinspect/internal/users"
	"arrayinspect/internal/zone"
)

func main() {
	log.SetFlags(0) // systemd adds the time
	config := flag.String("config", "/etc/arknas", "folder with the settings, kept on the boot stick")
	run := flag.String("run", "/run/arknas", "folder that is empty after every start")
	at := flag.String("mnt", "/mnt", "where the disks are mounted")
	socket := flag.String("socket", api.Socket, "where to listen")
	journal := flag.String("journal", "", "keep the journal in this file instead of on the boot stick (for tests)")
	save := flag.String("save", "arknas-system settings save", "command that saves the settings on the boot stick")
	every := flag.Duration("tick", 5*time.Second, "how often to look after the array")
	flag.Parse()
	if flag.Arg(0) == lastWord {
		lastResort(flag.Arg(1))
	}
	if err := serve(*config, *run, *at, *socket, *journal, strings.Fields(*save), *every); err != nil {
		log.Fatal("arknas-storage: ", err)
	}
}

// place opens the journal's place on the boot stick.
func place(file string) func() (array.Device, error) {
	var open *stick.Region
	return func() (array.Device, error) {
		if file != "" {
			f, err := os.OpenFile(file, os.O_RDWR|os.O_CREATE, 0o600)
			if err != nil {
				return nil, err
			}
			return f, f.Truncate(array.JournalSize)
		}
		disk, err := stick.Find(option("id"))
		if err != nil {
			return nil, err
		}
		r, err := stick.OpenRegion(disk, array.JournalPath, true)
		if err != nil {
			return nil, err
		}
		if r.Size() != array.JournalSize {
			r.Close()
			return nil, errors.New("the journal's place on the stick has the wrong size")
		}
		if open != nil {
			open.Close()
		}
		open = r
		return r, nil
	}
}

// option reads a value the boot menu passed to the kernel.
func option(name string) (v string) {
	b, _ := os.ReadFile("/proc/cmdline")
	for _, f := range strings.Fields(string(b)) {
		if x, ok := strings.CutPrefix(f, "arknas."+name+"="); ok {
			v = x
		}
	}
	return v
}

func serve(config, run, at, socket, file string, save []string, every time.Duration) error {
	if err := os.MkdirAll(run, 0o755); err != nil {
		return err
	}
	// Two daemons would each believe that only they talk to the driver.
	lock, err := os.OpenFile(filepath.Join(run, "storage.lock"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return errors.New("another storage daemon is running")
	}
	// Without this, Go closes the file as soon as nothing refers to it any more, and that
	// gives the lock away.
	defer lock.Close()
	if err := mnt.Shield(at, run); err != nil { // everything works without it, but one safeguard is missing
		log.Print("The folder for disks and pools isn't protected: ", err)
	}
	reopen := place(file)
	d, err := reopen()
	if err != nil {
		return err
	}
	j, err := array.OpenJournal(d)
	if err != nil {
		return err
	}
	y := &array.System{Config: config, Run: run, Mnt: at, Persist: func() error {
		out, err := exec.Command(save[0], save[1:]...).CombinedOutput()
		if err != nil {
			return errors.New(strings.TrimSpace(string(out)))
		}
		return nil
	}}
	e := array.NewEngine(array.NewGuard(y), j, y)
	// Whether an array is laid out, as of the last look. The shares need it to know where the
	// files of a folder without settings go.
	var laid atomic.Bool
	laid.Store(e.View().State != array.Empty)
	e.Reopen = reopen

	pools := pool.New(&pool.Linux{Run: filepath.Join(run, "pools"), Mnt: at, File: filepath.Join(config, "pools.toml"), Persist: y.Persist, Taken: func() (map[string]bool, error) {
		used, err := y.Used()
		if err != nil {
			return nil, err
		}
		v := e.View()
		for _, w := range v.Wipes {
			if w.Ended.IsZero() {
				used[y.DriveNamed(w.Serial)] = true
			}
		}
		if v.Swap != nil {
			used[y.DriveNamed(v.Swap.Serial)] = true
		}
		return used, nil
	}, FindDrive: func(q string) (*pool.Blank, error) { return newcomer(y, q) }})
	pools.Past = &pool.Past{File: filepath.Join(config, "pools-past.json"), Persist: y.Persist}
	y.Pooled = pools.Owner
	vaults := locked{e, y, pools}
	keys := unlock.New(&unlock.Linux{File: filepath.Join(config, "unlock.toml"), Run: filepath.Join(run, "private"), Persist: y.Persist}, vaults)
	keys.Lock = vaults.lock
	keys.Log = func(s string) { log.Print(s) }
	e.Learn, pools.Learn = keys.Learn, keys.Learn
	shares := &share.Manager{Dir: filepath.Join(config, "shares"), Persist: y.Persist, Storage: func() share.Storage {
		st := storage(at, pools)
		st.Laid = st.Array || laid.Load() // never waits for the array, which may be busy
		return st
	},
		Host: &share.Linux{At: filepath.Join(at, "user"), Run: filepath.Join(run, "shares.d")}}
	move := &mover.Manager{Routes: shares.Routes, Places: func() []mover.Place { return storage(at, pools).Places() }, File: filepath.Join(run, "mover.json")}
	shares.Moving = move.Moving
	people := &users.Manager{Dir: config, Persist: y.Persist, Apply: accounts}
	remote := &lan.Services{Run: filepath.Join(run, "lan"), Etc: "/etc"}
	mnt.OnLeave(func(dir string) func() { // the mover has files open there, and not only the shares
		c := containers(dir) // before the shares, which they may use
		a := move.Leave(dir)
		b := shares.Leave(dir)
		remote.Leave(dir) // other computers as well
		return func() { b(); a(); c() }
	})
	visitors := &guest.Linux{Mnt: at, Run: run, Used: func() (map[string]bool, error) { return owned(y, pools, e) }, Leave: func(dir string) func() {
		done := letgo([]string{dir})
		remote.Drop(filepath.Base(dir))
		return done
	}}
	guests := &guest.Manager{File: filepath.Join(config, "guests.toml"), Mnt: at, Host: visitors, Persist: y.Persist, Log: func(s string) { log.Print(s) }, Taken: func() (out []string) {
		for _, s := range shares.Settings() {
			out = append(out, s.Name)
		}
		return out
	}}
	if err := errors.Join(visitors.Setup(), guests.Load()); err != nil {
		log.Print("Other drives can't be used: ", err)
	}
	e.More = func(u *health.Use) {
		pools.Use(u)
		u.Other = append(u.Other, keys.Alerts()...)
	}

	var mu sync.Mutex
	path := filepath.Join(config, "storage.toml")
	settings, err := api.ReadSettings(path)
	if err != nil {
		log.Print("The settings can't be used, so the usual ones apply: ", err)
	}
	get := func() api.Settings { mu.Lock(); defer mu.Unlock(); return settings }

	pools.Limit = pool.Memory
	pools.SetCare(settings.Pools)
	shares.SetCare(settings.Shares)
	move.SetCare(settings.Mover)
	move.Load(time.Now())
	move.Busy = func() string { return busy(e.View(), get().Mover) }
	shares.Load()
	if err := people.Load(); err != nil {
		log.Print("The users can't be used: ", err)
	}
	seed, _ := os.ReadFile(filepath.Join(config, "machine-id"))
	want := func() lan.Want {
		return wanted(config, at, strings.TrimSpace(string(seed)), get(), storage(at, pools).Folders(), shares.Served(), guests, people)
	}
	offer := func() error { return remote.Apply(want()) }
	y.Drives = y.HealthOf(teller{}, settings.Disks.Health())

	s := &api.Server{Domain: realm{remote, config, want, y.Persist}, E: e, Health: y.Drives, Pools: pools, Guests: guests, Unlock: keys, Shares: shares, Mover: move, Shift: &share.Shifter{Shares: shares, Mover: move}, Users: people, Offer: offer, Unoffered: remote.Notes, Settings: get, Mnt: at, SetSettings: func(x api.Settings) error {
		mu.Lock()
		defer mu.Unlock()
		if err := api.WriteSettings(path, x); err != nil {
			return err
		}
		settings = x
		y.Drives.Set(x.Disks.Health())
		pools.SetCare(x.Pools)
		shares.SetCare(x.Shares)
		move.SetCare(x.Mover)
		return errors.Join(y.Save(), shares.Sync())
	}, Disks: func() ([]api.Disk, error) {
		cs, err := y.Spare()
		return described(cs), err
	}, Unready: func() []api.Disk { return described(y.Unready()) }, EraseOther: func(serial, confirm string) error {
		if err := y.EraseOther(serial, confirm); err != nil {
			return err
		}
		log.Printf("The boot stick of another system, %s, was erased on request", serial)
		return nil
	}, Reformat: y.Reformat}

	// Is this the first start since the computer was switched on?
	mark := filepath.Join(run, "storage-ran")
	_, err = os.Stat(mark)
	restarted := os.IsNotExist(err)
	if err := os.WriteFile(mark, nil, 0o644); err != nil {
		return err
	}
	aged := &aging{file: filepath.Join(config, "restored"), persist: y.Persist}
	s.Old = aged.text
	s.Refuse = func(command string) error {
		if trial.Now(config) == nil || trial.Allows(command) {
			return nil
		}
		if command == "domain" {
			return trial.Refuse("Joining or leaving a domain")
		}
		return trial.Refuse("Changing disks, pools or their encryption")
	}
	fresh := aged.text() == "" // a layout from a backup may be out of date, so a person has to start it
	if err := e.Boot(); err != nil {
		// It goes on: people have to be able to see what is wrong.
		log.Print("The array can't be used: ", err)
	} else if news, err := begin(e, restarted, get().Autostart && fresh); err != nil || news != "" {
		log.Print(news)
		if err != nil {
			log.Print(err)
		}
	}

	if err := pools.Boot(fresh); err != nil {
		log.Print(err)
	}
	guests.Boot(restarted)

	os.Remove(socket) // left over from a crash; the lock says that nobody uses it
	l, err := net.Listen("unix", socket)
	if err != nil {
		return err
	}
	if err := os.Chmod(socket, 0o600); err != nil {
		return err
	}
	web := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
	go web.Serve(l)
	log.Print("ready, the array is ", e.View().State)
	ready()
	// Not earlier: it starts a service that waits until this one is ready.
	if err := errors.Join(shares.Sync(), offer()); err != nil {
		log.Print(err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	go keys.CheckInAll(ctx)
	go func() { <-ctx.Done(); e.Leave() }() // a long check doesn't hold up the shutdown
	t := time.NewTicker(every)
	var last, sick, stuck, hid string
	for ctx.Err() == nil {
		did, err := e.Tick(get().Parity)
		if did != "" {
			log.Printf("by schedule: %s", did)
		}
		now := ""
		if err != nil {
			now = err.Error()
		}
		if now != last && now != "" { // say it once, not every few seconds
			log.Print(now)
		}
		last = now
		news, err := pools.Tick()
		for _, n := range news {
			log.Print(n)
		}
		now = ""
		if err != nil {
			now = err.Error()
		}
		if now != stuck && now != "" {
			log.Print(now)
		}
		stuck = now
		for _, n := range guests.Tick() {
			log.Print(n)
		}
		zone.Follow()
		if !aged.over(e, pools) {
			keys.Tick()
		}
		laid.Store(e.View().State != array.Empty)
		now = ""
		if err := errors.Join(shares.Sync(), offer()); err != nil {
			now = err.Error()
		}
		if now != hid && now != "" {
			log.Print(now)
		}
		hid = now
		move.Tick(time.Now())
		if err := errors.Join(e.Writes(get().Writes, y.Drives.Sleeping), e.Room(get().Expert.Stripes)); err != nil {
			log.Print(err)
		}
		queues.set(get().Expert)
		now = ""
		if err := e.Watch(); err != nil {
			now = err.Error()
		}
		if now != sick && now != "" {
			log.Print("the drives' health: ", now)
		}
		sick = now
		select {
		case <-ctx.Done():
		case <-t.C:
		}
	}
	move.Stop("the storage daemon was stopped")
	end, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	web.Shutdown(end) // lets watchers go
	web.Close()
	keys.Wait()
	s.Wait() // a change is never left in the middle
	if leaving() {
		// Closing things may itself wait for a failed pool. Then this comes first.
		late := time.AfterFunc(5*time.Minute, func() {
			if pool.Stuck() {
				insist()
			}
		})
		defer late.Stop()
		err := errors.Join(guests.End(), shares.End(), pools.Stop(), shut(e))
		if pool.Stuck() {
			err = errors.Join(err, insist())
		}
		return err
	}
	return nil // only the daemon is restarted, so the array keeps running
}

// lastWord is the argument with which this program is what insist starts.
const lastWord = "last-resort"

// insist makes sure that the computer really goes off or restarts. With a failed ZFS pool
// the kernel would wait for drives that are gone, and systemd with it, perhaps without end.
// Everything else was closed cleanly before. The rest of the system gets two minutes.
func insist() error {
	how := "o"
	if out, _ := exec.Command("systemctl", "list-jobs", "--no-legend", "--plain").Output(); strings.Contains(string(out), " reboot.target ") {
		how = "b"
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	// systemd lets a program live until the very end if its name begins like this.
	c := exec.Command(self)
	c.Args = []string{"@" + filepath.Base(self), lastWord, how}
	c.Dir, c.SysProcAttr = "/", &syscall.SysProcAttr{Setsid: true}
	if err := c.Start(); err != nil {
		return err
	}
	log.Print("a failed ZFS pool can't be closed. If it holds up the kernel, that is cut short in two minutes")
	// Otherwise it would be ended together with this service.
	return os.WriteFile("/sys/fs/cgroup/cgroup.procs", []byte(strconv.Itoa(c.Process.Pid)), 0)
}

func lastResort(how string) {
	signal.Ignore(syscall.SIGTERM, syscall.SIGHUP, syscall.SIGINT)
	f, err := os.OpenFile("/proc/sysrq-trigger", os.O_WRONLY, 0) // later it may be gone
	if err != nil {
		log.Fatal(err)
	}
	time.Sleep(2 * time.Minute)
	f.WriteString(how)
	time.Sleep(time.Hour) // switching off takes a moment
}

// accounts makes the system know the people who use shares.
func accounts(as []users.Account) error {
	s := users.System{Etc: "/etc"}
	taken, err := s.Taken()
	if err != nil {
		return err
	}
	return s.Write(users.Logins(as, taken))
}

// wanted is what the network services should offer now.
func wanted(config, at, seed string, c api.Settings, places map[string]string, ss []share.Share, guests *guest.Manager, people *users.Manager) lan.Want {
	more, where := guests.Served()
	ss = append(ss, more...)
	w := lan.Want{Care: lan.Care{SMB: c.SMB, NFS: c.NFS}, Seed: seed, At: filepath.Join(at, "user"), Where: where, Shares: ss, Users: people.Accounts(), Domain: lan.Of(config), Config: config}
	if !c.Alone {
		w.AddDirect(c.Direct, places)
	}
	w.Host, _ = os.Hostname()
	if taken, err := (users.System{Etc: "/etc"}).Taken(); err == nil {
		w.Users = users.Logins(w.Users, taken)
	}
	if f := filepath.Join(config, "smb-extra.conf"); len(ss) > 0 {
		if b, err := os.ReadFile(f); err == nil && len(b) > 0 {
			w.Extra, w.ExtraSum = f, fmt.Sprintf("%x", sha256.Sum256(b))[:16]
		}
	}
	return w
}

// busy says why no file should be moved now. Moving while a disk is rebuilt would take
// longer for both, and until then the array can't lose another disk.
func busy(v array.View, c mover.Care) string {
	if v.Status == nil || v.Work() == "" || !v.Status.Syncing() {
		return ""
	}
	if w := v.Work(); w != "parity check" || !c.DuringCheck {
		return "it waits for the end of the " + w
	}
	return ""
}

// storage is what shares can use: the array's mounted disks, and the open pools. It only
// asks the kernel, so it neither wakes a disk nor waits for a change that is running.
func storage(at string, pools *pool.Manager) (st share.Storage) {
	t := mnt.Table()
	for i := 1; i < driver.SlotQ; i++ {
		if d := filepath.Join(at, "disk"+strconv.Itoa(i)); t[d] != "" {
			st.Disks = append(st.Disks, share.Disk{Slot: i, Dir: d})
		}
	}
	st.Array = len(st.Disks) > 0
	for _, p := range pools.Folders() {
		x := share.Pool{Name: p.Name, Dir: p.Where}
		// The rest is for files that grow, and for the filesystem itself.
		var s syscall.Statfs_t
		if syscall.Statfs(p.Where, &s) == nil {
			x.MinFree = min(2e9, int64(s.Blocks)*s.Frsize/50)
		}
		st.Pools = append(st.Pools, x)
	}
	return st
}

// owned names the drives that belong to the array or to a pool, or that are being made a
// part of one. If that isn't certain, it's an error.
func owned(y *array.System, pools *pool.Manager, e *array.Engine) (map[string]bool, error) {
	used, err := y.Used()
	if err != nil {
		return nil, err
	}
	ds, err := disk.Scan("/sys")
	if err != nil {
		return nil, err
	}
	for _, d := range ds {
		p, err := pools.Owner(func(id string) bool { return match.Same(id, d) })
		if err != nil {
			return nil, err
		}
		if p != "" {
			used[d.Name] = true
		}
	}
	v := e.View()
	for _, w := range v.Wipes {
		used[y.DriveNamed(w.Serial)] = true
	}
	if v.Swap != nil {
		used[y.DriveNamed(v.Swap.Serial)] = true
	}
	return used, nil
}

// newcomer is a drive for a pool. The array's own rules say whether it may be used.
func newcomer(y *array.System, q string) (*pool.Blank, error) {
	c, err := y.Find(q)
	if err != nil {
		return nil, err
	}
	b := &pool.Blank{ID: c.ID, Serial: c.Serial, Name: c.Name, Holds: c.Holds, Refuse: c.Refuse}
	read := func(f string) int64 {
		x, _ := os.ReadFile("/sys/block/" + c.Name + "/queue/" + f)
		n, _ := strconv.ParseInt(strings.TrimSpace(string(x)), 10, 64)
		return n
	}
	l := parttable.PoolLayout(c.Bytes, read("logical_block_size"), read("rotational") == 0)
	if l == nil {
		b.Refuse = append(b.Refuse, "that drive is too small")
		return b, nil
	}
	b.Bytes = l.Bytes
	b.Prepare = func() (string, error) {
		m, err := y.Prepare(c, *l)
		return m.Device, err
	}
	return b, nil
}

// teller writes alerts to the system's log. Sending them to people comes with the
// management service.
type teller struct{}

func (teller) Raised(a health.Alert) error {
	log.Printf("%s: %s%s. %s", a.Level, about(a), a.Text, a.Do)
	return nil
}

func (teller) Over(a health.Alert) error {
	log.Printf("over: %s%s", about(a), a.Text)
	return nil
}

func about(a health.Alert) string {
	if a.Drive == "" {
		return ""
	}
	return a.Drive + ": "
}

// begin goes on where the last run ended. Large disks may take a minute to appear, so
// right after the computer was started it waits for those that are missing.
func begin(e *array.Engine, restarted, autostart bool) (string, error) {
	for i := 0; restarted && i < 12; i++ {
		v := e.View()
		if v.Status == nil {
			break
		}
		missing := false
		for n := range driver.Slots {
			_, inUse, _ := v.Slot(n)
			missing = missing || inUse && v.Status.Slot[n].MemberKB == 0
		}
		if !missing || v.State != array.Changed && v.State != array.Unassigned && v.State != array.Blocked {
			break
		}
		if i == 0 {
			log.Print("Not every disk is there yet. Waiting for up to a minute")
		}
		time.Sleep(5 * time.Second)
		if p, err := e.Plan(array.CmdRescan, array.Args{By: "startup"}); err != nil {
			return "", err
		} else if err := e.Confirm(p.Token); err != nil {
			return "", err
		}
	}
	return e.Recover(restarted, autostart)
}

// ready tells systemd that the array can be used.
func ready() {
	s := os.Getenv("NOTIFY_SOCKET")
	if s == "" {
		return
	}
	if s[0] == '@' {
		s = "\x00" + s[1:]
	}
	c, err := net.Dial("unixgram", s)
	if err != nil {
		log.Print(err)
		return
	}
	defer c.Close()
	c.Write([]byte("READY=1"))
}

// leaving reports whether the whole computer is being switched off or restarted.
func leaving() bool {
	out, _ := exec.Command("systemctl", "is-system-running").Output()
	return strings.TrimSpace(string(out)) == "stopping"
}

// shut stops the array cleanly. Everything that uses its files was stopped before.
func shut(e *array.Engine) error {
	var err error
	for range 10 {
		v := e.View()
		if !slices.Contains([]array.State{array.Started, array.Maintenance, array.Working, array.Paused}, v.State) {
			return nil
		}
		var p *array.Plan
		if p, err = e.Plan(array.CmdStop, array.Args{By: "shutdown"}); err == nil {
			err = e.Confirm(p.Token)
		}
		if err == nil {
			log.Print("the array was stopped cleanly")
			return nil
		}
		time.Sleep(3 * time.Second)
	}
	return err
}

// described are drives as the pages see them.
func described(cs []*array.Candidate) []api.Disk {
	out := []api.Disk{}
	for _, c := range cs {
		out = append(out, api.Disk{Serial: c.Serial, Model: c.Model, ID: c.ID, Device: c.Name, Bytes: c.Bytes, Holds: append([]string{}, c.Holds...), Refuse: c.Refuse, Other: c.Other, Reformat: c.Reformat, Formatting: c.Formatting})
	}
	return out
}
