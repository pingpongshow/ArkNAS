package extra

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/BurntSushi/toml"

	"arrayinspect/internal/bundle"
	"arrayinspect/internal/update"
)

// Offer is a package that can be had for a kernel. The list of them isn't signed, but each
// package is, so a wrong list can only hide some.
type Offer struct {
	Version string   `json:"version"`
	Kind    string   `json:"kind"` // "open" or "closed" modules
	File    string   `json:"file"`
	Size    int64    `json:"size"`
	Devices []string `json:"devices,omitempty"` // the cards that it knows, such as "2b85"
	Stable  bool     `json:"stable,omitempty"`  // its makers recommend it
}

func (o Offer) knows(cards []string) bool {
	return len(cards) == 0 || len(o.Devices) == 0 || slices.ContainsFunc(cards, func(c string) bool { return slices.Contains(o.Devices, c) })
}

// Newest is the choice of whatever is newest. Without a choice, it's what is recommended.
const Newest = "newest"

// OfferOf describes a package's file for the list.
func OfferOf(p bundle.Package, file string) Offer {
	return Offer{p.Version, p.Kind, file, p.Size, p.Devices, p.Stable}
}

// Newest first.
func sorted(l []Offer) []Offer {
	slices.SortStableFunc(l, func(a, b Offer) int {
		if c := compare(b.Version, a.Version); c != 0 {
			return c
		}
		return strings.Compare(b.Kind, a.Kind) // open ones first
	})
	return l
}

func compare(a, b string) int {
	x, y := strings.Split(a, "."), strings.Split(b, ".")
	for i := range max(len(x), len(y)) {
		var n, m int
		if i < len(x) {
			n, _ = strconv.Atoi(x[i])
		}
		if i < len(y) {
			m, _ = strconv.Atoi(y[i])
		}
		if n != m {
			return n - m
		}
	}
	return 0
}

// fits says whether a version is one of those chosen: "580" are all that begin with it.
func fits(version, choice string) bool {
	return choice == "" || choice == Newest || version == choice || strings.HasPrefix(version, choice+".")
}

// pick finds the best package for these cards. Without a choice, that's the newest of those
// that their makers recommend, and if none of them knows the card, the newest one that does.
func pick(l []Offer, choice string, cards []string) (Offer, error) {
	if choice == "" {
		if some := slices.DeleteFunc(slices.Clone(l), func(o Offer) bool { return !o.Stable || !o.knows(cards) }); len(some) > 0 {
			return some[0], nil
		}
	}
	if choice == Newest {
		choice = ""
	}
	some := false
	for _, o := range l { // newest first
		if !fits(o.Version, choice) {
			continue
		}
		some = true
		if o.knows(cards) {
			return o, nil
		}
	}
	switch {
	case some && choice != "":
		return Offer{}, fmt.Errorf("version %s doesn't know this card. Choose another one", choice)
	case some:
		return Offer{}, errors.New("none of the packages for this version of ArkNAS knows this card")
	case choice != "":
		return Offer{}, fmt.Errorf("version %s isn't there for this version of ArkNAS. Choose another one", choice)
	}
	return Offer{}, errors.New("there is no package for this version of ArkNAS yet")
}

// Usual is where ArkNAS's own packages are: the files of one release of a public project.
const Usual = "https://github.com/pingpongshow/arknas-plugins/releases/download"

// From is the owner's own address for updates, or the usual one if none is set. The usual address
// for updates of the system itself leads to another project, which has no packages.
func From(system func() string) func() string {
	return func() string {
		if own := system(); own != update.Usual {
			return cmp.Or(own, Usual)
		}
		return Usual
	}
}

type settings struct {
	Version string `toml:"version"` // "" for what is recommended
	Auto    bool   `toml:"auto"`
}

// Load reads which version was chosen.
func (m *Manager) Load() error {
	var x settings
	if _, err := toml.DecodeFile(m.File, &x); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("the settings for %s can't be used: %w", m.What, err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if chosen.MatchString(x.Version) {
		m.choice = x.Version
	}
	m.auto = x.Auto
	return nil
}

var chosen = regexp.MustCompile(`^(newest|[0-9]{1,4}(\.[0-9]{1,4}){0,3})?$`)

// Choose sets which versions may be fetched: "" for the recommended ones, "newest", "580" for
// all of them, or one such as "580.95.05". With auto, newer ones are fetched by themselves.
func (m *Manager) Choose(version string, auto bool) error {
	if !chosen.MatchString(version) {
		return errors.New("a version is a number such as 580 or 580.95.05")
	}
	b, err := toml.Marshal(settings{version, auto})
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := os.WriteFile(m.File+".new", b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(m.File+".new", m.File); err != nil {
		return err
	}
	m.choice, m.auto = version, auto
	return m.Persist()
}

var errNothing = errors.New("there is no package for this version of ArkNAS yet")

func (m *Manager) get(ctx context.Context, file string) (*http.Response, error) {
	from := m.From()
	if from == "" {
		return nil, errors.New("there is no address for updates. Install the package from a file")
	}
	q, err := http.NewRequestWithContext(ctx, "GET", strings.TrimRight(from, "/")+"/packages/"+file, nil)
	if err != nil {
		return nil, err
	}
	r, err := m.Client.Do(q)
	if err != nil {
		return nil, err
	}
	if r.StatusCode != http.StatusOK {
		r.Body.Close()
		if r.StatusCode == http.StatusNotFound {
			return nil, errNothing
		}
		return nil, fmt.Errorf("the place with the packages answers %s", r.Status)
	}
	return r, nil
}

var plainFile = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,150}\.pkg$`)

func (m *Manager) offers(ctx context.Context, kernel string) ([]Offer, error) {
	ctx, end := context.WithTimeout(ctx, time.Minute)
	defer end()
	r, err := m.get(ctx, m.Name+"-"+kernel+".json")
	if err != nil {
		return nil, err
	}
	defer r.Body.Close()
	var l []Offer
	if err := json.NewDecoder(io.LimitReader(r.Body, 8<<20)).Decode(&l); err != nil {
		return nil, errors.New("the list of packages can't be read")
	}
	l = slices.DeleteFunc(l, func(o Offer) bool {
		return !plainFile.MatchString(o.File) || !chosen.MatchString(o.Version) || o.Version == "" || o.Version == Newest
	})
	if len(l) == 0 {
		return nil, errNothing
	}
	return sorted(l), nil
}

// Look gets the list for the running system.
func (m *Manager) Look(ctx context.Context) error {
	l, err := m.offers(ctx, m.Host.Kernel())
	m.mu.Lock()
	defer m.mu.Unlock()
	m.asked = time.Now()
	if err == nil {
		m.list = l
	}
	return err
}

// Fetch gets the one that fits to the running system from the address for updates.
func (m *Manager) Fetch(ctx context.Context) error { return m.fetch(ctx, m.Host.Kernel()) }

func (m *Manager) fetch(ctx context.Context, kernel string) error {
	l, err := m.offers(ctx, kernel)
	if err != nil {
		return err
	}
	m.mu.Lock()
	if kernel == m.Host.Kernel() {
		m.list, m.asked = l, time.Now()
	}
	choice := m.choice
	m.mu.Unlock()
	o, err := pick(l, choice, m.Host.Cards())
	if err != nil {
		return err
	}
	r, err := m.get(ctx, o.File)
	if err != nil {
		return err
	}
	defer r.Body.Close()
	return m.install(r.Body, kernel)
}

// Prepare gets the package for a system that was installed and starts next, so that
// containers have their card right after the restart.
func (m *Manager) Prepare(ctx context.Context, kernel string) {
	if kernel == "" || kernel == m.Host.Kernel() {
		return
	}
	m.mu.Lock()
	if m.seen == nil {
		m.mu.Unlock()
		return
	}
	m.ahead = &Ahead{Kernel: kernel, State: "working"}
	m.mu.Unlock()
	f, err := m.file(kernel)
	if err == nil {
		if _, e := os.Stat(f); e != nil {
			err = m.fetch(ctx, kernel)
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ahead.State = "ready"
	if err != nil {
		m.ahead.State, m.ahead.Why = "failed", err.Error()
		if m.Log != nil {
			m.Log(m.What + " after the update: " + err.Error())
		}
	}
}

// keep deletes packages for other kernels than these two. An older system that is still on
// the boot stick can be started again, and gets its package anew then.
func (m *Manager) keep(dir string, kernels ...string) {
	l, _ := filepath.Glob(filepath.Join(dir, m.Name+"-*.pkg"))
	for _, f := range l {
		if !slices.ContainsFunc(kernels, func(k string) bool { return filepath.Base(f) == m.Name+"-"+k+".pkg" }) {
			os.Remove(f)
		}
	}
}
