// Package docker looks after containers: those that were set up on the server's pages, and
// groups of them that are described in Compose files. It keeps the descriptions, so that
// Docker's own storage can be thrown away at any time, and it starts nothing whose files
// aren't there yet.
package docker

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Socket is where Docker listens.
const Socket = "/run/docker.sock"

// Engine talks to Docker in its own language.
type Engine struct {
	http *http.Client
}

// Dial doesn't connect yet.
func Dial(socket string) *Engine {
	return &Engine{&http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}}}
}

// Fault is Docker's refusal.
type Fault struct {
	Status int
	Text   string
}

func (f *Fault) Error() string { return f.Text }

// Missing reports whether the thing isn't there.
func Missing(err error) bool {
	var f *Fault
	return errors.As(err, &f) && f.Status == http.StatusNotFound
}

func (e *Engine) open(ctx context.Context, method, path string, in any, h map[string]string) (*http.Response, error) {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(b)
	}
	q, err := http.NewRequestWithContext(ctx, method, "http://docker/v1.43"+path, body)
	if err != nil {
		return nil, err
	}
	if in != nil {
		q.Header.Set("Content-Type", "application/json")
	}
	for k, v := range h {
		q.Header.Set(k, v)
	}
	r, err := e.http.Do(q)
	if err != nil {
		return nil, fmt.Errorf("Docker doesn't answer: %w", err)
	}
	if r.StatusCode >= 400 {
		defer r.Body.Close()
		var p struct{ Message string }
		b, _ := io.ReadAll(io.LimitReader(r.Body, 1<<16))
		if json.Unmarshal(b, &p) != nil || p.Message == "" {
			p.Message = r.Status
		}
		return nil, &Fault{r.StatusCode, p.Message}
	}
	return r, nil
}

// do sends a request, and reads the answer into out unless that's nil.
func (e *Engine) do(ctx context.Context, method, path string, in, out any) error {
	r, err := e.open(ctx, method, path, in, nil)
	if err != nil {
		return err
	}
	defer r.Body.Close()
	if out == nil {
		io.Copy(io.Discard, r.Body)
		return nil
	}
	return json.NewDecoder(r.Body).Decode(out)
}

// Ping reports whether Docker answers.
func (e *Engine) Ping(ctx context.Context) error {
	r, err := e.open(ctx, "GET", "/_ping", nil, nil)
	if err == nil {
		r.Body.Close()
	}
	return err
}

// Box is a container in Docker's list.
type Box struct {
	ID      string `json:"Id"`
	Names   []string
	Image   string
	ImageID string
	Created int64
	State   string // created, running, paused, restarting, removing, exited or dead
	Status  string
	Labels  map[string]string
	Ports   []struct {
		IP                      string
		PrivatePort, PublicPort int
		Type                    string
	}
	Mounts []struct {
		Type, Name, Source, Destination string
		RW                              bool
	}
	NetworkSettings struct {
		Networks map[string]struct{ IPAddress, MacAddress string }
	}
	HostConfig struct{ NetworkMode string }
}

// Name is without the slash that Docker puts in front.
func (b Box) Name() string {
	if len(b.Names) == 0 {
		return b.ID[:min(12, len(b.ID))]
	}
	return strings.TrimPrefix(b.Names[0], "/")
}

// Boxes lists all containers.
func (e *Engine) Boxes(ctx context.Context) (out []Box, err error) {
	err = e.do(ctx, "GET", "/containers/json?all=1", nil, &out)
	return out, err
}

// Inner is what Docker knows about one container.
type Inner struct {
	ID      string `json:"Id"`
	Name    string
	Image   string
	Created time.Time
	State   struct {
		Status                string
		Running, Paused       bool
		OOMKilled, Restarting bool
		ExitCode              int
		Error                 string
		StartedAt, FinishedAt time.Time
		Health                *struct{ Status string }
	}
	Config struct {
		Image      string
		Labels     map[string]string
		Tty        bool
		StopSignal string
		Env        []string
	}
	HostConfig struct {
		PidsLimit      *int64
		RestartPolicy  struct{ Name string }
		Runtime        string
		DeviceRequests []DeviceRequest
		Devices        []HostDevice
		PortBindings   map[string][]Binding
	}
}

// Inspect looks at one container, by name or number.
func (e *Engine) Inspect(ctx context.Context, name string) (out Inner, err error) {
	err = e.do(ctx, "GET", "/containers/"+url.PathEscape(name)+"/json", nil, &out)
	return out, err
}

// Create makes a container. It isn't started.
func (e *Engine) Create(ctx context.Context, name string, body any) (string, error) {
	var out struct {
		ID string `json:"Id"`
	}
	err := e.do(ctx, "POST", "/containers/create?name="+url.QueryEscape(name), body, &out)
	return out.ID, err
}

func (e *Engine) act(ctx context.Context, name, what string) error {
	return e.do(ctx, "POST", "/containers/"+url.PathEscape(name)+"/"+what, nil, nil)
}

func (e *Engine) Start(ctx context.Context, name string) error   { return e.act(ctx, name, "start") }
func (e *Engine) Pause(ctx context.Context, name string) error   { return e.act(ctx, name, "pause") }
func (e *Engine) Unpause(ctx context.Context, name string) error { return e.act(ctx, name, "unpause") }

// Stop asks a container to end, and ends it by force after some seconds.
func (e *Engine) Stop(ctx context.Context, name string, seconds int) error {
	return e.act(ctx, name, fmt.Sprintf("stop?t=%d", seconds))
}

func (e *Engine) Rename(ctx context.Context, name, to string) error {
	return e.act(ctx, name, "rename?name="+url.QueryEscape(to))
}

// Remove removes a container that has ended, with the storage that Docker made only for it.
func (e *Engine) Remove(ctx context.Context, name string, force bool) error {
	return e.do(ctx, "DELETE", fmt.Sprintf("/containers/%s?v=1&force=%t", url.PathEscape(name), force), nil, nil)
}

// Image is one on the server.
type Image struct {
	ID          string `json:"Id"`
	RepoTags    []string
	RepoDigests []string
	Size        int64
	Created     int64
	Config      *struct {
		ExposedPorts map[string]struct{}
		Volumes      map[string]struct{}
	}
}

func (e *Engine) Images(ctx context.Context) (out []Image, err error) {
	err = e.do(ctx, "GET", "/images/json", nil, &out)
	return out, err
}

// Image looks at one.
func (e *Engine) Image(ctx context.Context, ref string) (out Image, err error) {
	var x struct {
		ID                    string `json:"Id"`
		RepoTags, RepoDigests []string
		Size                  int64
	}
	err = e.do(ctx, "GET", "/images/"+ref+"/json", nil, &x)
	return Image{ID: x.ID, RepoTags: x.RepoTags, RepoDigests: x.RepoDigests, Size: x.Size}, err
}

func (e *Engine) DropImage(ctx context.Context, ref string) error {
	return e.do(ctx, "DELETE", "/images/"+ref, nil, nil)
}

// split takes a name such as "lscr.io/linuxserver/plex:latest" apart.
func split(ref string) (repo, tag string) {
	if r, d, ok := strings.Cut(ref, "@"); ok {
		return r, d
	}
	if i := strings.LastIndex(ref, ":"); i > strings.LastIndex(ref, "/") {
		return ref[:i], ref[i+1:]
	}
	return ref, "latest"
}

// Pull loads an image. step gets how much of it is there.
func (e *Engine) Pull(ctx context.Context, ref string, step func(text string, done, total int64)) error {
	repo, tag := split(ref)
	r, err := e.open(ctx, "POST", "/images/create?fromImage="+url.QueryEscape(repo)+"&tag="+url.QueryEscape(tag), nil, nil)
	if err != nil {
		return err
	}
	defer r.Body.Close()
	type part struct{ done, total int64 }
	parts := map[string]part{}
	for s := json.NewDecoder(r.Body); ; {
		var l struct {
			ID, Status, Error string
			ProgressDetail    struct{ Current, Total int64 }
		}
		if err := s.Decode(&l); err == io.EOF {
			return nil
		} else if err != nil {
			return fmt.Errorf("loading %s was interrupted: %w", ref, err)
		}
		if l.Error != "" {
			return errors.New(l.Error)
		}
		p := parts[l.ID]
		switch {
		case l.Status == "Downloading":
			p = part{l.ProgressDetail.Current, l.ProgressDetail.Total}
		case l.Status == "Download complete" || l.Status == "Pull complete":
			p.done = p.total
		default:
			continue
		}
		parts[l.ID] = p
		var done, total int64
		for _, p := range parts {
			done, total = done+p.done, total+p.total
		}
		step("Loading "+ref, done, total)
	}
}

// Newest asks where an image comes from which one is the present one there.
func (e *Engine) Newest(ctx context.Context, ref string) (digest string, err error) {
	var out struct{ Descriptor struct{ Digest string } }
	err = e.do(ctx, "GET", "/distribution/"+ref+"/json", nil, &out)
	return out.Descriptor.Digest, err
}

// Limit sets the most processes of a container that exists already. -1 is no limit.
func (e *Engine) Limit(ctx context.Context, name string, most int64) error {
	return e.do(ctx, "POST", "/containers/"+url.PathEscape(name)+"/update", map[string]int64{"PidsLimit": most}, nil)
}

// Net is one of Docker's networks.
type Net struct {
	ID         string `json:"Id"`
	Name       string
	Driver     string
	Internal   bool
	EnableIPv6 bool
	Options    map[string]string
	Labels     map[string]string
	IPAM       struct{ Config []Range }
}

// Range is the addresses of a network.
type Range struct {
	Subnet  string `json:",omitempty"`
	Gateway string `json:",omitempty"`
	IPRange string `json:",omitempty"`
}

func (e *Engine) Nets(ctx context.Context) (out []Net, err error) {
	err = e.do(ctx, "GET", "/networks", nil, &out)
	return out, err
}

func (e *Engine) NewNet(ctx context.Context, body any) error {
	return e.do(ctx, "POST", "/networks/create", body, nil)
}

func (e *Engine) DropNet(ctx context.Context, name string) error {
	return e.do(ctx, "DELETE", "/networks/"+url.PathEscape(name), nil, nil)
}

// Join connects a container with another network.
func (e *Engine) Join(ctx context.Context, net, box, ip string) error {
	b := map[string]any{"Container": box}
	if ip != "" {
		b["EndpointConfig"] = map[string]any{"IPAMConfig": map[string]string{"IPv4Address": ip}}
	}
	return e.do(ctx, "POST", "/networks/"+url.PathEscape(net)+"/connect", b, nil)
}

// Load is what a container uses.
type Load struct {
	CPU     float64 `json:"cpu_percent"`    // of one processor thread
	Share   float64 `json:"server_percent"` // of the server's whole processor
	Memory  int64   `json:"memory_bytes"`
	In, Out int64   `json:"-"`
}

// Use measures a running container. Docker takes about a second for it.
func (e *Engine) Use(ctx context.Context, name string) (l Load, err error) {
	type cpu struct {
		CPUUsage struct {
			Total int64 `json:"total_usage"`
		} `json:"cpu_usage"`
		SystemCPUUsage int64 `json:"system_cpu_usage"`
		OnlineCPUs     int   `json:"online_cpus"`
	}
	var x struct {
		CPU    cpu `json:"cpu_stats"`
		Before cpu `json:"precpu_stats"`
		Memory struct {
			Usage int64
			Stats struct {
				InactiveFile int64 `json:"inactive_file"`
			}
		} `json:"memory_stats"`
	}
	if err = e.do(ctx, "GET", "/containers/"+url.PathEscape(name)+"/stats?stream=false", nil, &x); err != nil {
		return l, err
	}
	l.Memory = max(0, x.Memory.Usage-x.Memory.Stats.InactiveFile)
	if d := x.CPU.SystemCPUUsage - x.Before.SystemCPUUsage; d > 0 {
		l.Share = float64(x.CPU.CPUUsage.Total-x.Before.CPUUsage.Total) / float64(d) * 100
		l.CPU = l.Share * float64(x.CPU.OnlineCPUs)
	}
	return l, nil
}

// Logs copies a container's output to w. With follow it goes on until ctx ends.
func (e *Engine) Logs(ctx context.Context, name string, lines int, follow bool, w io.Writer) error {
	return e.logs(ctx, name, lines, follow, false, w)
}

// ErrMark begins each line that a container wrote to stderr, for LogsMarked.
const ErrMark = "\x1e"

// LogsMarked is Logs, with ErrMark in front of each line that went to stderr. A container
// with a terminal has only one stream, so nothing is marked there.
func (e *Engine) LogsMarked(ctx context.Context, name string, lines int, follow bool, w io.Writer) error {
	return e.logs(ctx, name, lines, follow, true, w)
}

func (e *Engine) logs(ctx context.Context, name string, lines int, follow, mark bool, w io.Writer) error {
	i, err := e.Inspect(ctx, name)
	if err != nil {
		return err
	}
	r, err := e.open(ctx, "GET", fmt.Sprintf("/containers/%s/logs?stdout=1&stderr=1&timestamps=1&tail=%d&follow=%t", url.PathEscape(name), lines, follow), nil, nil)
	if err != nil {
		return err
	}
	defer r.Body.Close()
	if i.Config.Tty {
		_, err = io.Copy(w, r.Body)
	} else {
		err = plain(w, r.Body, mark)
	}
	if ctx.Err() != nil {
		return nil
	}
	return err
}

// plain takes out the eight bytes that Docker puts in front of each piece, if a container
// has no terminal. With mark, lines of stderr get ErrMark in front.
func plain(w io.Writer, r io.Reader, mark bool) error {
	in := bufio.NewReader(r)
	var h [8]byte
	begins := [3]bool{true, true, true} // whether the next piece of a stream begins a line
	for {
		if _, err := io.ReadFull(in, h[:]); err == io.EOF {
			return nil
		} else if err != nil {
			return err
		}
		n := int64(h[4])<<24 | int64(h[5])<<16 | int64(h[6])<<8 | int64(h[7])
		if !mark || h[0] != 2 || n > 1<<24 {
			if _, err := io.CopyN(w, in, n); err != nil {
				return err
			}
			continue
		}
		b := make([]byte, n)
		if _, err := io.ReadFull(in, b); err != nil {
			return err
		}
		var out []byte
		for len(b) > 0 {
			if begins[2] {
				out = append(out, ErrMark...)
			}
			i := bytes.IndexByte(b, '\n')
			if i < 0 {
				out, b, begins[2] = append(out, b...), nil, false
				break
			}
			out, b, begins[2] = append(out, b[:i+1]...), b[i+1:], true
		}
		if _, err := w.Write(out); err != nil {
			return err
		}
	}
}

// Happened is something that Docker tells about a container.
type Happened struct {
	Action string
	Actor  struct {
		ID         string
		Attributes map[string]string
	}
	TimeNano int64 `json:"timeNano"`
}

// Events calls f for everything that happens to containers, until ctx or Docker ends.
func (e *Engine) Events(ctx context.Context, f func(Happened)) error {
	r, err := e.open(ctx, "GET", "/events?filters="+url.QueryEscape(`{"type":["container"]}`), nil, nil)
	if err != nil {
		return err
	}
	defer r.Body.Close()
	for s := json.NewDecoder(r.Body); ; {
		var h Happened
		if err := s.Decode(&h); err != nil {
			return err
		}
		f(h)
	}
}

// same reports whether an image on the server is the one with this digest.
func same(i Image, digest string) bool {
	return slices.ContainsFunc(i.RepoDigests, func(d string) bool { return strings.HasSuffix(d, "@"+digest) })
}
