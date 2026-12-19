// Package names gives programs an address that people can remember: media.local instead of a
// number and a port. The web part of the server answers for these names and passes requests
// on. Names that end in .local are announced by the server itself, so nothing has to be set up
// in the router.
package names

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/BurntSushi/toml"

	"arrayinspect/internal/docker"
)

// Settings are what the administrator chooses. It's off on a new server.
type Settings struct {
	On     bool   `toml:"on" json:"on"`
	Ending string `toml:"ending,omitempty" json:"ending,omitempty"` // what the pages add to a single word, such as "home.arpa"; empty is "local"
	Names  []Name `toml:"name,omitempty" json:"names"`
}

// Name leads to a container or to any address at home.
type Name struct {
	Host string `toml:"host" json:"host"`                   // such as "media.local"
	App  string `toml:"app,omitempty" json:"app,omitempty"` // a container, or
	To   string `toml:"to,omitempty" json:"to,omitempty"`   // such as "http://192.168.1.20:8096"
	Port int    `toml:"port,omitempty" json:"port,omitempty"`
	Safe bool   `toml:"https_only,omitempty" json:"https_only,omitempty"`
	Off  bool   `toml:"off,omitempty" json:"off,omitempty"` // kept, but not used now
}

// Way is where the web part sends requests for a name.
type Way struct {
	Host  string `json:"host"`
	To    string `json:"to,omitempty"`    // "http://127.0.0.1:8096"; empty if it isn't there now
	Start string `json:"start,omitempty"` // the program's first page, if that isn't "/"
	Safe  bool   `json:"https_only,omitempty"`
	What  string `json:"what"` // what people call it
	Why   string `json:"why,omitempty"`
	// Public names are reached from the internet. Only limits who may use one: "home" for
	// the home network and VPN, "signin" for those with an account here.
	Public bool   `json:"public,omitempty"`
	Only   string `json:"only,omitempty"`
}

// Seen is a name with what is known about it.
type Seen struct {
	Way
	Announced bool `json:"announced"` // other devices find it without any setup
	Entered   bool `json:"entered"`   // Pi-hole knows it
	Elsewhere bool `json:"elsewhere"` // the name server at home doesn't lead to this server
}

// View is everything about it.
type View struct {
	Settings
	Seen      []Seen     `json:"seen"`
	Addresses []string   `json:"addresses"` // where a router has to point names that don't end in .local
	Why       string     `json:"why,omitempty"`
	PiHole    PiHoleSeen `json:"pihole"`
}

const most = 60

var label = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// Clean writes a name the way it's kept.
func Clean(s string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(s)), ".")
}

func validHost(h, server string) error {
	parts := strings.Split(h, ".")
	if len(h) > 200 || len(parts) < 2 || slices.ContainsFunc(parts, func(p string) bool { return !label.MatchString(p) }) {
		return fmt.Errorf("%q can't be used. A name looks like media.local: letters, digits and -, with a dot", h)
	}
	if strings.Trim(parts[len(parts)-1], "0123456789") == "" { // browsers take it for an address, too
		return fmt.Errorf("%s is an address and not a name", h)
	}
	end := parts[len(parts)-1]
	if end == "local" && len(parts) != 2 {
		return fmt.Errorf("%s has too many dots. Windows finds only names with one word before .local", h)
	}
	if end == "localhost" || parts[0] == strings.ToLower(server) {
		return fmt.Errorf("%s is the server's own name", h)
	}
	return nil
}

// Valid checks the settings. server is the server's own name.
func (s Settings) Valid(server string) error {
	if len(s.Names) > most {
		return fmt.Errorf("at most %d names are possible", most)
	}
	if s.Ending != "" {
		if err := validHost("media."+s.Ending, ""); err != nil {
			return fmt.Errorf("names can't end in .%s: %w", s.Ending, err)
		}
	}
	seen := map[string]bool{}
	for _, n := range s.Names {
		if err := validHost(n.Host, server); err != nil {
			return err
		}
		if seen[n.Host] {
			return fmt.Errorf("%s is there twice", n.Host)
		}
		seen[n.Host] = true
		if (n.App == "") == (n.To == "") {
			return fmt.Errorf("%s needs a container or an address", n.Host)
		}
		if n.Port < 0 || n.Port > 65535 || n.Port != 0 && n.App == "" {
			return fmt.Errorf("%s: the port is a number up to 65535", n.Host)
		}
		if n.To != "" {
			u, err := url.Parse(n.To)
			if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" && u.Path != "/" {
				return fmt.Errorf("%s: an address looks like http://192.168.1.20:8096", n.Host)
			}
			if seen[Clean(u.Hostname())] || Clean(u.Hostname()) == n.Host {
				return fmt.Errorf("%s would lead to itself", n.Host)
			}
		}
	}
	return nil
}

// Ways finds out where each name leads now.
func (s Settings) Ways(apps []docker.Seen) []Way {
	out := []Way{}
	for _, n := range s.Names {
		w := Way{Host: n.Host, Safe: n.Safe, What: n.App}
		if n.To != "" {
			w.What, w.To = strings.TrimSuffix(n.To, "/"), strings.TrimSuffix(n.To, "/")
			out = append(out, w)
			continue
		}
		i := slices.IndexFunc(apps, func(a docker.Seen) bool { return a.Name == n.App })
		if i < 0 {
			w.Why = "there is no container " + n.App
			out = append(out, w)
			continue
		}
		a := apps[i]
		u, err := url.Parse(a.Page)
		if err != nil || a.Page == "" {
			u = &url.URL{Scheme: "http"}
		}
		if n.Port != 0 {
			h := u.Hostname()
			if h == "" {
				h = "127.0.0.1"
			}
			u.Host = net.JoinHostPort(h, strconv.Itoa(n.Port))
		}
		switch {
		case a.State != "running":
			w.Why = n.App + " doesn't run"
		case u.Host == "":
			w.Why = n.App + " doesn't say where its page is. Choose its port"
		default:
			w.To = u.Scheme + "://" + u.Host
			if u.Path != "" && u.Path != "/" {
				w.Start = u.RequestURI()
			}
		}
		out = append(out, w)
	}
	return out
}

// Local are the names that the server announces.
func (s Settings) Local() []string {
	var out []string
	if s.On {
		for _, n := range s.Names {
			if !n.Off && strings.HasSuffix(n.Host, ".local") {
				out = append(out, n.Host)
			}
		}
	}
	return out
}

// Host tells the other devices at home about the names.
type Host interface {
	// Announce makes exactly these names known, each with all addresses.
	Announce(names []string, at []netip.Addr)
	// Heard says which are announced now, and why another one isn't.
	Heard() map[string]string // name → "" or the reason
	Addresses() []netip.Addr
}

// Manager keeps the settings.
type Manager struct {
	File    string
	Host    Host
	Persist func() error
	Server  func() string // its name
	Log     func(string)
	Lookup  func(host string) ([]netip.Addr, error) // asks the name server at home

	Link   string                        // the file about Pi-hole
	Apps   func() []docker.Seen          // all containers
	Secret func(app, name string) string // a value from a container's settings

	mu    sync.Mutex
	s     Settings
	why   string
	asked map[string]answer

	entering sync.Mutex // held while Pi-hole is asked
	pi       entries
	taken    []string
	piWhy    string
	done     string // what it was asked for last
	next     time.Time
}

type answer struct {
	at        time.Time
	elsewhere bool
}

// elsewhere says whether a name that isn't announced leads to something else, or nowhere. If
// the name server doesn't answer, nothing is said.
func (m *Manager) elsewhere(host string, here []netip.Addr) bool {
	if m.Lookup == nil {
		return false
	}
	m.mu.Lock()
	a, ok := m.asked[host]
	m.mu.Unlock()
	if ok && time.Since(a.at) < 20*time.Second { // the page asks every few seconds
		return a.elsewhere
	}
	at, err := m.Lookup(host)
	var no *net.DNSError
	a = answer{time.Now(), errors.As(err, &no) && no.IsNotFound || err == nil && !slices.ContainsFunc(at, func(x netip.Addr) bool { return slices.Contains(here, x.Unmap()) })}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.asked == nil || len(m.asked) > 2*most {
		m.asked = map[string]answer{}
	}
	m.asked[host] = a
	return a.elsewhere
}

// Load reads the settings. With a file that can't be used it stays off.
func (m *Manager) Load() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	var s Settings
	_, err := toml.DecodeFile(m.File, &s)
	if os.IsNotExist(err) {
		err = nil
	}
	if err == nil {
		err = s.Valid("") // the server may have got one of the names meanwhile
	}
	if err != nil {
		s, m.why = Settings{}, "the settings can't be read: "+err.Error()
		err = errors.New("local names: " + m.why)
	}
	m.s = s
	return errors.Join(err, m.loadLink())
}

// Settings without the names that belong to the server itself.
func (m *Manager) Settings() Settings {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.s
	s.Names = slices.Clone(s.Names)
	if s.Names == nil {
		s.Names = []Name{}
	}
	return s
}

func (m *Manager) active() Settings {
	s := m.Settings()
	s.Names = slices.DeleteFunc(s.Names, func(n Name) bool { return n.Off || validHost(n.Host, m.Server()) != nil })
	return s
}

// Ways is what the web part asks for, or nothing if it's off.
func (m *Manager) Ways(apps func() []docker.Seen) []Way {
	s := m.active()
	if !s.On || len(s.Names) == 0 {
		return []Way{}
	}
	var as []docker.Seen
	if slices.ContainsFunc(s.Names, func(n Name) bool { return n.App != "" }) {
		as = apps()
	}
	return s.Ways(as)
}

// Set changes the settings.
func (m *Manager) Set(s Settings) error {
	s.Names = slices.Clone(s.Names)
	if s.Ending = strings.TrimPrefix(Clean(s.Ending), "."); s.Ending == "local" {
		s.Ending = ""
	}
	for i := range s.Names {
		s.Names[i].Host = Clean(s.Names[i].Host)
	}
	if err := s.Valid(m.Server()); err != nil {
		return err
	}
	b, err := toml.Marshal(s)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	old, had := os.ReadFile(m.File)
	if had != nil && !os.IsNotExist(had) {
		return had
	}
	tmp := m.File + ".new"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, m.File); err != nil {
		return err
	}
	if err := m.Persist(); err != nil {
		if had == nil {
			os.WriteFile(m.File, old, 0o600)
		} else {
			os.Remove(m.File)
		}
		return err
	}
	m.s, m.why = s, ""
	m.Host.Announce(m.local(s), m.Host.Addresses())
	return nil
}

func (m *Manager) local(s Settings) []string {
	server := strings.ToLower(m.Server()) + ".local"
	return slices.DeleteFunc(s.Local(), func(n string) bool { return n == server })
}

// Tick keeps the names announced, also after the server got another address.
func (m *Manager) Tick() {
	m.mu.Lock()
	s := m.s
	m.mu.Unlock()
	m.Host.Announce(m.local(s), m.Host.Addresses())
	m.refresh()
}

// View looks at each name, and whether something answers there.
func (m *Manager) View(apps func() []docker.Seen) View {
	m.mu.Lock()
	v := View{Settings: m.s, Why: m.why, Seen: []Seen{}, Addresses: []string{}, PiHole: m.seenLink()}
	m.mu.Unlock()
	if v.Names == nil {
		v.Names = []Name{}
	}
	here := m.Host.Addresses()
	for _, a := range here {
		v.Addresses = append(v.Addresses, a.String())
	}
	if len(v.Names) == 0 {
		return v
	}
	heard := m.Host.Heard()
	for _, w := range v.Settings.Ways(apps()) {
		x := Seen{Way: w, Entered: slices.Contains(v.PiHole.Entered, w.Host)}
		if err := validHost(w.Host, m.Server()); err != nil {
			x.To, x.Why = "", err.Error()
		}
		why, ok := heard[w.Host]
		x.Announced = ok && why == ""
		if why != "" && x.Why == "" {
			x.Why = why
		}
		v.Seen = append(v.Seen, x)
	}
	var all sync.WaitGroup
	for i := range v.Seen {
		x := &v.Seen[i]
		if v.Names[i].Off { // nothing to look at
			x.Why = ""
			continue
		}
		if v.On && !strings.HasSuffix(x.Host, ".local") {
			all.Add(1)
			go func() { defer all.Done(); x.Elsewhere = m.elsewhere(x.Host, here) }()
		}
		if x.To == "" || x.Why != "" {
			continue
		}
		all.Add(1)
		go func() {
			defer all.Done()
			if u, err := url.Parse(x.To); err == nil {
				p := u.Port()
				if p == "" {
					p = map[string]string{"http": "80", "https": "443"}[u.Scheme]
				}
				c, err := net.DialTimeout("tcp", net.JoinHostPort(u.Hostname(), p), 1500*time.Millisecond)
				if err != nil {
					x.Why = "nothing answers at " + x.To
					return
				}
				c.Close()
			}
		}()
	}
	all.Wait()
	return v
}
