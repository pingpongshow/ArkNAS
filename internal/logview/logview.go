// Package logview makes the server's log readable: it says what kind a line is, puts lines
// together that belong together, and tells who signed in.
package logview

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Line is one that a program wrote in the server's log.
type Line struct {
	Time  time.Time `json:"time"`
	Level int       `json:"level"` // from 0, the worst, to 7. 4 is a warning
	From  string    `json:"from"`
	Text  string    `json:"text"`
	PID   int       `json:"pid,omitempty"`
	Unit  string    `json:"unit,omitempty"` // the service that it belongs to
}

// Sign is somebody who signed in, or tried to.
type Sign struct {
	User string    `json:"user,omitempty"`
	From string    `json:"from,omitempty"` // an address. Empty is the server's own screen
	How  string    `json:"how,omitempty"`  // "key", "password" or another way. Empty if it isn't told
	Page bool      `json:"page,omitempty"` // on these pages, and not on the command line
	Good bool      `json:"good"`
	Why  string    `json:"why,omitempty"` // why it was refused
	Off  time.Time `json:"off,omitzero"`  // when it ended
}

// Entry is one line, or several that belong together.
type Entry struct {
	Line
	Kind  string    `json:"kind"`            // "error", "warning", "sign", "storage", "system" or "rest"
	Count int       `json:"count,omitempty"` // the same text came so many times
	First time.Time `json:"first,omitzero"`  // when it came first
	Lines []Line    `json:"lines,omitempty"` // all of them, if there are several. Of the same text, the last ones
	Sign  *Sign     `json:"sign,omitempty"`
}

// Kinds in the order in which they're shown.
var Kinds = []string{"error", "warning", "sign", "storage", "system", "rest"}

// harmless are lines that look like a warning, and mean nothing to whoever owns the server.
var harmless = regexp.MustCompile(`(?i)post-quantum|store now, decrypt later|server may need to be upgraded|` +
	`unspecified boot protocol|ACPI: \\_|ACPI BIOS (Error|Warning).*AE_(NOT_FOUND|ALREADY_EXISTS)|` +
	`loading out-of-tree module taints kernel|module verification failed: signature|module license .* taints kernel|Disabling lock debugging due to kernel taint|` +
	`systemd-sysv-generator|Unknown key .* in section|invalid ELF header magic`)

var (
	signers  = regexp.MustCompile(`^(sshd|sshd-session|sshd-auth|systemd-logind|login|su|sudo|agetty|passwd)$`)
	stores   = regexp.MustCompile(`^(arknas-storage|smartd|zed|mergerfs|cryptsetup|fsck.*|e2fsck|xfs_.*|btrfs.*|lvm)$`)
	diskText = regexp.MustCompile(`(?i)\b(md\d+|nmd\d+|md_|nonraid|sd[a-z]{1,2}\d*|nvme\d+(n\d+)?(p\d+)?|ata\d+(\.\d+)?|scsi|XFS|BTRFS|EXT4-fs|ZFS|raid\d*|I/O error|blk_update|dm-\d+|device-mapper)\b`)
	systems  = regexp.MustCompile(`^(kernel|systemd.*|\(.*\)|dbus.*|arknas-.*|avahi-daemon|polkitd|chronyd|ntpd|cron|CRON|modprobe|udev.*|init)$`)
)

// Kind says what a line is about. What went wrong comes first.
func Kind(l Line) string {
	switch {
	case l.Level <= 3:
		return "error"
	case l.Level == 4:
		return "warning"
	case signers.MatchString(l.From):
		return "sign"
	case stores.MatchString(l.From) || l.From == "kernel" && diskText.MatchString(l.Text):
		return "storage"
	case systems.MatchString(l.From):
		return "system"
	}
	return "rest"
}

// Plain lowers the level of a line that only looks bad.
func Plain(l Line) Line {
	if (l.Level == 4 || l.Level == 3) && harmless.MatchString(l.Text) {
		l.Level = 6
	}
	return l
}

var (
	sshFrom    = regexp.MustCompile(`(?:from|by(?: (?:invalid|authenticating) user \S*)?|user \S+) ([0-9a-fA-F.:]{3,45}) port (\d+)`)
	accepted   = regexp.MustCompile(`^Accepted (\S+) for (\S+) from`)
	failed     = regexp.MustCompile(`^Failed (\S+) for (?:invalid user )?(.*?) from`)
	invalid    = regexp.MustCompile(`^Invalid user (.*?) ?from`)
	preauth    = regexp.MustCompile(`^(?:Connection (?:closed|reset) by|Disconnected from|Disconnecting) (?:invalid|authenticating) user (\S*)`)
	tooMany    = regexp.MustCompile(`(?i)too many authentication failures|maximum authentication attempts`)
	opened     = regexp.MustCompile(`session opened for user ([^( ]+)`)
	closed     = regexp.MustCompile(`session closed for user|^Disconnected from user|^Connection closed by [0-9a-fA-F.:]+ port`)
	newSession = regexp.MustCompile(`^New session (\w+) of user (\S+?)\.?$`)
	session    = regexp.MustCompile(`(?i)\bsession[- ](\w+?)(?:\.scope\b| of user| logged out|\.)`)
	removed    = regexp.MustCompile(`^Removed session (\w+)`)
	userUnits  = regexp.MustCompile(`user@\d+\.service|user-\d+\.slice|user-runtime-dir@\d+|User Manager for UID|Runtime Directory /run/user|/run/user/\d+|^Queued start job for default target|^Reached target .*default`)
	unit       = regexp.MustCompile(`([A-Za-z0-9@_.:\\-]+\.(?:service|timer|mount|socket|target|swap|path))\b`)
	headline   = regexp.MustCompile(`^(Started|Finished|Stopped|Mounted|Unmounted|Listening|Closed|Reached)\b`)
)

type talk struct {
	at      int // in out
	pid     int
	port    string
	session string
	user    string
	last    time.Time
}

// Fold puts lines together. They are in the order of time, and so are the entries.
func Fold(lines []Line) []Entry {
	out := make([]Entry, 0, len(lines))
	var talks []*talk
	gone := map[int]bool{}
	same := map[string]int{}  // where the last entry with a text is
	units := map[string]int{} // where the last entry of a service is

	into := func(t *talk, l Line) {
		e := &out[t.at]
		if len(e.Lines) == 0 {
			e.Lines = append(e.Lines, e.Line)
		}
		e.Lines = append(e.Lines, l)
		t.last = l.Time
		if l.Level < e.Level {
			e.Level = l.Level
		}
	}
	find := func(ok func(*talk) bool) *talk {
		for _, t := range slices.Backward(talks) {
			if ok(t) {
				return t
			}
		}
		return nil
	}
	for _, l := range lines {
		l = Plain(l)
		e := Entry{Line: l, Kind: Kind(l)}
		// A connection with the command line of the server, and all that comes with it.
		if t := (*talk)(nil); strings.HasPrefix(l.From, "sshd") {
			port := ""
			addr := ""
			if m := sshFrom.FindStringSubmatch(l.Text); m != nil {
				addr, port = m[1], m[1]+" "+m[2]
				t = find(func(t *talk) bool { return t.port == port })
			}
			if t == nil && l.PID > 0 {
				t = find(func(t *talk) bool { return t.pid == l.PID && (port == "" || t.port == "" || t.port == port) })
			}
			fresh := t == nil && (port != "" || opened.MatchString(l.Text))
			if fresh {
				t = &talk{at: len(out), pid: l.PID, port: port, last: l.Time}
				talks = append(talks, t)
				e.Sign = &Sign{From: addr}
				e.Kind = "sign"
				out = append(out, e)
			} else if t != nil {
				into(t, l)
			}
			if t != nil {
				s := out[t.at].Sign
				if t.port == "" {
					t.port, s.From = port, addr
				}
				if m := accepted.FindStringSubmatch(l.Text); m != nil {
					s.Good, s.User, s.Why = true, m[2], ""
					s.How = how(m[1])
				} else if m := failed.FindStringSubmatch(l.Text); m != nil && !s.Good {
					s.User, s.How, s.Why = m[2], how(m[1]), "the password or key is wrong"
				} else if m := invalid.FindStringSubmatch(l.Text); m != nil && !s.Good {
					s.User, s.Why = m[1], "there is nobody with this name"
				} else if m := opened.FindStringSubmatch(l.Text); m != nil {
					s.Good, s.User, s.Why = true, m[1], ""
				} else if m := preauth.FindStringSubmatch(l.Text); m != nil && !s.Good {
					if s.User == "" {
						s.User = m[1]
					}
					if s.Why == "" {
						s.Why = "it ended before anybody had signed in"
					}
					s.Off = l.Time
				} else if tooMany.MatchString(l.Text) && !s.Good {
					s.Why = "too many wrong attempts"
				}
				if closed.MatchString(l.Text) {
					s.Off = l.Time
					if !s.Good && s.Why == "" {
						s.Why = "it ended before anybody had signed in"
					}
				}
				t.user = s.User
				continue
			}
		} else if l.From == "systemd-logind" || l.From == "systemd" {
			if m := newSession.FindStringSubmatch(l.Text); m != nil {
				if t = find(func(t *talk) bool { return t.user == m[2] && t.session == "" && l.Time.Sub(t.last) < 5*time.Second }); t != nil {
					t.session = m[1]
				}
			} else if m := removed.FindStringSubmatch(l.Text); m != nil {
				t = find(func(t *talk) bool { return t.session == m[1] })
			} else if userUnits.MatchString(l.Text) {
				t = find(func(t *talk) bool { return out[t.at].Sign.Good && l.Time.Sub(t.last) < 15*time.Second })
			} else if m := session.FindStringSubmatch(l.Text); m != nil {
				t = find(func(t *talk) bool { return t.session == m[1] })
			}
			if t != nil {
				into(t, l)
				continue
			}
		}
		// What systemd says about one service, one after the other.
		if l.From == "systemd" && l.Level > 4 {
			if m := unit.FindString(l.Text); m != "" {
				if i, ok := units[m]; ok && l.Time.Sub(out[i].Time) < time.Minute && l.Time.Sub(out[i].Time) >= 0 {
					p := &out[i]
					if len(p.Lines) == 0 {
						p.Lines = append(p.Lines, p.Line)
					}
					p.Lines = append(p.Lines, l)
					if headline.MatchString(l.Text) {
						p.Text = l.Text
					}
					continue
				}
				units[m] = len(out)
				out = append(out, e)
				continue
			}
		}
		// The same once more.
		key := strconv.Itoa(l.Level) + "\x00" + l.From + "\x00" + l.Text
		if i, ok := same[key]; ok && l.Time.Sub(out[i].Time) < time.Hour && l.Time.Format("2006-01-02") == out[i].Time.Format("2006-01-02") {
			p := out[i]
			gone[i] = true
			if p.Count == 0 {
				p.Count, p.First, p.Lines = 1, p.Time, []Line{p.Line}
			}
			p.Count++
			p.Line = l
			if p.Lines = append(p.Lines, l); len(p.Lines) > 20 {
				p.Lines = p.Lines[len(p.Lines)-20:]
			}
			same[key] = len(out)
			out = append(out, p)
			continue
		}
		same[key] = len(out)
		out = append(out, e)
	}
	// Somebody who tries again and again is one entry.
	tries := map[string]int{}
	for i := range out {
		s := out[i].Sign
		if gone[i] || s == nil || s.Good || s.Why == "" {
			continue
		}
		key := s.User + "\x00" + s.From
		if j, ok := tries[key]; ok && out[i].Time.Sub(out[j].Time) < time.Hour {
			p := out[j]
			gone[j] = true
			out[i].Count, out[i].First = max(p.Count, 1)+1, p.First
			if p.Count == 0 {
				out[i].First = p.Time
			}
			out[i].Lines = append(append(slices.Clone(p.Lines), out[i].Line), tail(out[i].Lines)...)
			if n := len(out[i].Lines); n > 60 {
				out[i].Lines = out[i].Lines[n-60:]
			}
		}
		tries[key] = i
	}
	kept := out[:0]
	for i, e := range out {
		if !gone[i] {
			if len(e.Lines) == 1 && e.Count == 0 {
				e.Lines = nil
			}
			kept = append(kept, e)
		}
	}
	return kept
}

// tail leaves out the first one, which stands for itself.
func tail(l []Line) []Line {
	if len(l) == 0 {
		return nil
	}
	return l[1:]
}

func how(s string) string {
	switch {
	case strings.HasPrefix(s, "publickey"):
		return "key"
	case strings.HasPrefix(s, "keyboard-interactive"), s == "password":
		return "password"
	}
	return s
}

// Stamped reads lines that begin with a time, as Docker gives them.
func Stamped(text, from string) []Line {
	out := []Line{}
	for l := range strings.Lines(text) {
		l = strings.TrimRight(l, "\r\n")
		at, rest, ok := strings.Cut(l, " ")
		t, err := time.Parse(time.RFC3339Nano, at)
		if !ok && err == nil {
			rest = ""
		}
		if err != nil {
			if n := len(out); n > 0 && l != "" {
				out[n-1].Text += "\n" + l
			}
			continue
		}
		rest = Clean(rest)
		if strings.TrimSpace(rest) == "" {
			continue
		}
		out = append(out, Line{Time: t.UTC(), Level: guess(rest), From: from, Text: rest})
	}
	return out
}

var machineTime = regexp.MustCompile(`^(\d{4}-\d\d-\d\d)[T ](\d\d:\d\d:\d\d)(?:\.\d+)?(?:\+0000|Z)?:? ?`)

// Machine reads the file that belongs to a virtual machine. Lines without a time belong to
// the one before, such as all the words with which it was started.
func Machine(text, from string) []Line {
	out := []Line{}
	for l := range strings.Lines(text) {
		l = Clean(strings.TrimRight(l, "\r\n"))
		if m := machineTime.FindStringSubmatch(l); m != nil {
			if t, err := time.Parse("2006-01-02 15:04:05", m[1]+" "+m[2]); err == nil {
				rest := l[len(m[0]):]
				out = append(out, Line{Time: t.UTC(), Level: guess(rest), From: from, Text: rest})
				continue
			}
		}
		if strings.TrimSpace(l) == "" {
			continue
		}
		if n := len(out); n > 0 {
			out[n-1].Text += "\n" + l
		}
	}
	return out
}

var (
	badWord  = regexp.MustCompile(`(?i)^\W*(?:\S+\s+){0,4}?\[?(?:level=)?"?(error|err|fatal|panic|critical|crit|emerg|alert)\b`)
	warnWord = regexp.MustCompile(`(?i)^\W*(?:\S+\s+){0,4}?\[?(?:level=)?"?(warn|warning)\b`)
)

// guess reads how bad a line is from its words. Programs in containers don't say it otherwise.
func guess(s string) int {
	switch {
	case badWord.MatchString(s):
		return 3
	case warnWord.MatchString(s):
		return 4
	}
	return 6
}

var escapes = regexp.MustCompile("\x1b\\[[0-9;?]*[A-Za-z]")

// Clean takes out colours and other signs for a terminal, which mean nothing here.
func Clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r < ' ' && r != '\n' && r != '\t' || r == 0x7f {
			return -1
		}
		return r
	}, escapes.ReplaceAllString(strings.ToValidUTF8(s, "?"), ""))
}

// Boot is one run of the server, from its start to its end.
type Boot struct {
	ID    string    `json:"id"`
	From  time.Time `json:"from"`
	To    time.Time `json:"to"`
	Again bool      `json:"now,omitempty"` // the present one
}

var bootID = regexp.MustCompile(`^[0-9a-f]{32}$`)

// BootID checks the kernel's number of a run.
func BootID(s string) error {
	if !bootID.MatchString(s) {
		return fmt.Errorf("%q isn't a run of the server", s)
	}
	return nil
}
