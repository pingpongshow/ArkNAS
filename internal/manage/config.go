package manage

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/BurntSushi/toml"

	"arrayinspect/internal/access"
	"arrayinspect/internal/rest"
	"arrayinspect/internal/update"
)

// Machine of the pages and of the server's clock.
type Machine struct {
	// Secure offers the pages with https:// only. Without it they're at the port for http://,
	// unencrypted, which is what a new server does.
	Secure bool     `toml:"https" json:"https"`
	HTTPS  int      `toml:"https_port" json:"https_port"`
	HTTP   int      `toml:"http_port" json:"http_port"`       // with https:// it only leads there, and 0 is off
	Idle   int      `toml:"idle_minutes" json:"idle_minutes"` // then one has to sign in again
	Zone   string   `toml:"time_zone" json:"time_zone"`       // such as "Europe/Berlin"
	Time   []string `toml:"time_servers" json:"time_servers"` // empty for the usual ones
	// Hand means that no time server is asked, and somebody sets the clock.
	Hand bool `toml:"clock_by_hand,omitempty" json:"clock_by_hand"`
	// Terminal offers administrators a command line in the pages.
	Terminal bool `toml:"terminal" json:"terminal"`
	// Updates is the folder in the internet, or at home, where new versions are.
	Updates string `toml:"updates,omitempty" json:"updates"`
	// Says is what the owner calls this server, such as "In the cellar".
	Says string `toml:"description,omitempty" json:"description"`
	// Speed is one of Speeds, Calm switches off the short times of highest speed, and Button
	// is what the switch at the computer does.
	Speed  string `toml:"power_mode,omitempty" json:"power_mode"`
	Calm   bool   `toml:"no_boost,omitempty" json:"no_boost"`
	Button string `toml:"power_button,omitempty" json:"power_button"`
	// Keyboard is the one at the server's own screen, one of Keyboards. Empty is the American one.
	Keyboard string `toml:"keyboard,omitempty" json:"keyboard"`
	// Dark is after how many minutes without a key its screen goes dark. 0 is never.
	Dark int `toml:"screen_minutes,omitempty" json:"screen_minutes"`
	// Past keeps the commands that were typed, also over a restart. They can have passwords in them.
	Past bool `toml:"keep_commands,omitempty" json:"keep_commands"`
	// Before are the ports from before, while new ones aren't confirmed yet, and Trial has
	// the key for that. It's only in the answer to the change.
	Before *Before `toml:"before,omitempty" json:"-"`
	Trial  *Trying `toml:"-" json:"trial,omitempty"`
}

// Screen is the address of the pages for the server's own screen, where \4 is its IPv4 address.
func (x Machine) Screen() string {
	if x.Secure {
		return "https://\\4" + map[bool]string{true: "", false: ":" + strconv.Itoa(x.HTTPS)}[x.HTTPS == 443]
	}
	return "http://\\4" + map[bool]string{true: "", false: ":" + strconv.Itoa(x.HTTP)}[x.HTTP == 80]
}

// Usual is what a new server has.
var Usual = Machine{HTTPS: 443, HTTP: 80, Idle: 12 * 60, Zone: "Etc/UTC", Time: []string{}, Terminal: true, Button: "shutdown"}

const zones = "/usr/share/zoneinfo/"

var (
	zoned  = regexp.MustCompile(`^[A-Za-z0-9_+-]+(/[A-Za-z0-9_+-]+){0,2}$`)
	server = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.:-]{0,251}[A-Za-z0-9])?$`)
	// These belong to other services of the server.
	taken = map[int]string{22: "SSH", 111: "NFS", 137: "SMB", 138: "SMB", 139: "SMB", 445: "SMB", 2049: "NFS", 3702: "SMB", 5353: "the network's names", 5357: "SMB"}
)

// Taken says which other service a port belongs to, if any.
func Taken(p int) string {
	if p == 22 {
		return "" // it's SSH's own
	}
	return taken[p]
}

func (x Machine) valid() error {
	if !x.Secure && x.HTTP == 0 {
		return rest.Invalid("without https://, the pages need a port for http://")
	}
	for what, p := range map[string]int{"https": x.HTTPS, "http": x.HTTP} {
		if p == 0 && what == "http" {
			continue
		}
		if p < 1 || p > 65535 {
			return rest.Invalid("the port for %s:// has to be between 1 and 65535", what)
		}
		if t := taken[p]; t != "" {
			return rest.Invalid("port %d belongs to %s", p, t)
		}
	}
	if x.HTTPS == x.HTTP {
		return rest.Invalid("the two ports have to be different")
	}
	if x.Idle < 5 || x.Idle > 30*24*60 {
		return rest.Invalid("sign-ins have to last between 5 minutes and 30 days")
	}
	if !zoned.MatchString(x.Zone) {
		return rest.Invalid("%q isn't a time zone", x.Zone)
	}
	if b, err := os.ReadFile(zones + x.Zone); err != nil {
		return rest.Invalid("there is no time zone %s", x.Zone)
	} else if _, err := time.LoadLocationFromTZData(x.Zone, b); err != nil {
		return rest.Invalid("%s isn't a time zone", x.Zone)
	}
	if err := update.Valid(x.Updates); err != nil {
		return rest.Invalid("%v", err)
	}
	if utf8.RuneCountInString(x.Says) > 80 || strings.ContainsFunc(x.Says, unicode.IsControl) {
		return rest.Invalid("the description can have 80 letters in one line")
	}
	if !slices.Contains(Speeds, x.Speed) || !slices.Contains(Buttons, x.Button) {
		return rest.Invalid("there is no such way to save power")
	}
	if x.Keyboard != "" && !slices.ContainsFunc(Keyboards(), func(k Keyboard) bool { return k.Code == x.Keyboard }) {
		return rest.Invalid("there is no keyboard %q", x.Keyboard)
	}
	if !slices.Contains(Darks, x.Dark) {
		return rest.Invalid("the screen can go dark after 5, 10, 15, 30 or 60 minutes, or never")
	}
	if len(x.Time) > 8 {
		return rest.Invalid("at most 8 time servers are possible")
	}
	for _, s := range x.Time {
		if !server.MatchString(s) {
			return rest.Invalid("%q isn't the address of a time server", s)
		}
	}
	return nil
}

// Keyboard is a layout for the server's own screen.
type Keyboard struct {
	Code string `json:"code"`
	Name string `json:"name"`
	Try  []Key  `json:"try"` // some keys by which one sees whether it's the right one
}

// Key is what a key gives, and where it is.
type Key struct {
	At    string `json:"at"` // "right of L", as on an American keyboard
	Gives string `json:"gives"`
}

// Darks are the minutes to choose from, after which the server's own screen goes dark.
var Darks = []int{0, 5, 10, 15, 30, 60}

// commands has those that were typed, if they're kept.
const commands = "commands"

func init() { not = append(not, commands) }

// tryKeys are the keys in which keyboards differ most.
var tryKeys = []struct{ code, at string }{{"21", "right of T"}, {"39", "right of L"}, {"26", "right of P"}, {"12", "right of 0"}}

var signs = map[string]string{"semicolon": ";", "bracketleft": "[", "minus": "-", "plus": "+", "equal": "=", "slash": "/", "apostrophe": "'", "quote": "'", "asciicircum": "^", "grave": "`", "asciitilde": "~", "colon": ":", "comma": ",", "period": ".", "question": "?", "exclam": "!", "underscore": "_", "asterisk": "*", "parenleft": "(", "parenright": ")", "braceleft": "{", "at": "@", "numbersign": "#", "dollar": "$", "percent": "%", "ampersand": "&", "quotedbl": "\"", "backslash": "\\", "bar": "|", "less": "<", "greater": ">", "bracketright": "]",
	"dead_acute": "´", "dead_grave": "`", "dead_circumflex": "^", "dead_diaeresis": "¨", "dead_tilde": "~", "dead_cedilla": "¸", "dead_caron": "ˇ", "dead_ring": "˚"}

// gives reads from a file with keys what some of them give.
func gives(b string) []Key {
	out := []Key{}
	for _, t := range tryKeys {
		for _, l := range strings.Split(b, "\n") {
			f := strings.Fields(l)
			if len(f) < 4 || f[0] != "keycode" || f[1] != t.code || f[2] != "=" {
				continue
			}
			x := strings.TrimPrefix(f[3], "+")
			if h, ok := strings.CutPrefix(x, "U+"); ok {
				if n, err := strconv.ParseUint(h, 16, 32); err == nil && unicode.IsGraphic(rune(n)) {
					x = string(rune(n))
				}
			} else if s := signs[x]; s != "" {
				x = s
			}
			if utf8.RuneCountInString(x) == 1 {
				out = append(out, Key{t.at, x})
			}
			break
		}
	}
	return out
}

// keyboards has a file with keys for each, and their names in "list".
var keyboards = "/usr/share/arknas/keyboards/"

// Keyboards are all that the system knows.
func Keyboards() []Keyboard {
	out := []Keyboard{{"", "American", []Key{{"right of T", "y"}, {"right of L", ";"}, {"right of P", "["}, {"right of 0", "-"}}}}
	b, _ := os.ReadFile(keyboards + "list")
	for _, l := range strings.Split(string(b), "\n") {
		if c, n, ok := strings.Cut(l, "\t"); ok {
			k, _ := os.ReadFile(keyboards + c)
			out = append(out, Keyboard{c, n, gives(string(k))})
		}
	}
	return out
}

// Book keeps the settings in a file.
type Book struct {
	File    string
	Persist func() error
	// Secure is a file on the stick. If it's there, a new server offers its pages with
	// https:// only from the start.
	Secure string
}

// Load returns the usual settings with an error if the file can't be used.
func (b *Book) Load() (Machine, error) {
	x := Usual
	if b.Secure != "" {
		_, err := os.Stat(b.Secure)
		x.Secure = err == nil
	}
	usual := x
	t, err := os.ReadFile(b.File)
	if os.IsNotExist(err) {
		return x, nil
	}
	if err == nil {
		_, err = toml.Decode(string(t), &x)
	}
	if err == nil {
		err = x.valid()
	}
	if err != nil {
		return usual, fmt.Errorf("the settings of the pages can't be used, so the usual ones apply: %w", err)
	}
	if x.Time == nil {
		x.Time = []string{}
	}
	return x, nil
}

func (b *Book) save(x Machine) error {
	t, err := toml.Marshal(x)
	if err != nil {
		return err
	}
	old, had := os.ReadFile(b.File)
	if err := put(b.File, string(t), 0o600); err != nil {
		return err
	}
	if err := b.Persist(); err != nil {
		if had == nil {
			put(b.File, string(old), 0o600)
		} else {
			os.Remove(b.File)
		}
		return err
	}
	return nil
}

func put(file, s string, mode os.FileMode) error {
	tmp := file + ".new"
	os.Remove(tmp)
	if err := os.WriteFile(tmp, []byte(s), mode); err != nil {
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		return err
	}
	return os.Rename(tmp, file)
}

func (s *Server) settings(http.ResponseWriter, *http.Request, access.Who) (any, error) {
	x, _ := s.Book.Load()
	return x, nil
}

func (s *Server) setSettings(_ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
	s.setting.Lock()
	defer s.setting.Unlock()
	old, _ := s.Book.Load()
	x := old
	if err := rest.Read(q, &x); err != nil {
		return nil, err
	}
	x.Time = slices.DeleteFunc(x.Time, func(s string) bool { return strings.TrimSpace(s) == "" })
	if x.Time == nil {
		x.Time = []string{}
	}
	if err := x.valid(); err != nil {
		return nil, err
	}
	for _, p := range []int{x.HTTPS, x.HTTP} {
		if p != 0 && p == s.SSH.Port() {
			return nil, rest.Fail(http.StatusConflict, "refused", "port %d belongs to SSH", p)
		}
		if p != 0 && p != old.HTTPS && p != old.HTTP {
			if err := s.Host.Free(p); err != nil {
				return nil, rest.Fail(http.StatusConflict, "refused", "port %d can't be used: %v", p, err)
			}
		}
	}
	x.Trial = nil
	if x.Before == nil { // otherwise the first ones are those that were confirmed
		x.trying(old, time.Now())
	} else if x.Secure != old.Secure || x.HTTPS != old.HTTPS || x.HTTP != old.HTTP {
		return nil, rest.Fail(http.StatusConflict, "refused", "the last change of the ports isn't confirmed yet. Confirm it, or wait two minutes")
	}
	if err := s.Book.save(x); err != nil {
		return nil, err
	}
	s.Keeper.SetIdle(time.Duration(x.Idle) * time.Minute)
	return x, s.Host.Apply(old, x)
}

func (s *Server) zones(http.ResponseWriter, *http.Request, access.Who) (any, error) {
	b, err := os.ReadFile(filepath.Join(zones, "tzdata.zi"))
	if err != nil {
		return nil, err
	}
	out := []string{"Etc/UTC"}
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Fields(l)
		n := ""
		switch {
		case len(f) > 1 && f[0] == "Z":
			n = f[1]
		case len(f) > 2 && f[0] == "L":
			n = f[2]
		}
		if a, _, ok := strings.Cut(n, "/"); ok && slices.Contains([]string{"Africa", "America", "Antarctica", "Arctic", "Asia", "Atlantic", "Australia", "Europe", "Indian", "Pacific"}, a) {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}
