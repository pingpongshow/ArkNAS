package vm

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Windows has no drivers for the fast kinds of virtual hardware. Their makers offer them as a
// disc. We load it only when somebody asks for it.

// Driver is one version of that disc.
type Driver struct {
	// Version is such as "0.1.285-1" at the makers, and "0.1.285" here, as the file is called, or
	// "" if its name doesn't say it.
	Version string `json:"version"`
	File    string `json:"file,omitempty"`
	Bytes   int64  `json:"bytes,omitempty"`
	From    string `json:"from,omitempty"` // where it's loaded from
}

// Drivers are those that are there.
type Drivers struct {
	Here []Driver `json:"here"`          // the newest first
	Use  string   `json:"use,omitempty"` // the file that new Windows machines get
}

// Depot is where their makers offer them.
type Depot struct {
	Base string
	HTTP *http.Client
}

// DriverDepot is the one of the virtio-win project.
var DriverDepot = Depot{Base: "https://fedorapeople.org/groups/virt/virtio-win/direct-downloads/"}

var (
	driverFile = regexp.MustCompile(`(?i)^virtio-win(?:-(\d+(?:\.\d+)+)(?:-\d+)?)?\.iso$`)
	driverDir  = regexp.MustCompile(`href="(?:[^"]*/)?virtio-win-(\d+(?:\.\d+)+)-(\d+)/"`)
	driverLink = regexp.MustCompile(`(?i)virtio-win-(\d+(?:\.\d+)+)(?:-(\d+))?(?:/|\.iso)`)
	goodDriver = regexp.MustCompile(`^\d+(\.\d+)+-\d+$`)
)

// newer compares versions such as 0.1.285.
func newer(a, b string) int {
	x, y := strings.FieldsFunc(a, func(r rune) bool { return r == '.' || r == '-' }), strings.FieldsFunc(b, func(r rune) bool { return r == '.' || r == '-' })
	for i := range max(len(x), len(y)) {
		var p, q int
		if i < len(x) {
			p, _ = strconv.Atoi(x[i])
		}
		if i < len(y) {
			q, _ = strconv.Atoi(y[i])
		}
		if p != q {
			return cmp.Compare(p, q)
		}
	}
	return 0
}

// Drivers looks for them in the folder with discs.
func (m *Manager) Drivers() Drivers {
	s, out := m.Settings(), Drivers{Here: []Driver{}}
	if m.Store == nil {
		return out
	}
	for name, n := range m.Store.List(s.Discs) {
		if x := driverFile.FindStringSubmatch(name); x != nil {
			out.Here = append(out.Here, Driver{Version: x[1], File: filepath.Join(s.Discs, name), Bytes: n})
		}
	}
	slices.SortFunc(out.Here, func(a, b Driver) int { return cmp.Or(newer(b.Version, a.Version), strings.Compare(a.File, b.File)) })
	if s.Drivers != "" && m.Store.There(s.Drivers) {
		out.Use = s.Drivers
	} else if len(out.Here) > 0 {
		out.Use = out.Here[0].File
	}
	return out
}

// Fresh is a usual machine for a system, with what the settings say about new ones.
func (m *Manager) Fresh(key string) (Machine, error) {
	if name, ok := strings.CutPrefix(key, "template:"); ok {
		for _, t := range m.Templates() {
			if t.Name == name {
				return t.Machine, nil
			}
		}
		return Machine{}, errors.New("there is no such template")
	}
	x := New(key)
	for i := range x.Links {
		x.Links[i].To = cmp.Or(m.Settings().Network, nat)
	}
	if slices.Contains([]string{"windows11", "windows10", "windowsserver"}, x.System) { // the others don't know them
		if d := m.Drivers().Use; d != "" {
			x.Disks = append(x.Disks, Disk{File: d, Kind: "disc", Bus: "sata", Format: "raw"})
		}
	}
	return x, nil
}

// ask asks the makers, at a path below Base or at a whole address. It stays with HTTPS, also
// where the makers send it on to plain HTTP, since the discs aren't signed.
func (d Depot) ask(ctx context.Context, method, path string) (*http.Response, error) {
	if !strings.HasPrefix(d.Base, "https://") {
		return nil, errors.New("it isn't known where the drivers come from")
	}
	at := path
	if !strings.HasPrefix(path, "https://") {
		at = d.Base + path
	}
	q, err := http.NewRequestWithContext(ctx, method, at, nil)
	if err != nil {
		return nil, err
	}
	c := http.DefaultClient
	if d.HTTP != nil {
		c = d.HTTP
	}
	safe := *c
	safe.CheckRedirect = func(q *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("it's sent on too often")
		}
		if q.URL.Scheme == "http" {
			q.URL.Scheme = "https"
			if q.URL.Port() == "80" {
				q.URL.Host = q.URL.Hostname()
			}
		}
		if q.URL.Scheme != "https" {
			return fmt.Errorf("it's sent on to %s", q.URL.Redacted())
		}
		return nil
	}
	r, err := safe.Do(q)
	if err != nil {
		return nil, fmt.Errorf("the makers of the drivers can't be reached: %w", err)
	}
	if r.Request.URL.Scheme != "https" {
		r.Body.Close()
		return nil, errors.New("the makers of the drivers can't be reached with HTTPS")
	}
	if r.StatusCode != http.StatusOK {
		r.Body.Close()
		return nil, fmt.Errorf("the makers of the drivers don't have it at %s: %s", r.Request.URL, r.Status)
	}
	return r, nil
}

func (d Depot) head(ctx context.Context, path, version string) (Driver, error) {
	r, err := d.ask(ctx, "HEAD", path)
	if err != nil {
		return Driver{}, err
	}
	r.Body.Close()
	at := r.Request.URL.String() // after it was sent on
	if x := driverLink.FindStringSubmatch(at); x != nil && version == "" {
		version = x[1]
		if x[2] != "" {
			version += "-" + x[2]
		}
	}
	return Driver{Version: version, Bytes: max(0, r.ContentLength), From: at}, nil
}

// Newest is the one that the makers recommend.
func (d Depot) Newest(ctx context.Context) (Driver, error) {
	return d.head(ctx, "stable-virtio/virtio-win.iso", "")
}

// Older lists all others, the newest first. Their sizes aren't known yet.
func (d Depot) Older(ctx context.Context) ([]Driver, error) {
	r, err := d.ask(ctx, "GET", "archive-virtio/")
	if err != nil {
		return nil, err
	}
	defer r.Body.Close()
	b, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	out := []Driver{}
	for _, x := range driverDir.FindAllStringSubmatch(string(b), -1) {
		if v := x[1] + "-" + x[2]; !slices.ContainsFunc(out, func(o Driver) bool { return o.Version == v }) {
			out = append(out, Driver{Version: v})
		}
	}
	slices.SortFunc(out, func(a, b Driver) int { return newer(b.Version, a.Version) })
	return out, nil
}

// One is a certain version, such as "0.1.271-1".
func (d Depot) One(ctx context.Context, version string) (Driver, error) {
	if !goodDriver.MatchString(version) {
		return Driver{}, fmt.Errorf("%q isn't a version", version)
	}
	short, _, _ := strings.Cut(version, "-")
	return d.head(ctx, "archive-virtio/virtio-win-"+version+"/virtio-win-"+short+".iso", version)
}

// GetDrivers loads one into the folder with discs. Its version is empty for the one that the
// makers recommend.
func (m *Manager) GetDrivers(ctx context.Context, version string, step func(text string, done, total int64)) error {
	if m.Store == nil {
		return errors.New("this isn't possible here")
	}
	d := m.Depot
	x, err := d.Newest(ctx)
	if version != "" {
		x, err = d.One(ctx, version)
	}
	if err != nil {
		return err
	}
	dir := m.Settings().Discs
	if ok, why := m.ready(dir); !ok {
		return fmt.Errorf("%s can't be used: %s", dir, why)
	}
	name := "virtio-win.iso"
	if short, _, _ := strings.Cut(x.Version, "-"); short != "" { // as the makers call the file
		name = "virtio-win-" + short + ".iso"
	}
	to := filepath.Join(dir, name)
	if m.Store.There(to) {
		return fmt.Errorf("%s is there already", to)
	}
	r, err := d.ask(ctx, "GET", x.From)
	if err != nil {
		return err
	}
	defer r.Body.Close()
	w := &disc{r: io.LimitReader(r.Body, 4<<30), step: func(n int64) { step("loading "+name, n, x.Bytes) }}
	if err := m.Store.Write(ctx, to, w); err != nil {
		return err
	}
	if !w.ok || x.Bytes > 0 && w.n != x.Bytes {
		m.Store.Drop(to)
		return errors.New("what was loaded isn't a complete disc, so it was removed again")
	}
	return nil
}

// disc counts what goes through, and looks for the mark that each disc has at the same place.
type disc struct {
	r    io.Reader
	n    int64
	mark []byte
	ok   bool
	step func(int64)
	last int64
}

const markAt = 16*2048 + 1

func (d *disc) Read(b []byte) (int, error) {
	n, err := d.r.Read(b)
	for i := range b[:n] {
		if at := d.n + int64(i); at >= markAt && at < markAt+5 {
			d.mark = append(d.mark, b[i])
		} else if at >= markAt+5 {
			break
		}
	}
	d.n += int64(n)
	d.ok = string(d.mark) == "CD001"
	if d.n-d.last > 1<<20 {
		d.last = d.n
		d.step(d.n)
	}
	return n, err
}
