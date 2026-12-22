// Package journal passes the server's log on to another computer, keeps it in the system folder, and
// takes in what routers, cameras and other devices write about themselves. The usual way to
// do that is called syslog.
package journal

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Settings are what the administrator chooses. Nothing of it is on at first.
type Settings struct {
	// Send is "", "udp" or "tcp", and To is the computer that gets the log.
	Send  string `toml:"send,omitempty" json:"send"`
	To    string `toml:"to,omitempty" json:"to"`
	Port  int    `toml:"port" json:"port"`
	Worst int    `toml:"level" json:"level"` // only lines up to this level are sent, from 0 to 7

	Keep    bool `toml:"keep" json:"keep"`       // writes this server's log to the system folder
	Receive bool `toml:"receive" json:"receive"` // takes the logs of other devices
	Listen  int  `toml:"listen" json:"listen"`   // at this port

	// Runs keeps the log of a run in the system folder when the server is shut down. OnStick
	// writes it there all the time, until a day.
	Runs    bool      `toml:"keep_runs" json:"keep_runs"`
	OnStick bool      `toml:"on_stick,omitempty" json:"on_stick"`
	Until   time.Time `toml:"stick_until,omitempty" json:"stick_until,omitzero"`

	// Logs are kept in the folder "logs" of the system folder. Earlier versions had a share
	// for them; that setting is read and left alone.
	Days int `toml:"days" json:"days"`           // so long
	MB   int `toml:"megabytes" json:"megabytes"` // and so much for each device
}

// Usual are the settings of a new server.
func Usual() Settings {
	return Settings{Port: 514, Worst: 6, Listen: 514, Days: 30, MB: 100, Runs: true, Keep: true}
}

// Device is one whose log is kept.
type Device struct {
	Name  string    `json:"name"` // this server's name, or an address
	Own   bool      `json:"own"`
	Bytes int64     `json:"bytes"`
	Days  int       `json:"days"` // how many files there are
	Last  time.Time `json:"last,omitzero"`
}

// View is everything about it.
type View struct {
	Settings
	Folder  string   `json:"folder,omitempty"` // where the files are
	Devices []Device `json:"devices"`
	Sent    int64    `json:"sent"` // lines since the service was started
	Got     int64    `json:"got"`
	Lost    int64    `json:"lost"`               // those that didn't fit in anywhere
	SendWhy string   `json:"send_why,omitempty"` // why sending doesn't work now
	TakeWhy string   `json:"take_why,omitempty"` // and receiving
	KeepWhy string   `json:"keep_why,omitempty"` // and writing
	// StickWhy is why writing the log of the run doesn't work.
	StickWhy string `json:"stick_why,omitempty"`
}

// writes says whether the log goes to the stick all the time now.
func (s Settings) writes(now time.Time) bool { return s.OnStick && now.Before(s.Until) }

// Folder is where the logs are in the system folder.
const Folder = "logs"

var host = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)

// Valid checks the settings.
func (s Settings) Valid() error {
	if !slices.Contains([]string{"", "udp", "tcp"}, s.Send) {
		return fmt.Errorf("%q isn't a way to send a log", s.Send)
	}
	if _, err := netip.ParseAddr(s.To); s.Send != "" && err != nil && !host.MatchString(s.To) {
		return errors.New("say to which computer the log goes: its name or address")
	}
	for _, p := range []int{s.Port, s.Listen} {
		if p < 1 || p > 65535 {
			return fmt.Errorf("%d isn't a port", p)
		}
	}
	if s.Worst < 0 || s.Worst > 7 {
		return errors.New("the level goes from 0 to 7")
	}
	if s.Days < 1 || s.Days > 3650 || s.MB < 1 || s.MB > 100000 {
		return errors.New("logs can be kept for 1 to 3650 days, with 1 to 100000 MB for each device")
	}
	return nil
}

// Entry is one line of a log.
type Entry struct {
	At       time.Time
	Level    int // from 0, the worst, to 7
	Facility int
	From     string // the program
	PID      string
	Text     string
	cursor   string
	unit     string
}

// parse reads what journalctl writes as JSON.
func parse(b []byte) (e Entry, ok bool) {
	var x struct {
		Cursor   string `json:"__CURSOR"`
		At       string `json:"__REALTIME_TIMESTAMP"`
		Message  any    `json:"MESSAGE"` // a list of bytes if it isn't plain text
		Level    string `json:"PRIORITY"`
		Facility string `json:"SYSLOG_FACILITY"`
		Name     string `json:"SYSLOG_IDENTIFIER"`
		Program  string `json:"_COMM"`
		PID      string `json:"_PID"`
		Unit     string `json:"_SYSTEMD_UNIT"`
		Way      string `json:"_TRANSPORT"`
	}
	if json.Unmarshal(b, &x) != nil {
		return e, false
	}
	us, _ := strconv.ParseInt(x.At, 10, 64)
	e = Entry{At: time.UnixMicro(us), Level: 6, Facility: 3, From: x.Name, PID: x.PID, cursor: x.Cursor}
	if e.unit = x.Unit; x.Way == "kernel" {
		e.unit = "kernel"
	}
	if n, err := strconv.Atoi(x.Level); err == nil && n >= 0 && n < 8 {
		e.Level = n
	}
	if n, err := strconv.Atoi(x.Facility); err == nil && n >= 0 && n < 24 {
		e.Facility = n
	}
	if e.From == "" {
		e.From = x.Program
	}
	switch m := x.Message.(type) {
	case string:
		e.Text = m
	case []any:
		t := make([]byte, 0, len(m))
		for _, c := range m {
			if f, ok := c.(float64); ok {
				t = append(t, byte(f))
			}
		}
		e.Text = string(t)
	}
	e.Text = plain(e.Text)
	return e, e.Text != ""
}

// chatter is what Tailscale says, many times a minute while the internet is down, about each
// attempt to reach its servers. It isn't kept in the files; what it ends in, such as that a
// relay can't be reached or works again, is. The journal still has all of it.
var chatter = regexp.MustCompile(`^(?:\d{4}/\d\d/\d\d \d\d:\d\d:\d\d )?(?:netcheck|derp|magicsock:|wg:|control: controlhttp|\[RATELIMIT\]|Accept:|(?:all )?connection attempts|.*\[v\d\] )`)

// Chatter is a line that isn't worth keeping.
func (e Entry) Chatter() bool {
	return e.From == "tailscaled" && e.Level >= 6 && chatter.MatchString(e.Text)
}

var colours = regexp.MustCompile("\x1b\\[[0-9;?]*[A-Za-z]")

// longest is how much of a line is kept.
const longest = 8 << 10

// plain makes one line of it, without anything that a terminal would obey.
func plain(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t' || r == '\r':
			return ' '
		case unicode.IsControl(r):
			return -1
		}
		return r
	}, colours.ReplaceAllString(strings.ToValidUTF8(s, "?"), ""))
	if s = strings.TrimSpace(s); len(s) > longest {
		s = s[:longest]
		for !utf8.ValidString(s) {
			s = s[:len(s)-1]
		}
	}
	return s
}

// word makes a part of a syslog line's head, which can't have spaces or be empty.
func word(s string, most int) string {
	s = strings.Map(func(r rune) rune {
		if r <= ' ' || r > '~' {
			return -1
		}
		return r
	}, s)
	if s == "" {
		return "-"
	}
	return s[:min(len(s), most)]
}

// Wire is how a line travels, after RFC 5424.
func (e Entry) Wire(server string) string {
	return fmt.Sprintf("<%d>1 %s %s %s %s - - %s", e.Facility*8+e.Level, e.At.UTC().Format("2006-01-02T15:04:05.000000Z"), word(server, 255), word(e.From, 48), word(e.PID, 128), e.Text)
}

var levels = []string{"emergency", "alert", "critical", "error", "warning", "notice", "info", "debug"}

// File is how a line is kept.
func (e Entry) File() string {
	from := e.From
	if from != "" {
		from += ": "
	}
	return e.At.Format("2006-01-02 15:04:05") + " " + levels[e.Level] + " " + from + e.Text + "\n"
}

// Took reads a line of another device. They write their heads in many ways, so only the
// level is taken from it, and the rest stays as it came. The time is the server's, because
// many devices have a wrong clock.
func Took(b []byte, now time.Time) (e Entry, ok bool) {
	e = Entry{At: now, Level: 5}
	s := string(b)
	if rest, found := strings.CutPrefix(s, "<"); found {
		if d, after, found := strings.Cut(rest[:min(len(rest), 5)], ">"); found {
			if n, err := strconv.Atoi(d); err == nil && n >= 0 && n < 192 {
				e.Level, e.Facility = n%8, n/8
				s = after + rest[min(len(rest), 5):]
			}
		}
	}
	e.Text = plain(s)
	return e, e.Text != ""
}

// device is the name of a sender's folder.
func device(a net.Addr) string {
	h, _, err := net.SplitHostPort(a.String())
	if err != nil {
		return ""
	}
	p, err := netip.ParseAddr(h)
	if err != nil {
		return ""
	}
	return strings.ReplaceAll(p.Unmap().WithZone("").String(), ":", "-")
}
