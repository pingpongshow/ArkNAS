// Package tailnet connects the server to the owner's other devices with Tailscale, also when
// the router can't be changed. It's off until somebody switches it on, because it needs an
// account with Tailscale, or a server of one's own that does the same (Headscale).
package tailnet

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/BurntSushi/toml"
)

// Link is the network card that it makes.
const Link = "tailscale0"

// Home stands for the networks of the server's own cards, whatever they are just now.
const Home = "home"

// What of the server can be closed for devices that come by Tailscale.
var parts = []string{"pages", "shares", "ssh"}

// Settings are what people choose.
type Settings struct {
	On       bool     `toml:"on" json:"on"`
	Server   string   `toml:"server,omitempty" json:"server,omitempty"` // one's own, such as https://head.example.org
	Networks []string `toml:"networks,omitempty" json:"networks"`       // that the other devices reach through this one, such as 192.0.2.0/24 or "home"
	Exit     bool     `toml:"exit" json:"exit"`                         // and the internet
	Accept   bool     `toml:"accept" json:"accept"`                     // this one uses networks that others share
	Use      string   `toml:"use,omitempty" json:"use,omitempty"`       // the address of the device through which this one reaches the internet
	Away     bool     `toml:"away,omitempty" json:"away,omitempty"`     // with that, the home's network can't be reached any more
	Names    bool     `toml:"names" json:"names"`                       // programs on the server find the devices by name
	SSH      bool     `toml:"ssh" json:"ssh"`                           // Tailscale lets people sign in over SSH, as its access rules say
	Closed   []string `toml:"closed,omitempty" json:"closed"`           // what can't be reached by Tailscale: "pages", "shares" and "ssh"
	Files    string   `toml:"files,omitempty" json:"files,omitempty"`   // the folder for files that other devices send
	Port     int      `toml:"port,omitempty" json:"port,omitempty"`     // instead of the usual one
	Relay    int      `toml:"relay,omitempty" json:"relay,omitempty"`   // the port on which it's a relay for the owner's devices, or 0
}

// UsualPort is the one on which the other devices reach it directly.
const UsualPort = 41641

// Needs are the settings that count from the start of its program on.
type Needs struct {
	Port  int
	SSH   bool // it has to start other programs, with all rights
	Files bool // it has to write on shares
}

func (s Settings) needs() Needs {
	return Needs{cmp.Or(s.Port, UsualPort), s.SSH, s.Files != ""}
}

// Device is one of the owner's.
type Device struct {
	Name     string    `json:"name"`
	DNS      string    `json:"dns,omitempty"` // its whole name
	IP       string    `json:"ip"`
	IPs      []string  `json:"ips,omitempty"` // all of them
	System   string    `json:"system,omitempty"`
	Online   bool      `json:"online"`
	Seen     time.Time `json:"seen,omitzero"`
	Direct   bool      `json:"direct"`             // without a detour over a relay
	At       string    `json:"at,omitempty"`       // the address at which it's reached directly
	Relay    string    `json:"relay,omitempty"`    // the relay that is near it
	Peer     bool      `json:"peer,omitempty"`     // one of the owner's devices is the relay
	Rented   bool      `json:"rented,omitempty"`   // a way to the internet that Mullvad rents out
	Active   bool      `json:"active"`             // there was traffic in the last minutes
	Owner    string    `json:"owner,omitempty"`    // who signed in with it
	Got      int64     `json:"received"`           // from it, since the start, in bytes
	Sent     int64     `json:"sent"`               // to it
	Exit     bool      `json:"exit"`               // it offers a way to the internet
	Used     bool      `json:"used"`               // and the server uses that
	Networks []string  `json:"networks,omitempty"` // that can be reached through it
	Expired  bool      `json:"expired,omitempty"`  // somebody has to sign in on it again
}

// Note is something that doesn't work as it should, and what helps.
type Note struct {
	Text string `json:"text"`
	Do   string `json:"do,omitempty"`
}

// Lock says whether new devices need the word of one that is trusted.
type Lock struct {
	On     bool   `json:"on"`
	Signed bool   `json:"signed"`        // this server is allowed
	Key    string `json:"key,omitempty"` // of this server, which a trusted device has to sign

	Own     string   `json:"own,omitempty"` // with this key the server could sign others
	Trusted bool     `json:"trusted"`       // and it may
	Keys    []Signer `json:"keys"`          // all that may
	Out     []Shut   `json:"out"`           // devices that wait for a signature
}

// Signer is a key that may sign devices.
type Signer struct {
	Key   string `json:"key"`
	Votes int    `json:"votes"`
	Own   bool   `json:"own,omitempty"` // it's this server's
}

// Shut is a device that can't connect, because nobody has signed it.
type Shut struct {
	Name string   `json:"name"`
	IPs  []string `json:"ips,omitempty"`
	Key  string   `json:"key"`
}

// View is how it is.
type View struct {
	Settings
	// State is "missing" without the package, "off", "starting", "sign-in", "approve" or "connected".
	State   string    `json:"state"`
	SignIn  string    `json:"sign_in,omitempty"` // the page on which somebody signs in
	Name    string    `json:"name,omitempty"`
	DNS     string    `json:"dns,omitempty"` // the whole name, by which the other devices find it
	IPs     []string  `json:"ips,omitempty"`
	Network string    `json:"network,omitempty"` // what the owner's account is called
	Suffix  string    `json:"suffix,omitempty"`  // what the names of all devices end with
	Magic   bool      `json:"magic,omitempty"`   // devices find each other by these names
	Owner   string    `json:"owner,omitempty"`
	Tags    []string  `json:"tags,omitempty"`
	Online  bool      `json:"online"`         // Tailscale's own server sees it
	Listed  bool      `json:"listed"`         // it's in the list of devices that all of them get
	Near    string    `json:"near,omitempty"` // the relay that is near
	Via     bool      `json:"via"`            // whoever asks is connected by Tailscale now
	Version string    `json:"version,omitempty"`
	Until   time.Time `json:"until,omitzero"` // then somebody has to sign in again
	Lock    Lock      `json:"lock"`
	Homes   []string  `json:"homes"`   // the networks of the server's own cards
	Waiting bool      `json:"waiting"` // not all networks or the way to the internet were allowed yet
	Devices []Device  `json:"devices"`
	Notes   []Note    `json:"notes"`
	Why     string    `json:"why,omitempty"`
}

// Host is what the manager needs from the system.
type Host interface {
	Here() bool // its package is installed
	Start(n Needs) error
	Stop() error
	Running() (bool, Needs)
	Status() ([]byte, error)  // as JSON
	Lock() ([]byte, error)    // as JSON
	Tell(args []string) error // waits for the end
	// Receive puts files that were sent into this folder. It has to be called again and again.
	Receive(folder string) error
	Up(args []string) error // tells it what we want, and returns at once
	Ping(ip string) string  // what was said
	SignOut() error
	Home() []netip.Prefix
	State() string // changes when what it keeps on disk has changed
	Forward(six bool) error
	Forget() error // everything that it keeps on disk
}

// Manager runs it.
type Manager struct {
	File    string
	Host    Host
	Persist func() error
	Log     func(string)

	mu   sync.Mutex
	s    Settings
	told string // what it was told last
	kept string
	why  string
	bare bare

	again  bool // somebody has to sign in anew
	relay  int  // the port that it was told, or -1 if nobody knows
	lock   Lock
	locked time.Time // when it was asked for that
	files  string    // why files can't be taken
}

// Load reads the settings. Tick does the rest, so a network that's slow delays nothing.
func (m *Manager) Load() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	var s Settings
	if _, err := toml.DecodeFile(m.File, &s); err != nil && !os.IsNotExist(err) {
		m.why = "its settings can't be read: " + err.Error()
		return errors.New("Tailscale: " + m.why)
	}
	m.s = s
	m.kept = m.Host.State()
	return nil
}

func (s *Settings) valid() error {
	s.Server = strings.TrimRight(strings.TrimSpace(s.Server), "/")
	if s.Server != "" {
		u, err := url.Parse(s.Server)
		if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return errors.New("the address of your own server has to look like https://head.example.org")
		}
	}
	if len(s.Networks) > 50 {
		return errors.New("that's too many networks")
	}
	nets := []string{}
	for _, n := range s.Networks {
		if n = strings.TrimSpace(n); n != Home {
			p, err := netip.ParsePrefix(n)
			if err != nil || p.Addr().Is4In6() {
				return fmt.Errorf("%q is no network. Write it like 198.51.100.0/24", n)
			}
			if p.Bits() == 0 {
				return errors.New("that's the whole internet. There is a switch of its own for it")
			}
			n = p.Masked().String()
		}
		if !slices.Contains(nets, n) {
			nets = append(nets, n)
		}
	}
	slices.Sort(nets)
	s.Networks = nets
	if s.Use != "" {
		a, err := netip.ParseAddr(s.Use)
		if err != nil {
			return errors.New("choose the device by its address")
		}
		if s.Use = a.String(); s.Exit {
			return errors.New("the server can offer a way to the internet, or use that of another device, but not both")
		}
	} else {
		s.Away = false
	}
	for _, c := range s.Closed {
		if !slices.Contains(parts, c) {
			return fmt.Errorf("%q is nothing that can be closed", c)
		}
	}
	slices.Sort(s.Closed)
	s.Closed = append([]string{}, slices.Compact(s.Closed)...)
	if s.Files != "" {
		if s.Files = path.Clean(s.Files); !strings.HasPrefix(s.Files, "/mnt/") || strings.Count(s.Files, "/") < 3 || strings.ContainsAny(s.Files, "\n\r\x00") {
			return errors.New("choose a folder on a share for the files")
		}
	}
	for _, p := range []int{s.Port, s.Relay} {
		if p != 0 && (p < 1024 || p > 65535) {
			return errors.New("a port is a number from 1024 to 65535")
		}
	}
	if s.Port == UsualPort {
		s.Port = 0
	}
	if s.Relay != 0 && s.Relay == cmp.Or(s.Port, UsualPort) {
		return errors.New("the relay needs a port of its own")
	}
	return nil
}

func yes(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

func (s Settings) offers(home []netip.Prefix) (nets []string) {
	for _, n := range s.Networks {
		if n != Home {
			nets = append(nets, n)
			continue
		}
		for _, p := range home {
			if p.Addr().Is4() {
				nets = append(nets, p.Masked().String())
			}
		}
	}
	slices.Sort(nets)
	return slices.Compact(nets)
}

// args are for "tailscale up". Everything is said each time, so nothing old stays. in says
// whether it's connected, because only then it knows the other devices.
func (s Settings) args(home []netip.Prefix, in bool) []string {
	out := []string{"up", "--reset", "--accept-dns=" + yes(s.Names), "--accept-routes=" + yes(s.Accept), "--ssh=" + yes(s.SSH), "--advertise-exit-node=" + yes(s.Exit), "--advertise-routes=" + strings.Join(s.offers(home), ",")}
	if s.Use != "" && in {
		out = append(out, "--exit-node="+s.Use, "--exit-node-allow-lan-access="+yes(!s.Away))
	}
	if s.SSH {
		out = append(out, "--accept-risk=lose-ssh")
	}
	if s.Server != "" {
		out = append(out, "--login-server="+s.Server)
	}
	return out
}

// Set changes the settings.
func (m *Manager) Set(s Settings) error {
	if err := s.valid(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if v := m.look(); s.Server != m.s.Server && (v.State == "connected" || v.State == "approve") {
		return errors.New("sign out before you choose another server")
	}
	b, err := toml.Marshal(s)
	if err != nil {
		return err
	}
	old, had := os.ReadFile(m.File)
	if had != nil && !os.IsNotExist(had) {
		return had
	}
	put := func(b []byte) error {
		if err := os.WriteFile(m.File+".new", b, 0o600); err != nil {
			return err
		}
		return os.Rename(m.File+".new", m.File)
	}
	if err = put(b); err == nil {
		err = m.Persist()
	}
	if err != nil {
		if had == nil {
			return errors.Join(err, put(old))
		}
		return errors.Join(err, os.Remove(m.File))
	}
	m.s, m.why, m.told, m.relay = s, "", "", -1
	m.follow()
	return nil
}

// SignInAgain makes a new page on which somebody signs in. The server stays connected until then.
func (m *Manager) SignInAgain() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if v := m.look(); v.State != "connected" && v.State != "approve" {
		return errors.New("it isn't connected")
	}
	m.again, m.told = true, ""
	m.follow()
	return nil
}

// Restart begins its program anew.
func (m *Manager) Restart() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.s.On {
		return errors.New("it's switched off")
	}
	if err := m.Host.Stop(); err != nil {
		return err
	}
	m.follow()
	return nil
}

// Forget takes the server out of the owner's devices, and deletes everything that was set.
func (m *Manager) Forget() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if on, _ := m.Host.Running(); on {
		if v := m.look(); v.State == "connected" || v.State == "approve" {
			if err := m.Host.SignOut(); err != nil {
				return err
			}
		}
		if err := m.Host.Stop(); err != nil {
			return err
		}
	}
	if err := os.Remove(m.File); err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := m.Host.Forget(); err != nil {
		return err
	}
	m.s, m.why, m.told, m.kept = Settings{}, "", "", m.Host.State()
	return m.Persist()
}

// Ping is what a test of the connection showed.
type Ping struct {
	Reached bool    `json:"reached"`
	Direct  bool    `json:"direct"`
	Relay   string  `json:"relay,omitempty"`
	MS      float64 `json:"ms"`
	Why     string  `json:"why,omitempty"`
}

// readPing understands the last answer of "tailscale ping".
func readPing(out string) (p Ping) {
	for _, l := range strings.Split(out, "\n") {
		_, x, ok := strings.Cut(l, ") via ")
		if !ok || !strings.HasPrefix(l, "pong from ") {
			if strings.HasPrefix(l, "pong from ") == false && strings.TrimSpace(l) != "" && !p.Reached {
				p.Why = strings.TrimSpace(l)
			}
			continue
		}
		via, in, _ := strings.Cut(x, " in ")
		d, _ := time.ParseDuration(strings.TrimSpace(in))
		p = Ping{Reached: true, Direct: true, MS: float64(d.Microseconds()) / 1000}
		if at, ok := strings.CutPrefix(via, "DERP("); ok {
			p.Direct, p.Relay = false, strings.TrimSuffix(at, ")")
		} else if strings.HasPrefix(via, "peer-relay") {
			p.Direct, p.Relay = false, "one of your devices"
		}
	}
	return p
}

// Test tries to reach a device.
func (m *Manager) Test(ip string) (Ping, error) {
	a, err := netip.ParseAddr(ip)
	if v := m.View(); err != nil || v.State != "connected" || !slices.ContainsFunc(v.Devices, func(d Device) bool { return d.IP == a.String() }) {
		return Ping{}, errors.New("there is no such device now")
	}
	p := readPing(m.Host.Ping(a.String()))
	if !p.Reached {
		p.Why = "It doesn't answer. Perhaps it's switched off, or the access rules of your Tailscale account don't allow it"
	}
	return p, nil
}

// SignOut ends the membership of this server. It stays switched on, so somebody can sign in
// again, with another account too.
func (m *Manager) SignOut() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.s.On {
		return errors.New("it's switched off")
	}
	err := m.Host.SignOut()
	m.told = ""
	return errors.Join(err, m.keep())
}

type status struct {
	Version        string
	BackendState   string
	AuthURL        string
	Health         []string
	Self           *peer
	Peer           map[string]*peer
	CurrentTailnet *struct {
		Name            string
		MagicDNSSuffix  string
		MagicDNSEnabled bool
	}
	User map[string]struct{ LoginName, DisplayName string }
}

type peer struct {
	HostName       string
	DNSName        string
	OS             string
	UserID         int64
	Tags           []string
	TailscaleIPs   []netip.Addr
	AllowedIPs     []netip.Prefix
	PrimaryRoutes  []netip.Prefix
	Online         bool
	Active         bool
	LastSeen       time.Time
	KeyExpiry      time.Time
	CurAddr        string
	Relay          string
	PeerRelay      string
	InNetworkMap   bool
	RxBytes        int64
	TxBytes        int64
	ExitNode       bool
	ExitNodeOption bool
	Expired        bool
	ShareeNode     bool
}

func (s *status) owner(p *peer) string {
	if len(p.Tags) > 0 { // it belongs to nobody
		return strings.Join(p.Tags, ", ")
	}
	u := s.User[strconv.FormatInt(p.UserID, 10)]
	return cmp.Or(u.LoginName, u.DisplayName)
}

// note says in plain words what Tailscale complains about. Its own text is kept if it's unknown.
func note(x string) (n Note, skip bool) {
	has := func(parts ...string) bool {
		return slices.ContainsFunc(parts, func(p string) bool { return strings.Contains(x, p) })
	}
	switch {
	case has("unstable version", "update from version", "Tailscale is stopped", "is starting"):
		return n, true
	case has("--accept-routes is false"):
		return Note{"Other devices offer networks that this server doesn't use.", "If it should reach them, switch on \"Networks that other devices offer\" in the settings."}, false
	case has("access controls don't allow anyone"):
		return Note{"Nobody may sign in with Tailscale's SSH yet.", "Allow it in the access rules of your Tailscale account."}, false
	case has("network is down"):
		return Note{"The server has no connection to the internet.", "Look at the page Network, and at your router."}, false
	case has("coordination server", "logged out"):
		return Note{"Tailscale's own server can't be reached. Connections that are there go on, but changes don't arrive.", "Look whether the server reaches the internet. If that works, wait a while."}, false
	case has("relay server"):
		return Note{"Tailscale's relays can't be reached. Devices that can't connect directly don't get through.", "Look whether the server reaches the internet, and whether your router or another firewall blocks connections to the outside."}, false
	case has("incoming UDP"):
		return Note{"It can't open its port, so connections take a detour.", "Choose another port in the settings."}, false
	case has("IP forwarding"):
		return Note{"The server doesn't pass on what comes from the other devices.", "Restart Tailscale in the settings."}, false
	case has("DNS", "resolv.conf"):
		return Note{"The names of the devices can't be used on this server now.", "Restart Tailscale in the settings. If that doesn't help, use their addresses."}, false
	}
	return Note{Text: x}, false
}

func (p *peer) name() string {
	if n, _, _ := strings.Cut(p.DNSName, "."); n != "" {
		return n
	}
	return p.HostName
}

func (m *Manager) look() View {
	v := View{Settings: m.s, State: "off", Homes: []string{}, Lock: Lock{Keys: []Signer{}, Out: []Shut{}}, Devices: []Device{}, Notes: []Note{}, Why: m.why}
	v.Networks, v.Closed = append([]string{}, v.Networks...), append([]string{}, v.Closed...)
	for _, p := range m.Host.Home() {
		if n := p.Masked().String(); p.Addr().Is4() && !slices.Contains(v.Homes, n) {
			v.Homes = append(v.Homes, n)
		}
	}
	if !m.Host.Here() {
		v.State = "missing"
		return v
	}
	if !m.s.On {
		return v
	}
	v.State = "starting"
	b, err := m.Host.Status()
	if err != nil {
		return v
	}
	var s status
	if err := json.Unmarshal(b, &s); err != nil {
		v.Why = "its answer can't be understood: " + err.Error()
		return v
	}
	v.Version, _, _ = strings.Cut(s.Version, "-")
	if u, err := url.Parse(s.AuthURL); err == nil && (u.Scheme == "https" || u.Scheme == "http") {
		v.SignIn = s.AuthURL
	}
	switch s.BackendState {
	case "NeedsLogin":
		v.State = "sign-in"
		return v
	case "NeedsMachineAuth":
		v.State = "approve"
	case "Running":
		v.State = "connected"
	default:
		return v
	}
	for _, x := range s.Health {
		if n, skip := note(x); !skip && !slices.Contains(v.Notes, n) {
			v.Notes = append(v.Notes, n)
		}
	}
	if m.files != "" {
		v.Notes = append(v.Notes, Note{"Files can't be received now: " + m.files + ".", ""})
	}
	if s.CurrentTailnet != nil {
		v.Network, v.Suffix, v.Magic = s.CurrentTailnet.Name, s.CurrentTailnet.MagicDNSSuffix, s.CurrentTailnet.MagicDNSEnabled
	}
	if s.Self != nil {
		v.Name, v.DNS, v.Owner = s.Self.name(), strings.TrimSuffix(s.Self.DNSName, "."), s.owner(s.Self)
		v.Online, v.Listed, v.Near, v.Tags = s.Self.Online, s.Self.InNetworkMap, s.Self.Relay, s.Self.Tags
		for _, a := range s.Self.TailscaleIPs {
			v.IPs = append(v.IPs, a.String())
		}
		if s.Self.KeyExpiry.Year() > 2000 {
			v.Until = s.Self.KeyExpiry
		}
		// What was allowed for this server is in the addresses that lead to it.
		allowed := func(p netip.Prefix) bool { return slices.Contains(s.Self.AllowedIPs, p) }
		for _, n := range m.s.offers(m.Host.Home()) {
			if p, err := netip.ParsePrefix(n); err == nil && !allowed(p) {
				v.Waiting = true
			}
		}
		if m.s.Exit && !allowed(netip.MustParsePrefix("0.0.0.0/0")) && !s.Self.ExitNodeOption {
			v.Waiting = true
		}
	}
	v.Lock = m.lock
	v.Lock.Keys, v.Lock.Out = append([]Signer{}, v.Lock.Keys...), append([]Shut{}, v.Lock.Out...)
	for _, p := range s.Peer {
		if p.ShareeNode { // somebody else's, to whom a device was shown
			continue
		}
		d := Device{Name: p.name(), DNS: strings.TrimSuffix(p.DNSName, "."), System: p.OS, Online: p.Online, Direct: p.CurAddr != "", At: p.CurAddr, Relay: p.Relay, Peer: p.CurAddr == "" && p.PeerRelay != "", Rented: slices.Contains(p.Tags, "tag:mullvad-exit-node"), Active: p.Active, Owner: s.owner(p), Got: p.RxBytes, Sent: p.TxBytes, Exit: p.ExitNodeOption, Used: p.ExitNode, Expired: p.Expired}
		if p.LastSeen.Year() > 2000 {
			d.Seen = p.LastSeen
		}
		if len(p.TailscaleIPs) > 0 {
			d.IP = p.TailscaleIPs[0].String()
		}
		for _, a := range p.TailscaleIPs {
			d.IPs = append(d.IPs, a.String())
		}
		for _, n := range p.PrimaryRoutes {
			if n.Bits() > 0 {
				d.Networks = append(d.Networks, n.String())
			}
		}
		v.Devices = append(v.Devices, d)
	}
	slices.SortFunc(v.Devices, func(a, b Device) int { // those that are there come first
		if a.Online != b.Online {
			return strings.Compare(yes(b.Online), yes(a.Online))
		}
		return strings.Compare(strings.ToLower(a.Name)+" "+a.IP, strings.ToLower(b.Name)+" "+b.IP)
	})
	if m.s.Use != "" && !slices.ContainsFunc(v.Devices, func(d Device) bool { return d.Used && d.Online }) {
		v.Notes = append(v.Notes, Note{"The device through which this server reaches the internet isn't there, so the server has no internet.", "Switch that device on, or choose another one in the settings."})
	}
	return v
}

// View says how it is.
func (m *Manager) View() View {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.look()
}

// On says whether it's switched on.
func (m *Manager) On() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.s.On && m.Host.Here()
}

// Settings are the present ones.
func (m *Manager) Settings() Settings {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.s
}

// keep saves who this server is among the devices, if that has changed.
func (m *Manager) keep() error {
	n := m.Host.State()
	if n == m.kept {
		return nil
	}
	if err := m.Persist(); err != nil {
		return err
	}
	m.kept = n
	return nil
}

// bare is since when somebody has to sign in, but there is no address for it. That is so for a
// moment before the address is there, and again right after somebody has signed in. Asking
// anew then would end what is nearly done, and they would have to sign in a second time.
type bare struct{ since time.Time }

func (b *bare) long(is bool, now time.Time) bool {
	if !is {
		b.since = time.Time{}
	} else if b.since.IsZero() {
		b.since = now
	}
	return is && now.Sub(b.since) >= 30*time.Second
}

func (m *Manager) follow() {
	if !m.Host.Here() { // it begins when the package is there
		m.told, m.why = "", ""
		return
	}
	running, with := m.Host.Running()
	if !m.s.On {
		if running {
			if err := m.Host.Stop(); err != nil {
				m.why = err.Error()
			}
		}
		m.told = ""
		return
	}
	if running && with != m.s.needs() {
		if err := m.Host.Stop(); err != nil {
			m.why = err.Error()
			return
		}
		running = false
	}
	if !running {
		m.told = ""
		if err := m.Host.Start(m.s.needs()); err != nil {
			m.why = err.Error()
			return
		}
	}
	if len(m.s.Networks) > 0 || m.s.Exit {
		// The way to the internet is offered for both kinds of addresses.
		six := m.s.Exit || slices.ContainsFunc(m.s.offers(m.Host.Home()), func(n string) bool { return strings.Contains(n, ":") })
		if err := m.Host.Forward(six); err != nil {
			m.why = err.Error()
			return
		}
	}
	v := m.look()
	in := v.State == "connected"
	a := m.s.args(m.Host.Home(), in)
	now := strings.Join(a, " ")
	if long := m.bare.long(v.State == "sign-in" && v.SignIn == "", time.Now()); now == m.told && !long {
		m.why = ""
		if in {
			m.connected()
		}
		return
	}
	if m.again {
		a = append(a, "--force-reauth")
	}
	if err := m.Host.Up(a); err != nil {
		m.why = err.Error()
		return
	}
	m.told, m.why, m.relay, m.again, m.bare = now, "", -1, false, bare{}
}

// readLock understands the answer of "tailscale lock status".
func readLock(b []byte) (l Lock, ok bool) {
	var x struct {
		Enabled       bool
		PublicKey     string
		NodeKey       string
		NodeKeySigned *bool
		TrustedKeys   []struct {
			Public string
			Votes  int
		}
		FilteredPeers []struct {
			DNSName      string
			TailscaleIPs []string
			NodeKey      string
		}
	}
	if json.Unmarshal(b, &x) != nil {
		return l, false
	}
	l = Lock{On: x.Enabled, Signed: x.NodeKeySigned != nil && *x.NodeKeySigned, Own: x.PublicKey}
	if l.On && !l.Signed {
		l.Key = x.NodeKey
	}
	_, own, _ := strings.Cut(x.PublicKey, ":")
	for _, k := range x.TrustedKeys {
		_, key, _ := strings.Cut(k.Public, ":")
		s := Signer{Key: k.Public, Votes: k.Votes, Own: own != "" && key == own}
		l.Trusted = l.Trusted || s.Own
		l.Keys = append(l.Keys, s)
	}
	for _, p := range x.FilteredPeers {
		n, _, _ := strings.Cut(p.DNSName, ".")
		l.Out = append(l.Out, Shut{Name: n, IPs: p.TailscaleIPs, Key: p.NodeKey})
	}
	return l, true
}

// Sign lets a device in that waits for a signature.
func (m *Manager) Sign(key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.lock.Trusted {
		return errors.New("this server's key isn't trusted, so it can't sign others")
	}
	if !slices.ContainsFunc(m.lock.Out, func(s Shut) bool { return s.Key == key && key != "" }) {
		return errors.New("there is no such device that waits for a signature")
	}
	if err := m.Host.Tell([]string{"lock", "sign", key}); err != nil {
		return err
	}
	m.lock.Out = slices.DeleteFunc(slices.Clone(m.lock.Out), func(s Shut) bool { return s.Key == key })
	m.locked = time.Time{}
	return nil
}

// connected does what only works then.
func (m *Manager) connected() {
	if m.relay != m.s.Relay {
		port := ""
		if m.s.Relay != 0 {
			port = strconv.Itoa(m.s.Relay)
		}
		if err := m.Host.Tell([]string{"set", "--relay-server-port=" + port}); err != nil {
			m.why = err.Error()
			return
		}
		m.relay = m.s.Relay
	}
	if time.Since(m.locked) > time.Minute {
		m.locked = time.Now()
		if b, err := m.Host.Lock(); err == nil {
			if l, ok := readLock(b); ok {
				m.lock = l
			}
		}
	}
	m.files = ""
	if err := m.Host.Receive(m.s.Files); err != nil {
		m.files = err.Error()
	}
}

// Tick keeps it as it should be. It's called every few seconds.
func (m *Manager) Tick() {
	m.mu.Lock()
	defer m.mu.Unlock()
	was := m.why
	m.follow()
	if err := m.keep(); err != nil && m.why == "" {
		m.why = err.Error()
	}
	if m.why != "" && m.why != was {
		m.Log("Tailscale: " + m.why)
	}
}
