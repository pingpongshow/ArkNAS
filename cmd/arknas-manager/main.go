//go:build linux

// Command arknas-manager is the service behind the server's pages. See internal/manage.
package main

import (
	"arrayinspect/internal/ddns"
	"arrayinspect/internal/extra"
	"arrayinspect/internal/gear"
	"arrayinspect/internal/history"
	"arrayinspect/internal/plugin"
	"arrayinspect/internal/public"
	"arrayinspect/internal/python"
	"arrayinspect/internal/tune"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"arrayinspect/internal/access"
	"arrayinspect/internal/api"
	"arrayinspect/internal/appsave"
	"arrayinspect/internal/appstore"
	"arrayinspect/internal/backup"
	"arrayinspect/internal/bays"
	"arrayinspect/internal/bootopt"
	"arrayinspect/internal/bundle"
	"arrayinspect/internal/cooling"
	"arrayinspect/internal/docker"
	"arrayinspect/internal/files"
	"arrayinspect/internal/firewall"
	"arrayinspect/internal/home"
	"arrayinspect/internal/idle"
	"arrayinspect/internal/journal"
	"arrayinspect/internal/manage"
	"arrayinspect/internal/mnt"
	"arrayinspect/internal/names"
	"arrayinspect/internal/network"
	"arrayinspect/internal/notify"
	"arrayinspect/internal/outgoing"
	"arrayinspect/internal/programs"
	"arrayinspect/internal/script"
	"arrayinspect/internal/settings"
	"arrayinspect/internal/sshd"
	"arrayinspect/internal/stick"
	"arrayinspect/internal/sysdir"
	"arrayinspect/internal/tailnet"
	"arrayinspect/internal/task"
	"arrayinspect/internal/terminal"
	"arrayinspect/internal/theme"
	"arrayinspect/internal/trial"
	"arrayinspect/internal/update"
	"arrayinspect/internal/ups"
	"arrayinspect/internal/users"
	"arrayinspect/internal/vm"
	"arrayinspect/internal/vpn"
	"arrayinspect/internal/zfs"
	"arrayinspect/internal/zone"
)

func main() {
	log.SetFlags(0)
	if len(os.Args) == 2 && os.Args[1] == "end-machines" { // systemd, before it ends libvirt
		new(vm.Linux).Leases()
		if err := vm.EndService("/etc/arknas/vms", &vm.Libvirt{Socket: "/run/libvirt/libvirt-sock"}, &vm.Linux{}, func(s string) { log.Print(s) }); err != nil {
			log.Fatal(err)
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "firewall-off" { // until the next change, for somebody who is locked out
		if err := errors.Join(firewall.Off(), network.Open()); err != nil {
			log.Fatal(err)
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "network-files" { // early in startup
		if err := network.Write("/etc/arknas/network.toml", "/run/systemd/network", "/run/arknas-wifi"); err != nil {
			log.Fatal(err)
		}
		return
	}
	if len(os.Args) == 3 && os.Args[1] == "docker-layer" { // the service of Docker, before it starts and after it ended
		if err := docker.LayerService(os.Args[2] == "on"); err != nil {
			log.Fatal(err)
		}
		return
	}
	if len(os.Args) == 3 && os.Args[1] == "wifi" { // the service of a wireless card
		if err := network.Connect(os.Args[2], "/run/arknas-wifi"); err != nil {
			log.Fatal(err)
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "fans" { // a service of its own
		if err := fans(); err != nil {
			log.Fatal(err)
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "fans-free" { // whenever that one has ended
		s, _ := cooling.Load(fansFile)
		if err := (&cooling.Keeper{Sys: "/sys", Before: fansBefore}).Free(s.Rules); err != nil {
			log.Fatal(err)
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "ssh" { // early in startup
		m := door("/etc/arknas")
		m.Host = sshd.Linux{Conf: sshConf, Busy: true}
		err := m.Load()
		if _, e := m.Start("/run/arknas/setup/authorized_keys"); err != nil || e != nil {
			log.Fatal(errors.Join(err, e))
		}
		return
	}
	if len(os.Args) > 1 { // a word it doesn't know, or one without what belongs to it, never starts the service
		log.Print(words)
		os.Exit(2)
	}
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

const words = `arknas-manager is the service behind the server's pages. The system starts it by itself.
For the command line, use "arknas".

To start it again: systemctl restart arknas-manager

  firewall-off       Switch the firewall off until the next change, if you're locked out

Used by the system: docker-layer on|off, end-machines, fans, fans-free, network-files, ssh, wifi CARD`

// alone makes sure that this is the only one. A second one would take the socket away from the
// first, and remove it when it ends. The lock lasts until the file is closed or the program ends.
func alone(file string) (*os.File, error) {
	l, err := os.OpenFile(file, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(l.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		l.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, errors.New("the management service is running already. To start it again: systemctl restart arknas-manager")
		}
		return nil, err
	}
	return l, nil
}

// ownWork says whether a network card cuts and joins packets itself. Not every card can do
// all of it, so it's a mistake only if none of this works.
func ownWork(card string, own bool) error {
	how, did := "off", false
	if own {
		how = "on"
	}
	var last []byte
	for _, what := range []string{"tso", "gso", "gro"} {
		out, err := exec.Command("ethtool", "-K", card, what, how).CombinedOutput()
		if err == nil {
			did = true
		} else {
			last = out
		}
	}
	if !did {
		return fmt.Errorf("%s can't be changed: %s", card, strings.TrimSpace(string(last)))
	}
	return nil
}

// place says why a folder on a share can't be used now, or "".
func place(path string) string {
	var at api.Place
	if err := api.Dial(api.Socket).Do("GET", "/place?path="+url.QueryEscape(path), nil, &at); err != nil {
		return err.Error()
	} else if !at.Ready {
		return at.Why
	}
	return ""
}

const (
	fansFile   = "/etc/arknas/fans.toml"
	fansBefore = "/run/arknas/fans"
)

// fans sets how fast they turn, until systemd ends it.
func fans() error {
	s, err := cooling.Load(fansFile)
	if err != nil {
		return err
	}
	if err := cooling.Begin(s); err != nil {
		log.Print(err)
	}
	c := api.Dial(api.Socket)
	c.HTTP.Timeout = 5 * time.Second
	var ds []api.Drive
	var asked, got time.Time
	k := &cooling.Keeper{Sys: "/sys", Before: fansBefore, Log: func(s string) { log.Print(s) }, Drives: func() (float64, bool, error) {
		if time.Since(asked) > 20*time.Second {
			asked = time.Now()
			var x []api.Drive
			if c.Do("GET", "/drives", nil, &x) == nil {
				ds, got = x, time.Now()
			}
		}
		if time.Since(got) > 2*time.Minute { // the storage service may just be starting again
			return 0, false, errors.New("the storage service doesn't answer")
		}
		return manage.Warmest(ds)
	}}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	tell("READY=1")
	return k.Run(ctx.Done(), s.Rules, 5*time.Second, func() { tell("WATCHDOG=1") })
}

const sshConf = "/run/arknas/ssh/sshd.conf"

// door is the server's command line for other computers.
func door(config string) *sshd.Manager {
	return &sshd.Manager{File: filepath.Join(config, "ssh.toml"), Dir: filepath.Join(config, "ssh"), Host: sshd.Linux{Conf: sshConf}, Persist: persist, Log: func(s string) { log.Print(s) }}
}

func persist() error { return saveSettings() }

// persistSoon is for changes that come in bursts, such as containers and notices: the
// watcher saves a few together, within 2 minutes.
func persistSoon() error { return saveSettings("--soon") }

func saveSettings(how ...string) error {
	out, err := exec.Command("arknas-system", append([]string{"settings", "save"}, how...)...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("the settings can't be saved on the boot stick: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

func version() string {
	b, _ := os.ReadFile("/usr/lib/os-release")
	for _, l := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(l, "VERSION_ID="); ok {
			return strings.Trim(v, `"`)
		}
	}
	return "unknown"
}

func run() error {
	const config, mem = "/etc/arknas", "/run/arknas/manager"
	if err := os.MkdirAll(mem, 0o755); err != nil {
		return err
	}
	// Before anything else, so that a second one changes nothing.
	lock, err := alone(filepath.Join(mem, "lock"))
	if err != nil {
		return err
	}
	defer lock.Close() // also keeps Go from closing it earlier
	private := filepath.Join(mem, "private")
	if err := os.MkdirAll(private, 0o700); err != nil {
		return err
	}
	// People are read anew for each request, because the storage daemon changes them.
	people := func() (*users.Manager, error) {
		m := &users.Manager{Dir: config}
		return m, m.Load()
	}
	keeper := &access.Keeper{File: filepath.Join(config, "access.toml"), Run: private, People: people, Persist: persist, Idle: 12 * time.Hour}
	book := &manage.Book{File: filepath.Join(config, "manage.toml"), Persist: persist, Secure: "/run/arknas/setup/https.txt"}
	set, err := book.Load()
	if err != nil {
		log.Print(err)
	}
	keeper.Idle = time.Duration(set.Idle) * time.Minute
	if err := keeper.Load(); err != nil {
		log.Print(err)
	}
	var mu sync.Mutex
	host := &manage.Linux{Config: config, Persist: persist}
	store := manage.Certificate{Dir: filepath.Join(config, "tls"), Persist: persist}
	cert := func() (manage.Pair, error) {
		mu.Lock()
		defer mu.Unlock()
		return store.Get(host.Name(), time.Now())
	}
	setup := &manage.Setup{Failed: "/run/arknas/settings-failed", People: people, Show: func(new bool) {
		p, _ := cert()
		x, _ := book.Load()
		finger := ""
		if new && x.Secure {
			finger = p.Fingerprint()
		}
		manage.Screen(new, x.Screen(), finger)
	}}
	s := &manage.Server{Keeper: keeper, Setup: setup, Host: host, Storage: api.Socket, Version: version(), Cert: cert, Book: book, Config: config, Private: private, Persist: persist, Own: func(p manage.Pair) error {
		mu.Lock()
		defer mu.Unlock()
		return store.SetOwn(p, time.Now())
	}}
	start, _ := os.ReadFile("/proc/sys/kernel/random/boot_id")
	s.Way = &manage.WayIn{Cmdline: "/proc/cmdline", Run: private, Show: func(t string) { manage.Issue("arknas-way-in", t) }, At: func() string { x, _ := book.Load(); return x.Screen() }}
	if err := s.Way.Begin(time.Now()); err != nil {
		log.Print(err)
	}
	s.Start, s.Safe = strings.TrimSpace(string(start)), manage.Safe{File: filepath.Join(config, "safe-start"), Run: "/run/arknas/safe", Persist: persist, Cmdline: "/proc/cmdline"}
	if s.IsSafe, err = s.Safe.Begin(s.Start); err != nil {
		log.Printf("safe mode: %v", err)
	}
	if err := host.Apply(manage.Machine{}, set); err != nil {
		log.Print(err)
	}

	tasks := &task.Runner{File: filepath.Join(private, "tasks")}
	boxes := &docker.Manager{Probe: docker.Probe, Safe: s.IsSafe, Dir: filepath.Join(config, "docker"), Run: filepath.Join(private, "docker"), Persist: persistSoon, Engine: docker.Dial(docker.Socket), Tasks: tasks,
		Host: &docker.Linux{Storage: patient(), Run: "/run/arknas/docker"}, Log: func(s string) { log.Print(s) }}
	boxes.Pool = boxes.Host.(*docker.Linux).Pool
	system := &sysdir.Finder{Storage: patient(), Ready: place, Docker: func() string { return boxes.Settings().Pool }}
	s.System = &manage.SystemFolder{File: filepath.Join(config, "system.toml"), Persist: persist, Place: system, Said: journal.SystemPlace, Docker: system.Docker}
	if err := s.System.Load(); err != nil {
		log.Print(err)
	}
	system.Chosen = s.System.Chosen
	boxes.Shipped = appstore.Picture
	boxes.Home = func() (out []string) {
		for _, a := range (&names.Avahi{}).Addresses() {
			if a.Is4() {
				out = append(out, a.String())
			}
		}
		return out
	}
	boxes.NoCard = func() bool { return len((&extra.Linux{}).Cards()) == 0 }
	boxes.Load()
	tasks.Handle("docker app", func(ctx context.Context, t task.Task, step task.Step) error {
		var j docker.Job
		if err := json.Unmarshal(t.Args, &j); err != nil {
			return err
		}
		return boxes.Make(ctx, j, step)
	})
	tasks.Handle("docker stack", func(ctx context.Context, t task.Task, step task.Step) error {
		var j docker.StackJob
		if err := json.Unmarshal(t.Args, &j); err != nil {
			return err
		}
		return boxes.MakeStack(ctx, j, step)
	})
	tasks.Handle("docker check", func(ctx context.Context, _ task.Task, step task.Step) error { return boxes.Check(ctx, step) })
	tasks.Handle("unraid docker", func(ctx context.Context, t task.Task, step task.Step) error {
		var x manage.TakeOver
		if err := json.Unmarshal(t.Args, &x); err != nil {
			return err
		}
		return s.Bring(ctx, x, t.By, step)
	})
	tasks.Handle("docker renew", func(ctx context.Context, _ task.Task, step task.Step) error { return s.Renew(ctx, step) })
	tasks.Handle(manage.SaveApps, s.SaveTask)
	tasks.Handle(manage.SetupTask, s.SetupWork)
	tasks.Handle(manage.BringApps, s.SaveTask)
	s.Saves = &appsave.Manager{File: filepath.Join(config, "appsave.toml"), Persist: persist, Boxes: boxes, Tar: appsave.GNU{}, Files: appsave.Tree{}, Log: func(s string) { log.Print(s) }, Told: s.Saved,
		Server: func() (string, []byte, error) { n, b, _, _, err := s.Steady(); return n, b, err }, AppFiles: func() string { return boxes.Settings().Data }}
	if err := s.Saves.Load(); err != nil {
		log.Print(err)
	}
	for _, k := range manage.TrialTasks {
		tasks.Handle(k, s.TrialTask(k))
	}
	virt := &vm.Libvirt{Socket: "/run/libvirt/libvirt-sock"}
	machines := &vm.Manager{Safe: s.IsSafe, Dir: filepath.Join(config, "vms"), Run: filepath.Join(private, "vms"), Persist: persist, Engine: virt, Files: vm.Disks{}, Host: &vm.Linux{Storage: patient(), Libvirt: virt}, Store: &vm.Linux{}, Depot: vm.DriverDepot, Log: func(s string) { log.Print(s) }}
	machines.Load()
	nets := &network.Manager{File: filepath.Join(config, "network.toml"), Files: "/run/systemd/network", Air: "/run/arknas-wifi", Run: private, Persist: persist, Host: network.Linux{}, Time: 2 * time.Minute}
	nets.Load()
	notices := &notify.Manager{File: filepath.Join(config, "notify.toml"), Run: filepath.Join(private, "notices"), Stick: filepath.Join(config, "notices.json"), Persist: persistSoon, Server: host.Name, Log: func(s string) { log.Print(s) }, Retired: manage.Retired}
	if err := notices.Load(); err != nil {
		log.Print(err)
	}
	store2 := patient()
	store2.HTTP.Timeout = 10 * time.Second
	own := &script.Manager{Safe: s.IsSafe, Dir: filepath.Join(config, "scripts"), Run: "/var/lib/arknas-scripts", Persist: persist, Host: script.Systemd{}, Say: func(s string) { log.Print(s) }, Open: func() bool { return open(store2) }}
	if err := own.Load(); err != nil {
		log.Print(err)
	}
	s.Scripts = own
	s.Python = &python.Manager{File: filepath.Join(config, "python.toml"), Persist: persist, Host: python.Linux{System: system.Folder}, Scripts: own.List, Log: func(s string) { log.Print(s) }}
	if err := s.Python.Load(); err != nil {
		log.Print(err)
	}
	own.Libs, own.Closing = s.Python, s.Python.Leave
	battery := &ups.Manager{File: filepath.Join(config, "ups.toml"), History: filepath.Join(config, "ups-history.json"), Persist: persist, Log: func(s string) { log.Print(s) }, Host: ups.Linux{Run: "/run/arknas/ups", Power: func(why string) error {
		notices.Once(notify.Fact{Key: "ups " + time.Now().Format(time.RFC3339), Level: notify.Urgent, Title: "The server is being switched off, because the power has failed", Text: strings.ToUpper(why[:1]) + why[1:] + ".", Do: "Switch it on again when the power is back", Page: "/settings/ups"})
		notices.Send(context.Background())
		return host.Power("poweroff")
	}}}
	if err := battery.Load(); err != nil {
		log.Print(err)
	}
	s.UPS = battery
	tunnel := &vpn.Manager{File: filepath.Join(config, "vpn.toml"), Host: vpn.Linux{Run: private}, Persist: persist, Log: func(s string) { log.Print(s) }}
	if err := tunnel.Load(); err != nil {
		log.Print(err)
	}
	s.VPN = tunnel
	tails := &tailnet.Manager{File: filepath.Join(config, "tailscale.toml"), Host: &tailnet.Linux{Dir: filepath.Join(config, "tailscale"), Run: "/run/arknas/tailscale", Sock: "/run/arknas/tailscale/tailscaled.sock", Ready: place, Loaded: func() bool { return s.Tail != nil && s.Tail.Loaded() }}, Persist: persist, Log: func(s string) { log.Print(s) }}
	if err := tails.Load(); err != nil {
		log.Print(err)
	}
	s.Tailnet = tails
	s.TailBoxes = &tailnet.Boxes{Host: &tailnet.BoxLinux{Dir: filepath.Join(config, "tailscale-containers"), Run: "/run/arknas/tailscale-containers", Loaded: func() bool { return s.Tail != nil && s.Tail.Loaded() }},
		Server: func() string { return tails.Settings().Server }, Persist: persist, Log: func(s string) { log.Print(s) },
		Wanted: func() (out []tailnet.Wish, all []string, err error) {
			ctx, done := context.WithTimeout(context.Background(), 10*time.Second)
			defer done()
			ts, all, err := boxes.Tails(ctx)
			for _, t := range ts {
				out = append(out, tailnet.Wish(t))
			}
			return out, all, err
		}}
	looks := &theme.Book{File: filepath.Join(config, "themes.toml"), Built: theme.Built, Persist: persist}
	notices.Language = func() string { return looks.Of("").Common.Language }
	if err := looks.Load(); err != nil {
		log.Print(err)
	}
	s.Themes = looks
	page := &home.Book{File: filepath.Join(config, "home.toml"), Keys: filepath.Join(config, "home-keys.toml"), Persist: persist}
	if err := page.Load(); err != nil {
		log.Print(err)
	}
	s.Home = page
	s.Update = &update.Manager{Book: filepath.Join(config, "updates.json"), Persist: persist, Settings: func() ([]byte, error) { return settings.Pack(config) }, Client: &http.Client{Timeout: 3 * time.Hour}, Releases: update.Usual, LogAt: update.UsualLog, From: func() string { x, _ := book.Load(); return cmp.Or(x.Updates, update.Usual) },
		Trust: func() (t bundle.Trust, err error) {
			b, err := os.ReadFile("/usr/share/arknas/trust.json")
			if err == nil {
				err = json.Unmarshal(b, &t)
			}
			return t, err
		},
		Run: func(ctx context.Context, in io.Reader, args ...string) ([]byte, error) {
			var out, bad bytes.Buffer
			c := exec.CommandContext(ctx, "arknas-system", args...)
			c.Stdin, c.Stdout, c.Stderr = in, &out, &bad
			// Asked to end, it first unmounts what it has mounted of the stick.
			c.Cancel = func() error { return c.Process.Signal(syscall.SIGTERM) }
			c.WaitDelay = 30 * time.Second
			err := c.Run()
			return out.Bytes(), update.Said(bad.Bytes(), err)
		}}
	s.Update.Works = s.TidyUpdates
	unit := "arknas-fans.service"
	s.Update.Every = func() time.Duration { return notices.Every("system") }
	boxes.Every = func() time.Duration { return notices.Every("containers") }
	s.Cooler = &manage.Cooler{File: fansFile, Sys: "/sys", Persist: persist, Running: func() bool { return exec.Command("systemctl", "is-active", "--quiet", unit).Run() == nil }, Service: func(on bool) error {
		what := "stop"
		if on {
			what = "restart"
		}
		if out, err := exec.Command("systemctl", what, unit).CombinedOutput(); err != nil {
			return fmt.Errorf("the service for fans can't be changed: %s", strings.TrimSpace(string(out)))
		}
		return nil
	}}
	if err := s.Cooler.Begin(); err != nil {
		log.Print(err)
	}
	tasks.Handle(manage.FindSensors, s.FindTask)
	if s.Cooler.Unsearched() { // once on each motherboard, when the server has settled
		time.AfterFunc(2*time.Minute, func() {
			if _, err := s.Tasks.Add(manage.FindSensors, "sensors", "ArkNAS", nil); err != nil {
				log.Print(err)
			}
		})
	}
	s.Bays = &bays.Manager{File: filepath.Join(config, "bays.toml"), Persist: persist, Sys: "/sys", Dev: "/dev", Read: bays.Read}
	s.Tune = &tune.Manager{File: filepath.Join(config, "tune.toml"), Persist: persist, Proc: "/proc/sys", Before: "/run/arknas/tune.json", Cards: idle.Wired, Card: ownWork}
	if err := s.Tune.Load(); err != nil {
		log.Print(err)
	}
	s.Idle = &idle.Manager{File: filepath.Join(config, "idle.toml"), Persist: persist, Host: idle.Linux{}, Busy: s.Working, Log: func(s string) { log.Print(s) }}
	if err := s.Idle.Load(); err != nil {
		log.Print(err)
	}
	local := &names.Manager{File: filepath.Join(config, "names.toml"), Link: filepath.Join(config, "pihole.toml"), Secret: boxes.Value,
		Apps: func() []docker.Seen { v, _ := boxes.Look(context.Background(), "127.0.0.1"); return v.Apps },
		Host: &names.Avahi{Log: func(s string) { log.Print(s) }}, Persist: persist, Server: host.Name, Log: func(s string) { log.Print(s) },
		Lookup: func(h string) ([]netip.Addr, error) {
			ctx, done := context.WithTimeout(context.Background(), 2*time.Second)
			defer done()
			return net.DefaultResolver.LookupNetIP(ctx, "ip", h+".") // the dot: without the search domains
		}}
	if err := local.Load(); err != nil {
		log.Print(err)
	}
	s.Names = local
	s.Graphs = &manage.Graphs{File: filepath.Join(config, "history.toml"), Persist: persist, Store: &history.Store{}}
	s.Graphs.Store.Dir = s.HistoryPlace
	if err := s.Graphs.Load(); err != nil {
		log.Print(err)
	}
	s.DDNS = &ddns.Manager{File: filepath.Join(config, "ddns.toml"), Persist: persist, Log: func(s string) { log.Print(s) }}
	if err := s.DDNS.Load(); err != nil {
		log.Print(err)
	}
	certDNS := &public.Records{Token: func(p string) (string, bool) { _, t, ok := s.DDNS.Credentials(p); return t, ok }}
	s.Public = &public.Manager{File: filepath.Join(config, "public.toml"), Dir: filepath.Join(config, "public"), Persist: persist, Log: func(s string) { log.Print(s) }, DNS: certDNS.Set, Local: s.LocalNames}
	if err := s.Public.Load(); err != nil {
		log.Print(err)
	}
	records := &journal.Manager{File: filepath.Join(config, "log.toml"), Mark: filepath.Join(private, "log.mark"), Place: s.SystemDir, Server: host.Name, Persist: persist, Log: func(s string) { log.Print(s) }, Follow: journal.Journal, Taken: manage.Taken, Runs: journal.InSystem(s.Start, s.SystemDir)}
	if err := records.Load(); err != nil {
		log.Print(err)
	}
	s.Journal = records
	s.ZFS = &zfs.Manager{File: filepath.Join(config, "snapshots.toml"), Root: "/mnt", Persist: persist, Log: func(s string) { log.Print(s) }, Run: zfs.Tool, Now: time.Now,
		Uses: s.FolderUses, Files: mnt.Open, Mounted: mnt.Where, Keyed: zfs.Keyed, Pools: zfs.Loaded, Temp: "/run/arknas/zfs",
		Trial: func() bool { return trial.Now(config) != nil }}
	tasks.Handle(manage.FolderSet, s.FolderTask)
	for _, k := range manage.VMKinds {
		tasks.Handle(k, s.VMTask)
	}
	s.Backups = &backup.Manager{File: filepath.Join(config, "backup.toml"), State: filepath.Join(config, "backup-history.json"), Secrets: filepath.Join(config, "backup"), Temp: filepath.Join(private, "backup"), Persist: persist, Log: func(s string) { log.Print(s) }, Told: s.BackedUp,
		Host: &manage.BackupHost{S: s, Place: place, ZFS: zfs.Tool}}
	if err := s.Backups.Load(); err != nil {
		log.Print(err)
	}
	if err := s.ZFS.Load(); err != nil {
		log.Print(err)
	}
	s.Outgoing = &outgoing.Manager{File: filepath.Join(config, "proxy.toml"), Env: "/run/arknas/proxy.env", Persist: persist}
	if err := s.Outgoing.Load(); err != nil {
		log.Print(err)
	}
	// Whatever has no way of its own uses this one: updates, the list of apps and messages.
	http.DefaultTransport.(*http.Transport).Proxy = s.Outgoing.Proxy
	s.Boot = &bootopt.Manager{File: filepath.Join(config, "boot.toml"), Sys: "/sys", Cmdline: "/proc/cmdline", Persist: persist, Run: func(ctx context.Context, args ...string) ([]byte, error) {
		var out, bad bytes.Buffer
		c := exec.CommandContext(ctx, "arknas-system", args...)
		c.Stdout, c.Stderr = &out, &bad
		err := c.Run()
		return out.Bytes(), update.Said(bad.Bytes(), err)
	}}
	s.Starter = &manage.Starter{Log: func(s string) { log.Print(s) }, Call: manage.Streamed(func(ctx context.Context, out, bad io.Writer, args ...string) error {
		c := exec.CommandContext(ctx, "arknas-system", args...)
		c.Stdout, c.Stderr = out, bad
		return c.Run()
	})}
	if err := s.Boot.Load(); err != nil {
		log.Print(err)
	}
	s.Programs = &programs.Viewer{Proc: "/proc", Cores: runtime.NumCPU(), Boxes: func() map[string]string { return s.Docker.Boxes() }} // Docker comes later
	s.Past = &programs.Past{Proc: "/proc", Sys: "/sys", Keep: 15 * time.Minute}
	s.Files = &files.Manager{Root: "/mnt", Shares: "user", Log: func(s string) { log.Print(s) }}
	s.CertFor = func(name string, all []string) (manage.Pair, error) {
		mu.Lock()
		defer mu.Unlock()
		return store.For(name, all, time.Now())
	}
	shell := door(config)
	if err := shell.Load(); err != nil {
		log.Print(err)
	}
	shell.Taken = func(p int) string {
		x, _ := book.Load()
		switch h := page.Settings(); {
		case p == x.HTTPS || p == x.HTTP:
			return "the server's pages"
		case h.On && p == h.Port:
			return "the home page"
		}
		return manage.Taken(p)
	}
	s.SSH, s.Shell = shell, terminal.Shell
	nets.Ports = func() network.Ports {
		x, _ := book.Load()
		return network.Ports{Pages: []int{x.HTTPS, x.HTTP}, SSH: shell.Port()}
	}
	nets.Also = func() (out []network.Place) {
		if tunnel.View().On {
			out = append(out, network.Place{ID: "vpn", Device: "wg*"})
		}
		if tails.On() {
			out = append(out, network.Place{ID: "tailscale", Device: "tailscale0"})
		}
		return out
	}
	nets.Paused = firewall.Linux{}.Paused
	s.Lines.Grace = terminal.Grace
	go s.Lines.Watch()
	wall := &firewall.Manager{Tailscale: func() (bool, firewall.Tail) {
		x := tails.Settings()
		return tails.On(), firewall.Tail{Port: x.Port, Relay: x.Relay, Closed: x.Closed}
	}, Home: func() int {
		if x := page.Settings(); x.On {
			return x.Port
		}
		return 0
	}, SSH: shell.Port, Logs: records.Port, Screens: machines.Screens, File: filepath.Join(config, "firewall.toml"), Host: firewall.Linux{}, Persist: persist, Log: func(s string) { log.Print(s) }, VPN: func() int {
		if v := tunnel.View(); v.On {
			return v.Port
		}
		return 0
	}}
	if err := wall.Load(); err != nil {
		log.Print(err)
	}
	s.Firewall = wall
	s.Stick, machines.Free = stick.Plugged, s.Free
	s.Docker, s.Tasks, s.VMs, s.Network, s.Notices, s.More = boxes, tasks, machines, nets, notices, more
	booted := time.Now()
	if x, err := host.System(""); err == nil {
		booted = x.Booted
	}

	s.Runs = manage.RunBook{File: filepath.Join(config, "runs.json")}
	s.Runs.Begin(s.Start, booted)
	mark := manage.Mark{File: filepath.Join(config, "running"), Persist: persist}
	if first, cut, err := mark.Begin(s.Start); err != nil {
		log.Print(err)
	} else if first {
		lost := ""
		if cut {
			lost = s.Lost()
		}
		if cut { // an ordinary start is only in the log
			notices.Once(manage.Started(booted, cut, lost))
		} else {
			log.Print("the server has started")
		}
	}

	os.Remove(manage.Socket) // left over from a crash; the lock says that nobody uses it
	l, err := net.Listen("unix", manage.Socket)
	if err != nil {
		return err
	}
	// The web part has a group of its own, and nobody else is in it.
	g, err := user.LookupGroup("arknas-web")
	if err != nil {
		return err
	}
	gid, err := strconv.Atoi(g.Gid)
	if err != nil {
		return err
	}
	if err := errors.Join(os.Chown(manage.Socket, 0, gid), os.Chmod(manage.Socket, 0o660)); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	s.SDR = &gear.SDR{Flag: filepath.Join(config, "sdr-tv"), Conf: "/run/modprobe.d/arknas-sdr.conf", Sys: "/sys"}
	if err := s.SDR.Start(); err != nil {
		log.Print("TV drivers for RTL2832 sticks: ", err)
	}
	s.Extra = &extra.Manager{Name: extra.Nvidia, What: "the driver for graphics cards", Safe: s.IsSafe, File: filepath.Join(config, "extra.toml"), Persist: persist, Run: "/run/arknas/extra", Trust: s.Update.Trust, From: extra.From(s.Update.From), Client: &http.Client{Timeout: time.Hour}, Log: func(s string) { log.Print(s) },
		Host: &extra.Linux{Run: "/run/arknas/extra", System: system.Folder}, Away: &extra.Away{Flag: filepath.Join(config, "nouveau-off"), Conf: "/run/modprobe.d/arknas-nouveau.conf", Sys: "/sys"}}
	if err := s.Extra.Load(); err != nil {
		log.Print(err)
	}
	boxes.Loaded = s.Extra.Loaded
	boxes.Driver = s.Extra.Coming // containers with a card wait for it at the start
	// Tailscale may be the only way to the server, so it's there in safe mode too.
	s.Tail = &extra.Manager{Name: extra.Tailscale, What: "the package with Tailscale", File: filepath.Join(config, "extra-tailscale.toml"), Persist: persist, Run: "/run/arknas/extra", Trust: s.Update.Trust, From: extra.From(s.Update.From), Client: &http.Client{Timeout: time.Hour}, Log: func(s string) { log.Print(s) },
		Host: &extra.Stick{Run: "/run/arknas/extra", Lock: "/run/arknas/settings.lock", Before: tails.Host.Stop}}
	if err := s.Tail.Load(); err != nil {
		log.Print(err)
	}
	// Programs for graphics of Intel and AMD. Nothing needs them to run, so they wait for the storage.
	tools := func(name, what string) *extra.Manager {
		m := &extra.Manager{Name: name, What: what, Safe: s.IsSafe, File: filepath.Join(config, "extra-"+name+".toml"), Persist: persist, Run: "/run/arknas/extra", Trust: s.Update.Trust, From: extra.From(s.Update.From), Client: &http.Client{Timeout: time.Hour}, Log: func(s string) { log.Print(s) },
			Host: &extra.Tools{Linux: extra.Linux{Run: "/run/arknas/extra", System: system.Folder}}}
		if err := m.Load(); err != nil {
			log.Print(err)
		}
		return m
	}
	s.Intel, s.AMD = tools(extra.Intel, "the programs for Intel's graphics"), tools(extra.AMD, "the programs for AMD's graphics")
	s.Update.Done = func() {
		for range 60 { // it may still be ending its work
			if v, err := s.Update.View(ctx); err == nil && v.Busy == "" {
				if v.Next && v.Other != nil {
					s.Extra.Prepare(ctx, v.Other.Kernel)
				}
				return
			}
			time.Sleep(time.Second)
		}
	}
	smi := &extra.Smi{Top: extra.Top("/run/arknas/extra"), Used: s.Extra.Loaded}
	manage.MoreCards(smi.Cards)
	s.Cards = &manage.Cards{Smi: smi, File: filepath.Join(config, "graphics.json")}
	handler := s.Handler()
	s.Plugins = &plugin.Manager{Safe: s.IsSafe, Dir: filepath.Join(config, "plugins"), Run: "/run/arknas-plugins", Data: func() (string, error) { return s.Docker.Settings().Data, nil }, Persist: persist, Boxes: manage.Boxes{Docker: s.Docker}, Serve: s.ForPlugin,
		HTTP: func() *http.Client { return &http.Client{} }, Listed: func(from string) (string, bool) { _, t, ok := appstore.Plugin(from); return t, ok }}
	s.Sources = &appstore.Store{Version: version(), File: filepath.Join(config, "sources.toml"), Dir: "/var/cache/arknas/sources", Old: filepath.Join(config, "sources"), Seed: "/run/arknas/setup/apps.tar.gz", Persist: persist, HTTP: func() *http.Client { return &http.Client{} }, Log: func(t string) { log.Print(t) }}
	s.Sources.Load()
	if err := s.Plugins.Load(); err != nil {
		log.Print(err)
	}
	defer s.Plugins.Close()
	web := &http.Server{Handler: handler, ConnContext: manage.Peer, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
	go web.Serve(l)
	ready()
	var work sync.WaitGroup
	work.Add(8)
	go func() { defer work.Done(); s.Backups.Work(ctx) }()
	go func() { defer work.Done(); records.Work(ctx) }()
	go func() { defer work.Done(); s.ZFS.Work(ctx) }()
	go func() { defer work.Done(); battery.Work(ctx) }()
	go func() {
		defer work.Done()
		for t := time.NewTicker(15 * time.Second); ctx.Err() == nil; {
			// While everything is starting, much isn't there yet. That's no news.
			if time.Since(booted) > 2*time.Minute {
				notices.Look(manage.Noticed(s.Facts(ctx, booted)))
				notices.Plan(func() notify.Fact { return s.ReportNow(ctx, booted) })
			}
			notices.Send(ctx)
			if err := notices.Save(false); err != nil {
				log.Print(err)
			}
			select {
			case <-ctx.Done():
			case <-t.C:
			}
		}
		notices.Wait()
	}()
	go func() { defer work.Done(); boxes.Work(ctx) }()
	go s.Sources.Keep(ctx)
	go func() {
		defer work.Done()
		looked := time.Now().Add(-24*time.Hour + 10*time.Minute) // for newer plugins, once a day
		for t := time.NewTicker(10 * time.Second); ctx.Err() == nil; {
			s.Python.Tick()
			own.Tick()
			tunnel.Tick()
			wall.Tick()
			s.Tail.Tick()
			tails.Tick()
			s.TailBoxes.Tick()
			local.Tick()
			s.DDNS.Tick()
			s.Public.Tick()
			s.Extra.Tick()
			s.Intel.Tick()
			s.AMD.Tick()
			if every := notices.Every("plugins"); every > 0 && time.Since(looked) > every {
				looked = time.Now()
				go s.Plugins.Check(ctx)
			}
			s.Extra.Refresh(ctx)
			s.Tail.Refresh(ctx)
			s.Intel.Refresh(ctx)
			s.AMD.Refresh(ctx)
			s.Often(ctx)
			s.SettleSystem()
			if s.Update.Due() {
				go s.Update.Look(ctx) // the page says if it fails
			}
			select {
			case <-ctx.Done():
			case <-t.C:
			}
		}
	}()
	go func() { defer work.Done(); machines.Work(ctx) }()
	began := false
	last := ""
	for t := time.NewTicker(5 * time.Second); ctx.Err() == nil; {
		now := ""
		if err := setup.Tick(); err != nil {
			now = err.Error()
		}
		if now != last && now != "" {
			log.Print(now)
		}
		last = now
		if undone, err := nets.Tick(); undone {
			log.Printf("nobody confirmed the change of the network, so the old one is used again (%v)", err)
		}
		if undone, err := s.TickPorts(time.Now()); undone || err != nil {
			log.Printf("nobody confirmed the new port of the pages, so the old one is used again (%v)", err)
		}
		s.WayTick(time.Now())
		zone.Follow()
		if !began { // what was interrupted needs Docker, which may have to be started first
			if v := boxes.State(); v == "running" || v == "off" || v == "held" {
				tasks.Start(ctx)
				began = true
			}
		} else if boxes.Due() {
			tasks.Add("docker check", "updates", "", nil)
		}
		if began {
			s.Planned(time.Now())
			s.ConfTick(time.Now())
		}
		select {
		case <-ctx.Done():
		case <-t.C:
		}
	}
	end, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	web.Shutdown(end)
	err = web.Close()
	work.Wait()
	tasks.Wait()
	s.FlushHistory()
	if b, _ := exec.Command("systemctl", "is-system-running").Output(); strings.TrimSpace(string(b)) == "stopping" {
		if err := keeper.Flush(); err != nil { // so that nobody has to sign in again after the start
			log.Print(err)
		}
		if err := notices.Save(true); err != nil {
			log.Print(err)
		}
		s.Runs.End(s.Start, time.Now(), manage.RunEnding())
		if err := mark.End(); err != nil {
			log.Print(err)
		}
	}
	return err
}

// patient asks the storage service, and waits while that is being restarted.
func patient() *api.Client {
	c := api.Dial(api.Socket)
	c.Patience = 20 * time.Second
	return c
}

// open reports whether the array and all pools that should be there are open.
func open(c *api.Client) bool {
	var a api.Array
	var ps []api.Pool
	if c.Do("GET", "/array", nil, &a) != nil || c.Do("GET", "/pools", nil, &ps) != nil {
		return false
	}
	some := a.State == "started" || a.State == "working" || a.State == "paused"
	if !some && a.State != "empty" {
		return false
	}
	for _, p := range ps {
		if p.Known {
			if p.State != "open" {
				return false
			}
			some = true
		}
	}
	return some
}

// more has facts about the system itself.
func more() (out []notify.Fact) {
	if _, err := os.Stat("/run/arknas/settings-newer"); err == nil {
		out = append(out, notify.Fact{Key: "server:settings", Level: notify.Urgent, Title: "The saved settings are from a newer version", Text: "This version can't read them, so it started without them. Nothing is written over them.", Do: "Start the newer version again: in the boot menu, or by installing it on the page Update", Page: "/tools/update"})
	} else if _, err := os.Stat("/run/arknas/settings-failed"); err == nil {
		out = append(out, notify.Fact{Key: "server:settings", Level: notify.Urgent, Title: "The server started without its saved settings", Text: "They couldn't be read from the boot stick. Nothing is written over them.", Do: "Don't set anything up anew. Restart the server, and if that doesn't help, use a backup of the settings", Page: "/tools/config"})
	}
	// The system itself is in memory. If that is full, programs end in all kinds of ways.
	for _, d := range []string{"/", "/run"} {
		var f syscall.Statfs_t
		if syscall.Statfs(d, &f) == nil && f.Blocks > 0 && float64(f.Bavail) < float64(f.Blocks)/10 {
			out = append(out, notify.Fact{Key: "server:full " + d, Level: notify.Warning, Title: "The system's space in memory is nearly full", Text: "This is about " + d + ". Some program writes there instead of to a share or pool.", Do: "Look for a container or script whose folder isn't on your storage. A restart empties this space"})
		}
	}
	b, err := exec.Command("systemctl", "list-units", "--failed", "--plain", "--no-legend", "--no-pager").Output()
	if err != nil {
		return out
	}
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) > 0 {
			out = append(out, notify.Fact{Key: "server:unit " + f[0], Level: notify.Warning, Title: "The service " + f[0] + " has failed", Do: "The server's log says why", Page: "/tools/logs"})
		}
	}
	return out
}

// ready tells systemd that requests are answered from now on.
func ready() { tell("READY=1") }

func tell(what string) {
	if n := os.Getenv("NOTIFY_SOCKET"); n != "" {
		if c, err := net.Dial("unixgram", n); err == nil {
			c.Write([]byte(what))
			c.Close()
		}
	}
}
