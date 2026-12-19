package docker

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Found is what an image says about itself.
type Found struct {
	Image   string     `json:"image"`
	Here    bool       `json:"here"`  // it's on the server already
	Bytes   int64      `json:"bytes"` // to load, or on the drive if it's here
	Title   string     `json:"title,omitempty"`
	About   string     `json:"about,omitempty"`
	Page    string     `json:"page,omitempty"`
	Version string     `json:"version,omitempty"`
	User    string     `json:"user,omitempty"` // as whom it runs
	Ports   []Port     `json:"ports"`
	Folders []Folder   `json:"folders"`
	Vars    []Variable `json:"variables"`
}

// nature is the part of an image's own description that we use.
type nature struct {
	User         string
	ExposedPorts map[string]struct{}
	Volumes      map[string]struct{}
	Env          []string
	Labels       map[string]string
}

// dull are variables that the image needs itself, so that nobody has to look at them.
var dull = regexp.MustCompile(`^(PATH|HOME|LANG|LANGUAGE|LC_.*|TERM|SHELL|PWD|HOSTNAME|PS1|DEBIAN_FRONTEND|LD_.*|GPG_KEY.*|S6_.*|VIRTUAL_ENV|JAVA_.*|GOPATH|GOROOT|GOTOOLCHAIN|PYTHON.*|PIP_.*|NODE_ENV|NODE_VERSION|YARN_.*|NPM_.*|PHP_.*|PHPIZE_DEPS|LSIO_.*|XDG_.*|.*_VERSION|.*_SHA(256|512|1)?|.*_DOWNLOAD_URL|.*_DIGEST)$`)

func (n nature) found(ref, name, data string) Found {
	f := Found{Image: ref, User: n.User, Ports: []Port{}, Folders: []Folder{}, Vars: []Variable{}}
	l := func(k string) string { return n.Labels["org.opencontainers.image."+k] }
	short := func(s string) string {
		if r := []rune(prose(s)); len(r) > 400 {
			return string(r[:400]) + " …"
		}
		return prose(s)
	}
	f.Title, f.About, f.Version = short(l("title")), short(l("description")), short(l("version"))
	f.Page = cmp.Or(page(l("documentation")), page(l("url")), page(l("source")))
	for _, k := range slices.Sorted(maps.Keys(n.ExposedPorts)) {
		p, proto, _ := strings.Cut(k, "/")
		a, b, err := ports(p)
		if err != nil || b-a > 20 {
			continue
		}
		for i := a; i <= b; i++ {
			f.Ports = append(f.Ports, Port{Outside: i, Inside: i, Protocol: cmp.Or(proto, "tcp")})
		}
	}
	slices.SortStableFunc(f.Ports, func(a, b Port) int { return cmp.Compare(a.Inside, b.Inside) })
	seen := map[string]bool{}
	for _, k := range slices.Sorted(maps.Keys(n.Volumes)) {
		if len(n.Volumes) == 1 { // as everybody does it: appdata/name is its folder
			f.Folders = append(f.Folders, Folder{Outside: path.Join(data, name), Inside: path.Clean("/" + k)})
			break
		}
		b := cmp.Or(strings.Trim(path.Base(path.Clean("/"+k)), "/"), "files")
		if seen[b] {
			b = strings.ReplaceAll(strings.Trim(path.Clean(k), "/"), "/", "-")
		}
		seen[b] = true
		f.Folders = append(f.Folders, Folder{Outside: path.Join(data, name, b), Inside: path.Clean("/" + k)})
	}
	for _, e := range n.Env {
		if k, v, _ := strings.Cut(e, "="); k != "" && !dull.MatchString(k) {
			f.Vars = append(f.Vars, Variable{Name: k, Value: v, Secret: Secretly(k), Help: Help{Usual: v}})
		}
	}
	return f
}

// LookUp asks what an image says about itself: here, if it's on the server, and otherwise
// where it comes from. It isn't loaded for that. name is the container's, for its folders.
func (m *Manager) LookUp(ctx context.Context, ref, name string, web *http.Client) (Found, error) {
	ref = strings.TrimSpace(ref)
	if a := (App{Name: "xx", Image: ref, Network: "none", Restart: "never"}); ref == "" || a.Valid() != nil {
		return Found{}, fmt.Errorf("%q can't be the name of an image", ref)
	}
	repo, _ := split(ref)
	if name == "" {
		name = path.Base(repo)
	}
	data := m.Settings().Data
	if m.up() == nil {
		n, size, err := m.Engine.Nature(ctx, ref)
		if err == nil {
			f := n.found(ref, name, data)
			f.Here, f.Bytes = true, size
			return f, nil
		} else if !Missing(err) {
			return Found{}, err
		}
	}
	n, size, err := hub{web: web}.nature(ctx, ref)
	if err != nil {
		return Found{}, err
	}
	f := n.found(ref, name, data)
	f.Bytes = size
	return f, nil
}

// Nature reads an image's own description.
func (e *Engine) Nature(ctx context.Context, ref string) (n nature, size int64, err error) {
	var x struct {
		Size   int64
		Config nature
	}
	err = e.do(ctx, "GET", "/images/"+ref+"/json", nil, &x)
	return x.Config, x.Size, err
}

// hub asks where images come from, without an account.
type hub struct {
	web   *http.Client
	token string
}

// home takes an image's name apart into the server that has it and its name there.
func home(ref string) (host, repo, tag string) {
	repo, tag = split(ref)
	h, rest, ok := strings.Cut(repo, "/")
	if ok && (strings.ContainsAny(h, ".:") || h == "localhost") {
		if h == "docker.io" || h == "index.docker.io" {
			h = "registry-1.docker.io"
			if !strings.Contains(rest, "/") {
				rest = "library/" + rest
			}
		}
		return h, rest, tag
	}
	if !ok {
		repo = "library/" + repo
	}
	return "registry-1.docker.io", repo, tag
}

const (
	list     = "application/vnd.docker.distribution.manifest.list.v2+json"
	index    = "application/vnd.oci.image.index.v1+json"
	one      = "application/vnd.docker.distribution.manifest.v2+json"
	oci      = "application/vnd.oci.image.manifest.v1+json"
	manifest = list + ", " + index + ", " + one + ", " + oci
)

var asked = regexp.MustCompile(`([a-z]+)="([^"]*)"`)

func (r *hub) get(ctx context.Context, at, accept string, out any) error {
	for try := range 2 {
		q, err := http.NewRequestWithContext(ctx, "GET", at, nil)
		if err != nil {
			return err
		}
		q.Header.Set("Accept", accept)
		if r.token != "" {
			q.Header.Set("Authorization", "Bearer "+r.token)
		}
		a, err := r.web.Do(q)
		if err != nil {
			return fmt.Errorf("%s can't be asked: %w", q.URL.Host, plainly(err))
		}
		b, err := io.ReadAll(io.LimitReader(a.Body, 4<<20))
		a.Body.Close()
		if err != nil {
			return err
		}
		switch {
		case a.StatusCode == http.StatusUnauthorized && try == 0:
			if err := r.login(ctx, q.URL, a.Header.Get("WWW-Authenticate")); err != nil {
				return err
			}
			continue
		case a.StatusCode == http.StatusUnauthorized || a.StatusCode == http.StatusForbidden || a.StatusCode == http.StatusNotFound:
			return fmt.Errorf("%s has no such image, or not for everybody", q.URL.Host)
		case a.StatusCode == http.StatusTooManyRequests:
			return fmt.Errorf("%s was asked too often. Try it again later", q.URL.Host)
		case a.StatusCode != http.StatusOK:
			return fmt.Errorf("%s answers %s", q.URL.Host, a.Status)
		}
		if json.Unmarshal(b, out) != nil {
			return fmt.Errorf("%s answers something that isn't known", q.URL.Host)
		}
		return nil
	}
	return errors.New("the image can't be looked up")
}

// plainly leaves out the address, which says nothing to people.
func plainly(err error) error {
	var u *url.Error
	if errors.As(err, &u) {
		return u.Err
	}
	return err
}

// login gets what everybody gets who asks for it.
func (r *hub) login(ctx context.Context, from *url.URL, h string) error {
	m := map[string]string{}
	for _, x := range asked.FindAllStringSubmatch(h, -1) {
		m[x[1]] = x[2]
	}
	u, err := url.Parse(m["realm"])
	if !strings.HasPrefix(h, "Bearer ") || err != nil || u.Host == "" || from.Scheme == "https" && u.Scheme != "https" {
		return fmt.Errorf("%s only answers people with an account", from.Host)
	}
	v := url.Values{"service": {m["service"]}, "scope": {m["scope"]}}
	u.RawQuery = v.Encode()
	var t struct {
		Token  string
		Access string `json:"access_token"`
	}
	x := hub{web: r.web}
	if err := x.get(ctx, u.String(), "application/json", &t); err != nil {
		return err
	}
	if r.token = cmp.Or(t.Token, t.Access); r.token == "" {
		return fmt.Errorf("%s only answers people with an account", from.Host)
	}
	return nil
}

func (r hub) nature(ctx context.Context, ref string) (nature, int64, error) {
	host, repo, tag := home(ref)
	at := "https://" + host + "/v2/" + repo
	var m struct {
		Manifests []struct {
			Digest   string
			Platform struct{ OS, Architecture string }
		}
		Config struct{ Digest string }
		Layers []struct{ Size int64 }
	}
	if err := r.get(ctx, at+"/manifests/"+tag, manifest, &m); err != nil {
		return nature{}, 0, err
	}
	if len(m.Manifests) > 0 {
		i := slices.IndexFunc(m.Manifests, func(x struct {
			Digest   string
			Platform struct{ OS, Architecture string }
		}) bool {
			return x.Platform.OS == "linux" && x.Platform.Architecture == "amd64"
		})
		if i < 0 {
			return nature{}, 0, errors.New("there is no image for this kind of processor")
		}
		d := m.Manifests[i].Digest
		m.Manifests = nil
		if err := r.get(ctx, at+"/manifests/"+d, manifest, &m); err != nil {
			return nature{}, 0, err
		}
	}
	if !strings.HasPrefix(m.Config.Digest, "sha256:") {
		return nature{}, 0, errors.New("the image says nothing about itself")
	}
	var c struct{ Config nature }
	if err := r.get(ctx, at+"/blobs/"+m.Config.Digest, "*/*", &c); err != nil {
		return nature{}, 0, err
	}
	size := int64(0)
	for _, l := range m.Layers {
		size += l.Size
	}
	return c.Config, size, nil
}

// Space is what Docker keeps on its pool.
type Space struct {
	Images     Part `json:"images"`
	Containers Part `json:"containers"` // what they wrote outside of their folders
	Volumes    Part `json:"volumes"`
	Builds     Part `json:"builds"` // what is kept to make images faster the next time
	// At is when Docker added it up, and Busy says that it's doing so again now.
	At   time.Time `json:"at,omitzero"`
	Busy bool      `json:"busy,omitempty"`
}

// Part is one kind of these.
type Part struct {
	Count int   `json:"count"`
	Bytes int64 `json:"bytes"`
	Free  int64 `json:"free"` // of these, what nobody uses
}

// VolumeSeen is a place that Docker itself keeps.
type VolumeSeen struct {
	Name  string   `json:"name"`
	Bytes int64    `json:"bytes"` // -1 if it isn't known
	Stack string   `json:"stack,omitempty"`
	Used  []string `json:"used"`
	// Bare is one that nobody gave a name. It was made together with a container.
	Bare bool `json:"bare"`
}

type usage struct {
	LayersSize int64
	Images     []struct {
		Size, SharedSize int64
		Containers       int
	}
	Containers []struct {
		SizeRw int64
		State  string
	}
	Volumes []struct {
		Name      string
		Labels    map[string]string
		UsageData *struct{ Size, RefCount int64 }
	}
	BuildCache []struct {
		Size  int64
		InUse bool
	}
}

// spaceAge is how old what Docker added up may be before it's added up again, in the
// background, while the last one is shown.
var spaceAge = 2 * time.Minute

// df is what Docker adds up, as it was last: at once if it's there, and then it's added up again
// in the background if it's old. Only the first time, or with fresh, it waits. It's only done
// once at a time. Docker walks through what each container wrote and each of its own places for
// it, which takes minutes with much there.
func (m *Manager) df(ctx context.Context, fresh bool) (u usage, at time.Time, busy bool, err error) {
	m.spaceMu.Lock()
	have := !m.spaceAt.IsZero()
	if have && !fresh {
		u, at = m.spaceU, m.spaceAt
		if time.Since(at) > spaceAge || m.spaceStale {
			m.spaceRun()
		}
		busy = m.spaceOver != nil
		m.spaceMu.Unlock()
		return u, at, busy, nil
	}
	if fresh && m.spaceOver != nil && !m.spaceBegan.After(m.spaceAsked) {
		m.spaceAgain = true // the one that runs began before something changed
	}
	over := m.spaceRun()
	m.spaceMu.Unlock()
	select {
	case <-ctx.Done():
		return u, at, false, ctx.Err()
	case <-over:
	}
	m.spaceMu.Lock()
	defer m.spaceMu.Unlock()
	if m.spaceErr != nil {
		return u, at, false, m.spaceErr
	}
	return m.spaceU, m.spaceAt, m.spaceOver != nil, nil
}

// spaceRun begins to add it up, unless that is being done. It returns what ends when it's done.
// The caller holds spaceMu.
func (m *Manager) spaceRun() chan struct{} {
	if m.spaceOver != nil {
		return m.spaceOver
	}
	over := make(chan struct{})
	m.spaceOver, m.spaceBegan, m.spaceStale = over, time.Now(), false
	go func() {
		for {
			ctx, end := context.WithTimeout(context.Background(), 30*time.Minute)
			var u usage
			err := m.Engine.do(ctx, "GET", "/system/df", nil, &u)
			end()
			m.spaceMu.Lock()
			if m.spaceAgain {
				m.spaceAgain, m.spaceBegan = false, time.Now()
				m.spaceMu.Unlock()
				continue
			}
			if m.spaceErr = err; err == nil {
				m.spaceU, m.spaceAt = u, time.Now()
			}
			m.spaceOver = nil
			m.spaceMu.Unlock()
			close(over)
			return
		}
	}()
	return over
}

// Changed says that what Docker keeps changed, so that it's added up anew.
func (m *Manager) Changed() {
	m.spaceMu.Lock()
	defer m.spaceMu.Unlock()
	m.spaceStale, m.spaceAsked = true, time.Now()
}

// Space adds it up, or says what it was a short while ago. With fresh, it waits for Docker.
func (m *Manager) Space(ctx context.Context, fresh bool) (s Space, err error) {
	u, at, busy, err := m.df(ctx, fresh)
	if err != nil {
		return s, err
	}
	s.At, s.Busy = at, busy
	s.Images = Part{Count: len(u.Images), Bytes: u.LayersSize}
	for _, i := range u.Images {
		if i.Containers <= 0 {
			s.Images.Free += i.Size - max(0, i.SharedSize)
		}
	}
	for _, c := range u.Containers {
		s.Containers.Count++
		s.Containers.Bytes += c.SizeRw
	}
	for _, v := range u.Volumes {
		s.Volumes.Count++
		if v.UsageData != nil && v.UsageData.Size > 0 {
			s.Volumes.Bytes += v.UsageData.Size
			if v.UsageData.RefCount == 0 {
				s.Volumes.Free += v.UsageData.Size
			}
		}
	}
	for _, b := range u.BuildCache {
		s.Builds.Count++
		s.Builds.Bytes += b.Size
		if !b.InUse {
			s.Builds.Free += b.Size
		}
	}
	return s, nil
}

var unnamed = regexp.MustCompile(`^[0-9a-f]{64}$`)

// Volumes lists the places that Docker itself keeps. The list is as it is now, and the sizes
// as they were added up last: adding them up takes long.
func (m *Manager) Volumes(ctx context.Context) ([]VolumeSeen, error) {
	var l struct {
		Volumes []struct {
			Name   string
			Labels map[string]string
		}
	}
	if err := m.Engine.do(ctx, "GET", "/volumes", nil, &l); err != nil {
		return nil, err
	}
	bs, err := m.Engine.Boxes(ctx)
	if err != nil {
		return nil, err
	}
	u, _, _, _ := m.df(ctx, false)
	out := []VolumeSeen{}
	for _, v := range l.Volumes {
		x := VolumeSeen{Name: v.Name, Bytes: -1, Stack: v.Labels[project], Used: []string{}, Bare: unnamed.MatchString(v.Name)}
		for _, o := range u.Volumes {
			if o.Name == v.Name && o.UsageData != nil && o.UsageData.Size >= 0 {
				x.Bytes = o.UsageData.Size
			}
		}
		for _, b := range bs {
			for _, p := range b.Mounts {
				if p.Type == "volume" && p.Name == v.Name {
					x.Used = append(x.Used, b.Name())
				}
			}
		}
		out = append(out, x)
	}
	slices.SortFunc(out, func(a, b VolumeSeen) int { return cmp.Or(cmp.Compare(b.Bytes, a.Bytes), cmp.Compare(a.Name, b.Name)) })
	return out, nil
}

// DropVolume removes one that nobody uses. With "unused", those go that nobody gave a name:
// the others may be wanted again by something that was removed.
func (m *Manager) DropVolume(ctx context.Context, name string) error {
	l, err := m.Volumes(ctx)
	if err != nil {
		return err
	}
	found := false
	var bad []error
	for _, v := range l {
		if v.Name != name && !(name == "unused" && v.Bare && len(v.Used) == 0) {
			continue
		}
		if found = true; len(v.Used) > 0 {
			return errors.New("it's used by " + strings.Join(v.Used, ", "))
		}
		bad = append(bad, m.Engine.do(ctx, "DELETE", "/volumes/"+url.PathEscape(v.Name), nil, nil))
		m.Changed()
	}
	if !found && name != "unused" {
		return fmt.Errorf("there is no place %s", name)
	}
	return errors.Join(bad...)
}

// DropBuilds removes what is only kept to make images faster.
func (m *Manager) DropBuilds(ctx context.Context) error {
	defer m.Changed()
	return m.Engine.do(ctx, "POST", "/build/prune?all="+strconv.FormatBool(true), nil, nil)
}

// Release is Docker's version.
func (e *Engine) Release(ctx context.Context) (string, error) {
	var v struct{ Version string }
	err := e.do(ctx, "GET", "/version", nil, &v)
	return v.Version, err
}
