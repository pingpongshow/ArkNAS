package manage

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"arrayinspect/internal/access"
	"arrayinspect/internal/api"
	"arrayinspect/internal/logview"
	"arrayinspect/internal/rest"
)

// Line is one that a program wrote in the server's log.
type Line = logview.Line

// parts are what can be chosen.
var parts = map[string][]string{
	"all": nil, "kernel": {"-k"},
	"storage": {"-u", "arknas-storage"}, "pages": {"-u", "arknas-manager", "-u", "arknas-web"},
	"sharing": {"-u", "smbd", "-u", "nfs-server", "-u", "nfs-mountd", "-u", "avahi-daemon", "-u", "wsdd*"},
	"docker":  {"-u", "arknas-docker"}, "vms": {"-u", "arknas-vms"}, "network": {"-u", "systemd-networkd", "-u", "systemd-resolved"},
	"signs": {"-t", "sshd", "-t", "sshd-session", "-t", "login", "-t", "systemd-logind", "-t", "su", "-t", "sudo"},
}

// lately asks for lines of the present run, or of one that "-b" names. It's replaced in tests.
var lately = func(ctx context.Context, args ...string) ([]Line, error) {
	if !slices.Contains(args, "-b") {
		args = append([]string{"-b"}, args...)
	}
	c := exec.CommandContext(ctx, "journalctl", append([]string{"-q", "--no-pager", "-o", "json", "--output-fields=MESSAGE,PRIORITY,SYSLOG_IDENTIFIER,_COMM,_PID,SYSLOG_PID,_SYSTEMD_UNIT"}, args...)...)
	p, err := c.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := c.Start(); err != nil {
		return nil, fmt.Errorf("the log can't be read: %w", err)
	}
	out := []Line{}
	r := bufio.NewScanner(p)
	r.Buffer(nil, 1<<20)
	for r.Scan() {
		if l, ok := line(r.Bytes()); ok {
			out = append(out, l)
		}
	}
	c.Wait() // it also says 1 if there is nothing
	return out, nil
}

func line(b []byte) (l Line, ok bool) {
	var x struct {
		At      string `json:"__REALTIME_TIMESTAMP"`
		Message any    `json:"MESSAGE"` // a list of bytes if it isn't plain text
		Level   string `json:"PRIORITY"`
		Name    string `json:"SYSLOG_IDENTIFIER"`
		Program string `json:"_COMM"`
		PID     string `json:"_PID"`
		Told    string `json:"SYSLOG_PID"` // by a program that writes for others
		Unit    string `json:"_SYSTEMD_UNIT"`
	}
	if json.Unmarshal(b, &x) != nil {
		return l, false
	}
	n, _ := strconv.ParseInt(x.At, 10, 64)
	l = Line{Time: time.UnixMicro(n).UTC(), Level: 6, From: x.Name, Unit: x.Unit}
	if l.PID, _ = strconv.Atoi(x.Told); l.PID == 0 {
		l.PID, _ = strconv.Atoi(x.PID)
	}
	if v, err := strconv.Atoi(x.Level); err == nil {
		l.Level = v
	}
	if l.From == "" {
		l.From = x.Program
	}
	switch m := x.Message.(type) {
	case string:
		l.Text = m
	case []any:
		t := make([]byte, 0, len(m))
		for _, c := range m {
			if f, ok := c.(float64); ok {
				t = append(t, byte(f))
			}
		}
		l.Text = string(t)
	}
	l.Text = logview.Clean(l.Text)
	return l, true
}

func (s *Server) logs(_ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
	v := q.URL.Query()
	of := v.Get("of")
	if of == "" {
		of = "all"
	}
	args, ok := parts[of]
	if !ok {
		return nil, rest.Invalid("there is no part %q", of)
	}
	n, f := linesOf(v.Get("lines")), v.Get("find")
	if len(f) > 200 {
		return nil, rest.Invalid("this text is too long to look for")
	}
	if run := v.Get("run"); run != "" && run != s.Start {
		return s.earlier(run, of, f, v.Get("bad") == "1", n)
	}
	args = append(slices.Clone(args), "-n", strconv.Itoa(n))
	if v.Get("bad") == "1" {
		args = append(args, "-p", "4")
	}
	if f != "" {
		args = append(args, "--case-sensitive=no", "--grep="+regexp.QuoteMeta(f))
	}
	ctx, done := context.WithTimeout(q.Context(), 20*time.Second)
	defer done()
	return lately(ctx, args...)
}

// Veil replaces what nobody else should know. The same name always gets the same number, so
// that a helper can still follow it.
type Veil struct {
	words *regexp.Regexp
	nr    map[string]string
}

var (
	address  = regexp.MustCompile(`(?i)\b\d{1,3}(\.\d{1,3}){3}\b|\b(?:[0-9a-f]{2}[:-]){5}[0-9a-f]{2}\b|(?:\b[0-9a-f]{1,4})?(?:::?[0-9a-f]{1,4}){2,}(?:::)?|\b[0-9a-f]{1,4}::`)
	times    = regexp.MustCompile(`^\d{1,2}:\d{2}(:\d{2})?$`)
	links    = regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*://[^\s"'<>]+|[^\s"'<>@=:]+@[^\s"'<>]+`)
	places   = regexp.MustCompile(`(^|[^\w/.])(/[^\s"',;:)\]]+)`)
	known    = regexp.MustCompile(`^/(dev/(nmd\d+(p\d)?|sd[a-z]+\d*|nvme\d+n\d+(p\d+)?|md\d+)|mnt(/(user0?|disk\d+))?|usr/\S*|run/arknas\S*|proc/\S*|sys/(class|block|bus|module)\S*|etc/arknas(/[a-z-]+\.toml)?|array|pools|shares|mover|drives|docker|vms)/?$`)
	quotes   = regexp.MustCompile(`"[^"\n]*"|“[^”\n]*”|'[^'\n]{2,}'`)
	ids      = regexp.MustCompile(`(?i)\b[0-9a-f]{8}-[0-9a-f-]{27}\b|\b[0-9a-f]{12,}\b|\b[A-Za-z0-9_+/-]{28,}={0,2}`)
	pathLike = regexp.MustCompile(`(?i)\b[^\s/"']+\.(mkv|mp4|avi|mov|mp3|flac|jpe?g|png|heic|gif|pdf|docx?|xlsx?|pptx?|txt|zip|rar|7z|iso|img|qcow2|vmdk|key|pem|crt|pst|csv|sql|db|bak)\b`)
)

// NewVeil hides these names wherever they stand as a word.
func NewVeil(names []string) *Veil {
	v := &Veil{nr: map[string]string{}}
	slices.SortFunc(names, func(a, b string) int { return len(b) - len(a) })
	var l []string
	for _, n := range names {
		if n = strings.TrimSpace(n); n != "" {
			l = append(l, regexp.QuoteMeta(n))
		}
	}
	if len(l) > 0 {
		v.words = regexp.MustCompile(`(?i)(^|[^\p{L}\p{N}])(` + strings.Join(slices.Compact(l), "|") + `)($|[^\p{L}\p{N}])`)
	}
	return v
}

func (v *Veil) call(kind, s string) string {
	k := kind + strings.ToLower(s)
	if v.nr[k] == "" {
		v.nr[k] = fmt.Sprintf("[%s %d]", kind, len(v.nr)+1)
	}
	return v.nr[k]
}

// Names hides only the names.
func (v *Veil) Names(s string) string {
	if v.words == nil {
		return s
	}
	for range 3 { // neighbours share the sign between them
		s = v.words.ReplaceAllStringFunc(s, func(m string) string {
			g := v.words.FindStringSubmatch(m)
			return g[1] + v.call("name", g[2]) + g[3]
		})
	}
	return s
}

// Hide makes a line safe to show to others.
func (v *Veil) Hide(s string) string {
	s = links.ReplaceAllString(s, "[address]")
	s = places.ReplaceAllStringFunc(s, func(m string) string {
		g := places.FindStringSubmatch(m)
		if known.MatchString(g[2]) && !strings.Contains(g[2], "..") {
			return m
		}
		return g[1] + v.call("path", g[2])
	})
	s = v.Names(s)
	s = quotes.ReplaceAllString(s, "[text]")
	s = ids.ReplaceAllStringFunc(s, func(m string) string { return v.call("id", m) })
	s = pathLike.ReplaceAllStringFunc(s, func(m string) string { return v.call("file", m) })
	return address.ReplaceAllStringFunc(s, func(m string) string {
		if times.MatchString(m) {
			return m
		}
		return v.call("address", m)
	})
}

func (s *Server) report(w http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
	ctx, done := context.WithTimeout(q.Context(), time.Minute)
	defer done()
	var b strings.Builder
	p := func(f string, a ...any) { fmt.Fprintf(&b, f+"\n", a...) }
	var storage []byte
	var shares api.Shares
	var pools []api.Pool
	var people api.People
	var drives []api.Drive
	for path, to := range map[string]any{"/array/diagnostics": &storage, "/shares": &shares, "/pools": &pools, "/users": &people, "/drives": &drives} {
		if err := s.api.Do("GET", path, nil, to); err != nil && path != "/array/diagnostics" {
			// Without the names nothing could be hidden.
			return nil, rest.Fail(http.StatusBadGateway, "failed", "the storage service doesn't answer, so names can't be taken out of the report. \"arknas diagnostics\" on the server's own screen may still work")
		}
	}
	names := []string{}
	if n := s.Host.Name(); n != "arknas" { // every server is called that at first, and so are its programs
		names = append(names, n)
	}
	for _, x := range shares.Shares {
		names = append(names, x.Name)
	}
	for _, x := range pools {
		names = append(names, x.Name)
	}
	for _, x := range people.Users {
		names = append(names, x.Name)
	}
	for _, x := range drives {
		names = append(names, x.ID)
		if i := strings.LastIndexAny(x.ID, "_ "); i > 0 {
			names = append(names, x.ID[i+1:]) // the serial number alone
		}
	}
	boxes, err1 := s.Docker.Look(ctx, "")
	for _, x := range boxes.Apps {
		names = append(names, x.Name, x.Stack)
	}
	for _, x := range boxes.Stacks {
		names = append(names, x.Name)
	}
	machines, err2 := s.VMs.Look()
	for _, x := range machines.Machines {
		names = append(names, x.Name)
	}
	for _, n := range s.Docker.Settings().Networks {
		names = append(names, n.Name)
	}
	if s.Backups != nil {
		k := s.Backups.View()
		for _, x := range k.Jobs {
			names = append(names, x.Name)
		}
		for _, x := range k.Sets {
			names = append(names, x.Name)
		}
		for _, x := range k.Places {
			names = append(names, x.Name)
		}
	}
	if s.VPN != nil {
		for _, x := range s.VPN.View().Devices {
			names = append(names, x.Name)
		}
	}
	v := NewVeil(names)

	x, err := s.Host.System(s.Version)
	if err != nil {
		return nil, err
	}
	p("ArkNAS report, %s", time.Now().UTC().Format(time.RFC3339))
	p("version %s, Linux %s, up for %s", x.Version, x.Kernel, x.Now.Sub(x.Booted).Round(time.Minute))
	p("board: %s %s, BIOS %s (%s)", x.Board.Maker, x.Board.Model, x.Board.BIOS, x.Board.BIOSDate)
	p("processor: %s, %d cores, %d threads", x.CPU.Model, x.CPU.Cores, x.CPU.Threads)
	p("memory: %d MB, %d MB free", x.Memory.Total>>20, x.Memory.Available>>20)
	if n, err := s.Network.Look(); err == nil {
		p("\nnetwork: %d connections set up, %d addresses, trying: %v. %s", len(n.Config.Links), len(n.Addresses), n.Trying, v.Hide(n.Problem))
		for _, c := range n.Cards {
			p("card %s: %s, plugged in: %v, %d Mbit/s", c.Name, c.Model, c.Plug, c.Mbit)
		}
		for i, l := range n.Config.Links {
			p("connection %d: %d cards %s, bridge: %v, packets: %d, IPv4: %s, IPv6: %s, %d VLANs", i+1, len(l.Cards), l.Bond, l.Bridge, l.MTU, l.At.Mode4, l.At.Mode6, len(l.VLANs))
		}
	}
	p("\nshares: %d, pools: %d, users: %d", len(shares.Shares), len(pools), len(people.Users))
	for _, x := range pools {
		p("pool %s: %s, %s %s, %d drives, %d missing, encrypted: %v. %s %s", v.call("name", x.Name), x.State, x.Filesystem, x.Profile, len(x.Drives), len(x.Missing), x.Encrypted, v.Hide(x.Why), v.Hide(x.Trouble))
	}
	p("\nDocker: %s. %s %s", boxes.State, v.Hide(boxes.Why), fault(v, err1))
	for _, x := range boxes.Apps {
		p("container %s: %s, %s. %s", v.call("name", x.Name), x.State, v.Hide(x.Status), v.Hide(x.Why))
	}
	for _, x := range boxes.Stacks {
		p("group %s: %s. %s", v.call("name", x.Name), x.State, v.Hide(x.Why))
	}
	p("\nvirtual machines: %s. %s %s", machines.State, v.Hide(machines.Why), fault(v, err2))
	for _, x := range machines.Machines {
		p("machine %s: %s, %s, %d MB, %d processors, %d disks, %d devices. %s", v.call("name", x.Name), x.OS, x.State, x.Memory, x.CPUs, len(x.Disks), x.PCI, v.Hide(x.Why))
	}
	p("\nnotices:")
	for i, n := range s.Notices.View().Notices {
		if i < 60 {
			p("%s %s, lasts: %v: %s. %s", n.Time.UTC().Format(time.RFC3339), n.Level, n.Lasts, v.Hide(n.Title), v.Hide(n.Text))
		}
	}
	// Only our own programs' lines. Others could name anything, in any form.
	p("\nlog:")
	ls, _ := lately(ctx, "-n", "400", "-u", "arknas-*")
	for _, l := range ls {
		if strings.HasPrefix(l.From, "arknas-") || l.From == "systemd" {
			p("%s %d %s: %s", l.Time.Format(time.RFC3339), l.Level, l.From, v.Hide(l.Text))
		}
	}
	p("\n%s", v.Names(string(storage)))
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Write([]byte(b.String()))
	return nil, nil
}

func fault(v *Veil, err error) string {
	if err == nil {
		return ""
	}
	return v.Hide(err.Error())
}
