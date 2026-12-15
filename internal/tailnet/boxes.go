package tailnet

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Containers can be devices of their own in the owner's Tailscale network. Others reach such a
// container at its own name, and nothing else of the server. For each, Tailscale's program runs
// on the server, but in the container's network. So it works with every image, and nothing is
// put into the container.

// Wish is a running container that should be a device.
type Wish struct {
	App   string
	Name  string // of the device
	Web   int    // the port of its page, which others then reach at https://, or 0
	Space string // its network, such as /proc/1234/ns/net
	Names string // the file that says how names are found there
	Open  bool   // everybody on the internet reaches its page, by "Funnel"
	Exit  string // the device through which it goes out
	Home  bool   // but not to networks nearby
	Takes bool   // it uses the networks that other devices offer
}

// Box is how it stands with one.
type Box struct {
	App    string   `json:"container"`
	State  string   `json:"state"` // as in View, and "stopped" if the container doesn't run
	SignIn string   `json:"sign_in,omitempty"`
	Name   string   `json:"name,omitempty"`
	DNS    string   `json:"dns,omitempty"`
	IPs    []string `json:"ips,omitempty"`
	Web    string   `json:"web,omitempty"` // the address of its page
	Why    string   `json:"why,omitempty"`
	Gone   bool     `json:"gone,omitempty"` // the container doesn't want to be a device any more, but is still known as one
}

// BoxHost is what Boxes needs from the system.
type BoxHost interface {
	Here() bool
	// Start begins the program for one. A running one for another space is ended first.
	Start(w Wish) error
	Stop(app string) error
	Running() (map[string]string, error) // the spaces, by the container
	Status(app string) ([]byte, error)
	Up(app string, args []string) error // returns at once
	Tell(app string, args []string) error
	Known() []string // those that have something on disk
	Forget(app string) error
	State() string // changes when what it keeps on disk has changed
}

var deviceName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// GoodName reports whether a device can be called like that.
func GoodName(n string) bool { return deviceName.MatchString(n) }

// Boxes looks after these devices.
type Boxes struct {
	Host    BoxHost
	Wanted  func() (running []Wish, all []string, err error) // all are also those that don't run
	Server  func() string                                    // the owner's own one, or ""
	Persist func() error
	Log     func(string)

	Now func() time.Time // in tests

	mu     sync.Mutex
	failed map[string]failure
	told   map[string]string // what each was told last
	bare   map[string]bare
	web    map[string]door // and how its page is offered
	why    map[string]string
	list   []Box
	kept   string
}

// door is the port of a page, and whether everybody reaches it.
type door struct {
	port int
	open bool
}

// failure is why the page of one couldn't be offered.
type failure struct {
	web door
	at  time.Time
	why string
}

func (b *Boxes) now() time.Time {
	if b.Now != nil {
		return b.Now()
	}
	return time.Now()
}

// Tick keeps them as they should be. It's called every few seconds.
func (b *Boxes) Tick() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.told == nil {
		b.bare, b.told, b.web, b.why, b.failed = map[string]bare{}, map[string]string{}, map[string]door{}, map[string]string{}, map[string]failure{}
	}
	want, all, err := b.Wanted()
	if err != nil {
		return // Docker is off or just starting. What runs goes on
	}
	on, err := b.Host.Running()
	if err != nil {
		b.Log("Tailscale for containers: " + err.Error())
		return
	}
	here := b.Host.Here()
	for app := range on {
		if !here || !slices.ContainsFunc(want, func(w Wish) bool { return w.App == app }) {
			if err := b.Host.Stop(app); err != nil {
				b.Log("Tailscale for " + app + ": " + err.Error())
			}
			delete(b.told, app)
		}
	}
	list := []Box{}
	for _, w := range want {
		x := Box{App: w.App, State: "missing", Name: w.Name}
		if here {
			x = b.follow(w, on[w.App])
			if why := x.Why; why != "" && why != b.why[w.App] {
				b.Log("Tailscale for " + w.App + ": " + why)
			}
			b.why[w.App] = x.Why
		}
		list = append(list, x)
	}
	known := b.Host.Known()
	for _, app := range append(slices.Clone(all), known...) {
		if slices.ContainsFunc(list, func(x Box) bool { return x.App == app }) {
			continue
		}
		list = append(list, Box{App: app, State: "stopped", Gone: !slices.Contains(all, app)})
	}
	slices.SortFunc(list, func(a, c Box) int { return strings.Compare(a.App, c.App) })
	b.list = list
	if n := b.Host.State(); n != b.kept {
		if err := b.Persist(); err != nil {
			b.Log("Tailscale for containers: " + err.Error())
		} else {
			b.kept = n
		}
	}
}

func (b *Boxes) follow(w Wish, space string) (x Box) {
	x = Box{App: w.App, State: "starting", Name: w.Name}
	if space != w.Space { // the container was started again, so its network is another one
		delete(b.told, w.App)
		if err := b.Host.Start(w); err != nil {
			x.Why = err.Error()
			return x
		}
	}
	out, err := b.Host.Status(w.App)
	if err != nil {
		return x
	}
	var s status
	if err := json.Unmarshal(out, &s); err != nil {
		x.Why = "its answer can't be understood: " + err.Error()
		return x
	}
	if u, err := url.Parse(s.AuthURL); err == nil && (u.Scheme == "https" || u.Scheme == "http") {
		x.SignIn = s.AuthURL
	}
	switch s.BackendState {
	case "NeedsLogin":
		x.State = "sign-in"
	case "NeedsMachineAuth":
		x.State = "approve"
	case "Running":
		x.State, x.SignIn = "connected", ""
	}
	if s.Self != nil && x.State == "connected" {
		x.Name, x.DNS = s.Self.name(), strings.TrimSuffix(s.Self.DNSName, ".")
		for _, a := range s.Self.TailscaleIPs {
			x.IPs = append(x.IPs, a.String())
		}
	}
	a := []string{"up", "--reset", "--accept-dns=false", "--accept-routes=" + yes(w.Takes), "--hostname=" + w.Name}
	if w.Exit != "" {
		a = append(a, "--exit-node="+w.Exit, "--exit-node-allow-lan-access="+yes(w.Home))
	}
	if v := b.Server(); v != "" {
		a = append(a, "--login-server="+v)
	}
	none := b.bare[w.App]
	long := none.long(x.State == "sign-in" && x.SignIn == "", b.now())
	b.bare[w.App] = none
	if now := strings.Join(a, " "); now != b.told[w.App] || long {
		if err := b.Host.Up(w.App, a); err != nil {
			x.Why = err.Error()
			return x
		}
		b.told[w.App] = now
		delete(b.bare, w.App)
		delete(b.web, w.App)
	}
	if x.State != "connected" {
		return x
	}
	d := door{w.Web, w.Open && w.Web != 0}
	if was, ok := b.web[w.App]; !ok || was != d {
		// It can take a while until it fails, so it isn't tried all the time.
		if f := b.failed[w.App]; f.web == d && b.now().Sub(f.at) < 5*time.Minute {
			x.Why = f.why
			return x
		}
		err := b.Host.Tell(w.App, []string{"serve", "reset"})
		if err == nil && w.Web != 0 {
			how := "serve"
			if w.Open {
				how = "funnel"
			}
			err = b.Host.Tell(w.App, []string{how, "--bg", "--yes", strconv.Itoa(w.Web)})
		}
		if err != nil && w.Web != 0 {
			x.Why = "its page can't be offered at https://. Are HTTPS certificates switched on in your Tailscale account? " + err.Error()
			if w.Open {
				x.Why = "its page can't be opened to the internet. Are HTTPS certificates and Funnel switched on in your Tailscale account? " + err.Error()
			}
			b.failed[w.App] = failure{d, b.now(), x.Why}
			return x
		}
		delete(b.failed, w.App)
		b.web[w.App] = d
	}
	if w.Web != 0 && x.DNS != "" {
		x.Web = "https://" + x.DNS + "/"
	}
	return x
}

// List says how each is.
func (b *Boxes) List() []Box {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]Box{}, b.list...)
}

// Forget ends one that isn't wanted any more, and deletes who it was.
func (b *Boxes) Forget(app string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	i := slices.IndexFunc(b.list, func(x Box) bool { return x.App == app })
	if i < 0 {
		return fmt.Errorf("no container called %q is known at Tailscale here", app)
	}
	if !b.list[i].Gone {
		return errors.New("the container still wants to be a device. Switch that off in its settings first")
	}
	if err := b.Host.Forget(app); err != nil {
		return err
	}
	b.list = slices.Delete(b.list, i, i+1)
	delete(b.told, app)
	b.kept = b.Host.State()
	return b.Persist()
}
