package manage

import (
	"arrayinspect/internal/about"
	"arrayinspect/internal/clock"
	"arrayinspect/internal/graphics"
	"context"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"arrayinspect/internal/rest"
)

// Host is the computer itself.
type Host interface {
	Name() string
	Rename(name string) error
	System(version string) (System, error)
	// Power restarts the computer ("reboot") or switches it off ("poweroff"), soon.
	Power(what string) error
	Free(port int) error
	Apply(old, x Machine) error
	Clocks() Clocks
	// Clock is how the server's clock does, with these settings.
	Clock(context.Context, Machine) clock.Seen
	SetClock(time.Time) error
	About() about.Info
	Traffic() []Traffic
	// Opened is who has files open over the network. It asks no disk.
	Opened(context.Context) []Opened
	// Sharing is who is connected to the services that offer shares.
	Sharing(context.Context) Sharing
}

// System is the server as a whole.
type System struct {
	Name    string    `json:"name"`
	Version string    `json:"version"`
	Kernel  string    `json:"kernel"`
	Now     time.Time `json:"now"`
	Booted  time.Time `json:"booted"`
	Board   Board     `json:"board"`
	CPU     CPU       `json:"cpu"`
	Memory  Memory    `json:"memory"`
	Nets    []Net     `json:"networks"`

	Graphics []graphics.Card `json:"graphics"`
}

// Board is the motherboard.
type Board struct {
	Maker    string `json:"maker"`
	Model    string `json:"model"`
	BIOS     string `json:"bios"`
	BIOSDate string `json:"bios_date"`
}

// CPU is the processor. Busy is since the computer was started, in hundredths of a second, so
// that the load between two looks can be worked out. The first one is the whole processor.
type CPU struct {
	Model   string   `json:"model"`
	Cores   int      `json:"cores"`
	Threads int      `json:"threads"`
	Load    []Busy   `json:"load"`
	List    []Core   `json:"list"`
	Energy  []Energy `json:"energy"`
}

// Busy counts time.
type Busy struct {
	Busy  uint64 `json:"busy"`
	Total uint64 `json:"total"`
}

// Memory in bytes. ZFS gives its part back when programs need it.
type Memory struct {
	Total     uint64 `json:"total"`
	Available uint64 `json:"available"`
	Cache     uint64 `json:"cache"`
	ZFS       uint64 `json:"zfs"`
}

// Net is a network connection. Its numbers are since the computer was started.
type Net struct {
	Name      string   `json:"name"`
	Up        bool     `json:"up"`
	MAC       string   `json:"mac"`
	Addresses []string `json:"addresses"`
	Mbit      int      `json:"mbit,omitempty"` // speed
	Received  uint64   `json:"received"`
	Sent      uint64   `json:"sent"`
}

// Traffic is what was read from a drive and written to it since the server started. Asking
// for it wakes none.
type Traffic struct {
	Device  string `json:"device"`
	Read    uint64 `json:"read_bytes"`
	Written uint64 `json:"written_bytes"`
}

// traffic reads /proc/diskstats, which counts in parts of 512 bytes.
func traffic(text string) []Traffic {
	out := []Traffic{}
	for _, l := range strings.Split(text, "\n") {
		f := strings.Fields(l)
		if len(f) < 10 || strings.HasPrefix(f[2], "loop") || strings.HasPrefix(f[2], "ram") {
			continue
		}
		r, _ := strconv.ParseUint(f[5], 10, 64)
		w, _ := strconv.ParseUint(f[9], 10, 64)
		out = append(out, Traffic{f[2], r * 512, w * 512})
	}
	return out
}

var hostName = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)

func validName(n string) error {
	if !hostName.MatchString(n) {
		return rest.Invalid("a server's name has letters, digits and - only, up to 63 of them")
	}
	return nil
}

func escape(s string) string { return url.PathEscape(s) }
