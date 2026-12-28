package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"arrayinspect/internal/bundle"
)

const (
	// Usual is where new versions are, if the owner gives no address: ArkNAS's releases on GitHub.
	Usual = "https://github.com/pingpongshow/ArkNAS/releases"
	// UsualLog has what is new in each of them.
	UsualLog = "https://api.github.com/repos/pingpongshow/ArkNAS/releases?per_page=20"
)

// Release is what is new in a version. It isn't signed, so it's only shown.
type Release struct {
	Version string    `json:"version"`
	At      time.Time `json:"at"`
	Text    string    `json:"text"`
}

var (
	named    = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.+~-]{0,60}$`)
	buildRow = regexp.MustCompile(`^Build [0-9]+\.\s*`)
)

// newest finds the newest release. What it says there about itself isn't signed, and only
// leads to the update file. That begins with the signed description, so just that is read.
func (m *Manager) newest(ctx context.Context, from string) (f *Found, file string, err error) {
	r, err := m.get(ctx, from, "latest/download/"+bundle.ManifestName)
	if err != nil {
		return nil, "", err
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	r.Body.Close()
	if err != nil {
		return nil, "", err
	}
	var x bundle.Manifest
	if json.Unmarshal(b, &x) != nil || !named.MatchString(x.Version) || x.Build <= 0 {
		return nil, "", errors.New("the newest release can't be read")
	}
	if c, err := m.copies(ctx); err == nil && x.Build <= c.Running.Build {
		return nil, "", nil // the update file isn't asked for each day
	}
	file = fmt.Sprintf("download/v%s/arknas-%s-%d.update", x.Version, x.Version, x.Build)
	if r, err = m.get(ctx, from, file); err != nil {
		return nil, "", err
	}
	defer r.Body.Close()
	t, err := m.Trust()
	if err != nil {
		return nil, "", err
	}
	u, err := bundle.NewReader(r.Body, t)
	if err != nil {
		return nil, "", fmt.Errorf("the newest release can't be trusted: %w", err)
	}
	if u.Manifest.Version != x.Version || u.Manifest.Build != x.Build {
		return nil, "", errors.New("the newest release isn't what it says")
	}
	return found(u.Manifest), file, nil
}

// Log is what is new in the last versions, newest first. It's asked for at most once an hour,
// and not at all with an address of the owner's own.
func (m *Manager) Log(ctx context.Context) ([]Release, error) {
	if m.Releases == "" || m.From() != m.Releases {
		return []Release{}, nil
	}
	m.logs.Lock()
	defer m.logs.Unlock()
	if m.log != nil && m.now().Sub(m.logAt) < time.Hour {
		return m.log, nil
	}
	l, err := m.fetchLog(ctx)
	if err != nil {
		if m.log != nil {
			return m.log, nil
		}
		return nil, fmt.Errorf("the change log can't be loaded: %w", err)
	}
	m.log, m.logAt = l, m.now()
	return l, nil
}

func (m *Manager) fetchLog(ctx context.Context) ([]Release, error) {
	ctx, stop := context.WithTimeout(ctx, 15*time.Second)
	defer stop()
	q, err := http.NewRequestWithContext(ctx, "GET", m.LogAt, nil)
	if err != nil {
		return nil, err
	}
	r, err := m.Client.Do(q)
	if err != nil {
		return nil, errors.New("GitHub can't be reached")
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub said %s", r.Status)
	}
	var all []struct {
		Tag   string    `json:"tag_name"`
		At    time.Time `json:"published_at"`
		Text  string    `json:"body"`
		Pre   bool      `json:"prerelease"`
		Draft bool      `json:"draft"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&all); err != nil {
		return nil, errors.New("what GitHub said can't be read")
	}
	l := []Release{}
	for _, x := range all {
		if v := strings.TrimPrefix(x.Tag, "v"); !x.Pre && !x.Draft && named.MatchString(v) {
			l = append(l, Release{v, x.At, news(x.Text)})
		}
	}
	return l, nil
}

// news leaves out what is only for people who download a release by hand.
func news(s string) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
	if i := strings.Index("\n"+s, "\n## Downloads"); i >= 0 {
		s = s[:max(0, i-1)]
	}
	s = strings.TrimSpace(buildRow.ReplaceAllString(s, ""))
	return strings.TrimSpace(strings.TrimPrefix(s, "## What changed\n"))
}
