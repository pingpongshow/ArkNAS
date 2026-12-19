// Package ddns keeps names such as home.duckdns.org pointing at the address that the home
// network has on the internet, which the provider of the line may change at any time.
//
// Every few minutes the public address is asked of several services. Only when they agree
// and it differs from what a name was given, the name's provider is told. Nothing is
// written on the boot stick for that: after a start, each name is told once again.
package ddns

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/BurntSushi/toml"
)

// Providers are those that names can be with.
var Providers = []string{"duckdns", "cloudflare", "noip", "dynu", "desec", "dyndns2"}

// Name is one name to keep up to date.
type Name struct {
	Name     string `toml:"name" json:"name"`                     // such as "home.duckdns.org"
	Provider string `toml:"provider" json:"provider"`             // one of Providers
	User     string `toml:"user,omitempty" json:"user,omitempty"` // for No-IP, Dynu and dyndns2
	Token    string `toml:"token,omitempty" json:"token,omitempty"`
	URL      string `toml:"url,omitempty" json:"url,omitempty"` // for dyndns2: its update address
	IPv6     bool   `toml:"ipv6,omitempty" json:"ipv6"`         // also the IPv6 address
}

// Settings are all names.
type Settings struct {
	Schema int    `toml:"schema" json:"-"`
	On     bool   `toml:"on" json:"on"`
	Names  []Name `toml:"name" json:"names"`
}

// Seen is what is shown of a name. The token never leaves the server.
type Seen struct {
	Name
	Token   bool      `json:"token"`
	IP4     string    `json:"ip4,omitempty"` // what the provider was told last
	IP6     string    `json:"ip6,omitempty"`
	Updated time.Time `json:"updated,omitzero"`
	Why     string    `json:"why,omitempty"` // why the last try failed
	Fails   int       `json:"fails,omitempty"`
}

// View is the whole page.
type View struct {
	On      bool      `json:"on"`
	Names   []Seen    `json:"names"`
	IP4     string    `json:"ip4,omitempty"` // the public addresses, as they were last
	IP6     string    `json:"ip6,omitempty"`
	Checked time.Time `json:"checked,omitzero"`
	Why     string    `json:"why,omitempty"` // why they couldn't be found out
}

// Every is how often the public address is looked at.
const Every = 5 * time.Minute

// refresh is how often a name is told also without a change, so that free names don't expire.
const refresh = 7 * 24 * time.Hour

// Manager looks after the names.
type Manager struct {
	File    string
	Persist func() error
	Log     func(string)
	Now     func() time.Time
	// Ask finds out the public address, for "tcp4" or "tcp6". It's replaced in tests.
	Ask func(ctx context.Context, network string) (netip.Addr, error)
	// HTTP is for the providers. Bases replaces their addresses in tests.
	HTTP  *http.Client
	Bases map[string]string

	mu      sync.Mutex
	s       Settings
	state   map[string]*state // by name
	ip4     netip.Addr
	ip6     netip.Addr
	checked time.Time
	why     string
	next    time.Time
	busy    sync.Mutex
}

type state struct {
	ip4, ip6 netip.Addr
	updated  time.Time
	why      string
	fails    int
}

func (m *Manager) now() time.Time {
	if m.Now == nil {
		return time.Now()
	}
	return m.Now()
}

// Load reads the settings.
func (m *Manager) Load() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.state = map[string]*state{}
	m.s = Settings{Schema: 1}
	b, err := os.ReadFile(m.File)
	if os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	var s Settings
	if _, err := toml.Decode(string(b), &s); err != nil || s.Schema != 1 {
		return fmt.Errorf("%s can't be read", m.File) // it may show a token
	}
	m.s = s
	return nil
}

var host = regexp.MustCompile(`^(?i)([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)

func (n *Name) clean() error {
	n.Name = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(n.Name), "."))
	n.User, n.Token, n.URL = strings.TrimSpace(n.User), strings.TrimSpace(n.Token), strings.TrimSpace(n.URL)
	if !host.MatchString(n.Name) {
		return fmt.Errorf("%q isn't a name on the internet, such as home.duckdns.org", n.Name)
	}
	if !slices.Contains(Providers, n.Provider) {
		return fmt.Errorf("%q isn't a provider that is known here", n.Provider)
	}
	if n.Token == "" {
		return fmt.Errorf("%s needs its token or password", n.Name)
	}
	switch n.Provider {
	case "duckdns":
		if !strings.HasSuffix(n.Name, ".duckdns.org") || strings.Count(n.Name, ".") != 2 {
			return fmt.Errorf("a name at DuckDNS looks like home.duckdns.org, not %s", n.Name)
		}
	case "noip", "dynu":
		if n.User == "" {
			return fmt.Errorf("%s needs the user name", n.Name)
		}
	case "dyndns2":
		u, err := url.Parse(n.URL)
		if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
			return fmt.Errorf("the update address of %s has to begin with https://, such as https://example.com/nic/update", n.Name)
		}
		if n.User == "" {
			return fmt.Errorf("%s needs the user name", n.Name)
		}
	}
	if n.Provider != "dyndns2" {
		n.URL = ""
	}
	return nil
}

// Set changes the settings. A token that is left empty stays as it was for the same name.
func (m *Manager) Set(s Settings) error {
	m.mu.Lock()
	old := m.s
	m.mu.Unlock()
	seen := map[string]bool{}
	for i := range s.Names {
		n := &s.Names[i]
		if n.Token == "" {
			if j := slices.IndexFunc(old.Names, func(o Name) bool {
				return strings.EqualFold(o.Name, strings.TrimSpace(n.Name)) && o.Provider == n.Provider
			}); j >= 0 {
				n.Token = old.Names[j].Token
			}
		}
		if err := n.clean(); err != nil {
			return err
		}
		if seen[n.Name] {
			return fmt.Errorf("%s is there twice", n.Name)
		}
		seen[n.Name] = true
	}
	if len(s.Names) > 20 {
		return errors.New("at most 20 names")
	}
	s.Schema = 1
	var b bytes.Buffer
	if err := toml.NewEncoder(&b).Encode(s); err != nil {
		return err
	}
	if err := os.WriteFile(m.File+".new", b.Bytes(), 0o600); err != nil {
		return err
	}
	if err := os.Rename(m.File+".new", m.File); err != nil {
		return err
	}
	if m.Persist != nil {
		if err := m.Persist(); err != nil {
			return err
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, n := range s.Names { // what changed is told anew
		if i := slices.IndexFunc(old.Names, func(o Name) bool { return o.Name == n.Name }); i < 0 || old.Names[i] != n {
			delete(m.state, n.Name)
		}
	}
	m.s, m.next = s, time.Time{}
	return nil
}

// Settings are as they are now, with tokens.
func (m *Manager) Settings() Settings {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.copied()
}

// Credentials are the token and user of a provider, for other uses of the same account,
// such as certificates. The first name with that provider gives them.
func (m *Manager) Credentials(provider string) (user, token string, ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, n := range m.s.Names {
		if n.Provider == provider {
			return n.User, n.Token, true
		}
	}
	return "", "", false
}

// View is for the page.
func (m *Manager) View() View {
	m.mu.Lock()
	defer m.mu.Unlock()
	v := View{On: m.s.On, Names: []Seen{}, Checked: m.checked, Why: m.why}
	if m.ip4.IsValid() {
		v.IP4 = m.ip4.String()
	}
	if m.ip6.IsValid() {
		v.IP6 = m.ip6.String()
	}
	for _, n := range m.s.Names {
		x := Seen{Name: n, Token: n.Token != ""}
		x.Name.Token = ""
		if st := m.state[n.Name]; st != nil {
			x.Updated, x.Why, x.Fails = st.updated, st.why, st.fails
			if st.ip4.IsValid() {
				x.IP4 = st.ip4.String()
			}
			if st.ip6.IsValid() {
				x.IP6 = st.ip6.String()
			}
		}
		v.Names = append(v.Names, x)
	}
	return v
}

// Problem is a name that couldn't be updated several times in a row.
type Problem struct{ Name, Why string }

// Problems are names whose provider refused or didn't answer 3 times in a row.
func (m *Manager) Problems() []Problem {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Problem
	if !m.s.On {
		return nil
	}
	for _, n := range m.s.Names {
		if st := m.state[n.Name]; st != nil && st.fails >= 3 {
			out = append(out, Problem{n.Name, st.why})
		}
	}
	return out
}

// Tick looks at the address when that is due. It doesn't wait.
func (m *Manager) Tick() {
	m.mu.Lock()
	due := m.s.On && len(m.s.Names) > 0 && !m.now().Before(m.next)
	m.mu.Unlock()
	if !due || !m.busy.TryLock() {
		return
	}
	go func() {
		defer m.busy.Unlock()
		ctx, done := context.WithTimeout(context.Background(), 2*time.Minute)
		defer done()
		m.Run(ctx, false)
	}()
}

// Again looks at once, and tells every name, also if nothing changed.
func (m *Manager) Again(ctx context.Context) {
	m.busy.Lock()
	defer m.busy.Unlock()
	m.Run(ctx, true)
}

// Run finds out the address and tells the names that need it.
func (m *Manager) Run(ctx context.Context, all bool) {
	m.mu.Lock()
	s := m.copied()
	m.next = m.now().Add(Every)
	m.mu.Unlock()
	if !s.On || len(s.Names) == 0 {
		return
	}
	six := slices.ContainsFunc(s.Names, func(n Name) bool { return n.IPv6 })
	ask := m.Ask
	if ask == nil {
		ask = Public
	}
	ip4, err4 := ask(ctx, "tcp4")
	var ip6 netip.Addr
	var err6 error
	if six {
		ip6, err6 = ask(ctx, "tcp6")
	}
	now := m.now()
	m.mu.Lock()
	m.checked, m.why = now, ""
	switch {
	case err4 != nil && (!six || err6 != nil):
		m.why = err4.Error()
	case err4 != nil:
		m.why = "IPv4: " + err4.Error()
	case six && err6 != nil:
		m.why = "IPv6: " + err6.Error()
	}
	if err4 == nil {
		m.ip4 = ip4
	}
	if err6 == nil && six {
		m.ip6 = ip6
	}
	m.mu.Unlock()
	if err4 != nil && (!six || err6 != nil) {
		return
	}
	for _, n := range s.Names {
		want4, want6 := ip4, netip.Addr{}
		if n.IPv6 {
			want6 = ip6
		}
		m.mu.Lock()
		st := m.state[n.Name]
		if st == nil {
			st = &state{}
			m.state[n.Name] = st
		}
		due := all || st.updated.IsZero() || now.Sub(st.updated) > refresh || st.fails > 0 ||
			want4.IsValid() && want4 != st.ip4 || want6.IsValid() && want6 != st.ip6
		m.mu.Unlock()
		if !due || !want4.IsValid() && !want6.IsValid() {
			continue
		}
		err := m.tell(ctx, n, want4, want6)
		m.mu.Lock()
		if err != nil {
			st.why, st.fails = err.Error(), st.fails+1
			if st.fails == 3 && m.Log != nil {
				m.Log(fmt.Sprintf("dynamic DNS: %s can't be updated: %v", n.Name, err))
			}
		} else {
			if m.Log != nil && (want4 != st.ip4 || want6 != st.ip6) {
				m.Log(fmt.Sprintf("dynamic DNS: %s now leads to %s", n.Name, both(want4, want6)))
			}
			st.ip4, st.ip6, st.updated, st.why, st.fails = want4, want6, now, "", 0
		}
		m.mu.Unlock()
	}
}

// copied is Settings with the lock held.
func (m *Manager) copied() Settings {
	s := m.s
	s.Names = slices.Clone(s.Names)
	return s
}

func both(a, b netip.Addr) string {
	var l []string
	for _, x := range []netip.Addr{a, b} {
		if x.IsValid() {
			l = append(l, x.String())
		}
	}
	return strings.Join(l, " and ")
}

func (m *Manager) base(provider, usual string) string {
	if b, ok := m.Bases[provider]; ok {
		return b
	}
	return usual
}

func (m *Manager) client() *http.Client {
	if m.HTTP != nil {
		return m.HTTP
	}
	return &http.Client{Timeout: 30 * time.Second}
}

const agent = "ArkNAS-DDNS/1.0"

// tell gives the provider the addresses.
func (m *Manager) tell(ctx context.Context, n Name, ip4, ip6 netip.Addr) error {
	switch n.Provider {
	case "duckdns":
		q := url.Values{"domains": {strings.TrimSuffix(n.Name, ".duckdns.org")}, "token": {n.Token}}
		if ip4.IsValid() {
			q.Set("ip", ip4.String())
		}
		if ip6.IsValid() {
			q.Set("ipv6", ip6.String())
		}
		b, err := m.get(ctx, m.base("duckdns", "https://www.duckdns.org/update")+"?"+q.Encode(), "", "")
		if err != nil {
			return err
		}
		if strings.TrimSpace(b) != "OK" {
			return errors.New("DuckDNS refused it. Look at the name and the token")
		}
		return nil
	case "cloudflare":
		return m.cloudflare(ctx, n, ip4, ip6)
	case "desec":
		q := url.Values{"hostname": {n.Name}}
		q.Set("myipv4", "no")
		q.Set("myipv6", "no")
		if ip4.IsValid() {
			q.Set("myipv4", ip4.String())
		}
		if ip6.IsValid() {
			q.Set("myipv6", ip6.String())
		}
		b, err := m.get(ctx, m.base("desec", "https://update.dedyn.io/")+"?"+q.Encode(), n.Name, n.Token)
		if err != nil {
			return err
		}
		return answer("deSEC", b)
	default: // dyndns2: No-IP, Dynu and others
		at := map[string]string{"noip": m.base("noip", "https://dynupdate.no-ip.com/nic/update"), "dynu": m.base("dynu", "https://api.dynu.com/nic/update")}[n.Provider]
		if n.Provider == "dyndns2" {
			at = n.URL
		}
		q := url.Values{"hostname": {n.Name}}
		if ip4.IsValid() {
			q.Set("myip", ip4.String())
		}
		if ip6.IsValid() {
			q.Set("myipv6", ip6.String())
		}
		b, err := m.get(ctx, at+"?"+q.Encode(), n.User, n.Token)
		if err != nil {
			return err
		}
		return answer(map[string]string{"noip": "No-IP", "dynu": "Dynu"}[n.Provider], b)
	}
}

// answer reads what a dyndns2 server says.
func answer(who, b string) error {
	if who == "" {
		who = "The provider"
	}
	w, _, _ := strings.Cut(strings.TrimSpace(b), " ")
	switch strings.ToLower(w) {
	case "good", "nochg":
		return nil
	case "badauth", "!donator":
		return fmt.Errorf("%s refused the user name or password", who)
	case "nohost", "notfqdn":
		return fmt.Errorf("%s doesn't know this name in your account", who)
	case "abuse":
		return fmt.Errorf("%s blocked this name for too many updates", who)
	case "911", "dnserr":
		return fmt.Errorf("%s has a problem of its own. It's tried again", who)
	}
	return fmt.Errorf("%s answered %q", who, cut(b))
}

func cut(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 80 {
		s = s[:80] + "…"
	}
	return s
}

func (m *Manager) get(ctx context.Context, at, user, password string) (string, error) {
	q, err := http.NewRequestWithContext(ctx, "GET", at, nil)
	if err != nil {
		return "", err
	}
	q.Header.Set("User-Agent", agent)
	if user != "" || password != "" {
		q.SetBasicAuth(user, password)
	}
	r, err := m.client().Do(q)
	if err != nil {
		return "", plainly(err)
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(r.Body, 4096))
	if r.StatusCode == http.StatusUnauthorized || r.StatusCode == http.StatusForbidden {
		return "", errors.New("the provider refused the user name, password or token")
	}
	if r.StatusCode >= 300 {
		if len(b) > 0 && r.StatusCode < 500 {
			return string(b), nil // dyndns2 servers say why in the text
		}
		return "", fmt.Errorf("the provider answered %s", r.Status)
	}
	return string(b), nil
}

// plainly takes the address with the token out of an error.
func plainly(err error) error {
	var u *url.Error
	if errors.As(err, &u) {
		return fmt.Errorf("the provider can't be reached: %v", u.Err)
	}
	return err
}

// ---- Cloudflare

func (m *Manager) cloudflare(ctx context.Context, n Name, ip4, ip6 netip.Addr) error {
	api := m.base("cloudflare", "https://api.cloudflare.com/client/v4")
	var zone string
	labels := strings.Split(n.Name, ".")
	for i := 0; i < len(labels)-1 && zone == ""; i++ {
		var z struct {
			Result []struct{ ID string } `json:"result"`
		}
		if err := m.cf(ctx, n.Token, "GET", api+"/zones?name="+url.QueryEscape(strings.Join(labels[i:], ".")), nil, &z); err != nil {
			return err
		}
		if len(z.Result) > 0 {
			zone = z.Result[0].ID
		}
	}
	if zone == "" {
		return errors.New("Cloudflare has no zone for this name that the token may change")
	}
	for _, x := range []struct {
		kind string
		ip   netip.Addr
	}{{"A", ip4}, {"AAAA", ip6}} {
		if !x.ip.IsValid() {
			continue
		}
		var rs struct {
			Result []struct {
				ID      string `json:"id"`
				Content string `json:"content"`
			} `json:"result"`
		}
		if err := m.cf(ctx, n.Token, "GET", fmt.Sprintf("%s/zones/%s/dns_records?type=%s&name=%s", api, zone, x.kind, url.QueryEscape(n.Name)), nil, &rs); err != nil {
			return err
		}
		body := map[string]any{"type": x.kind, "name": n.Name, "content": x.ip.String(), "ttl": 1}
		switch {
		case len(rs.Result) == 0:
			body["proxied"] = false
			if err := m.cf(ctx, n.Token, "POST", fmt.Sprintf("%s/zones/%s/dns_records", api, zone), body, nil); err != nil {
				return err
			}
		case rs.Result[0].Content != x.ip.String():
			if err := m.cf(ctx, n.Token, "PATCH", fmt.Sprintf("%s/zones/%s/dns_records/%s", api, zone, rs.Result[0].ID), map[string]any{"content": x.ip.String()}, nil); err != nil {
				return err
			}
		}
	}
	return nil
}

func (m *Manager) cf(ctx context.Context, token, method, at string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, _ := json.Marshal(in)
		body = bytes.NewReader(b)
	}
	q, err := http.NewRequestWithContext(ctx, method, at, body)
	if err != nil {
		return err
	}
	q.Header.Set("Authorization", "Bearer "+token)
	q.Header.Set("Content-Type", "application/json")
	q.Header.Set("User-Agent", agent)
	r, err := m.client().Do(q)
	if err != nil {
		return plainly(err)
	}
	defer r.Body.Close()
	var x struct {
		Success bool `json:"success"`
		Errors  []struct {
			Message string `json:"message"`
		} `json:"errors"`
		Result json.RawMessage `json:"result"`
	}
	b, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err := json.Unmarshal(b, &x); err != nil {
		return fmt.Errorf("Cloudflare answered %s", r.Status)
	}
	if !x.Success {
		if len(x.Errors) > 0 {
			return fmt.Errorf("Cloudflare: %s", x.Errors[0].Message)
		}
		return fmt.Errorf("Cloudflare answered %s", r.Status)
	}
	if out != nil {
		return json.Unmarshal(b, out)
	}
	return nil
}

// ---- the public address

// Sources tell the address from which they are asked, as plain text.
var Sources = map[string][]string{
	"tcp4": {"https://api.ipify.org", "https://ipv4.icanhazip.com", "https://checkip.amazonaws.com", "https://v4.ident.me"},
	"tcp6": {"https://api6.ipify.org", "https://ipv6.icanhazip.com", "https://v6.ident.me"},
}

// Public asks the sources, over IPv4 or IPv6, and takes an address that two of them agree on.
func Public(ctx context.Context, network string) (netip.Addr, error) {
	d := &net.Dialer{Timeout: 10 * time.Second}
	c := &http.Client{Timeout: 15 * time.Second, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) { return d.DialContext(ctx, network, addr) },
	}}
	return agree(ctx, Sources[network], network == "tcp6", func(ctx context.Context, at string) (string, error) {
		q, _ := http.NewRequestWithContext(ctx, "GET", at, nil)
		q.Header.Set("User-Agent", agent)
		r, err := c.Do(q)
		if err != nil {
			return "", err
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(r.Body, 100))
		return string(b), nil
	})
}

// agree asks the sources one by one until two of them give the same public address.
func agree(ctx context.Context, sources []string, six bool, ask func(context.Context, string) (string, error)) (netip.Addr, error) {
	got := map[netip.Addr]int{}
	answered := 0
	for _, s := range sources {
		t, err := ask(ctx, s)
		if err != nil {
			continue
		}
		a, err := netip.ParseAddr(strings.TrimSpace(t))
		if err != nil || a.Is4() == six || !a.IsGlobalUnicast() || a.IsPrivate() {
			continue
		}
		answered++
		if got[a]++; got[a] == 2 {
			return a.Unmap(), nil
		}
	}
	if six && answered == 0 {
		return netip.Addr{}, errors.New("this server has no IPv6 address on the internet")
	}
	if answered < 2 {
		return netip.Addr{}, errors.New("the public address can't be found out: the services that tell it don't answer")
	}
	return netip.Addr{}, errors.New("the services that tell the public address don't agree")
}
