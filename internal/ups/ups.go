// Package ups watches a battery backup (UPS) and switches the server off before the battery
// is empty. The drivers and the small service in between are those of Network UPS Tools
// (NUT). What is decided from their values is decided here.
package ups

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Settings are the owner's choices.
type Settings struct {
	// Mode is "off", "usb", "serial" for an older one at a serial port, "network" for one at
	// another computer that runs NUT, or "apcupsd" if that one runs apcupsd.
	Mode   string `toml:"mode" json:"mode"`
	Line   string `toml:"line,omitempty" json:"line,omitempty"`     // the serial port, such as ttyS0
	Driver string `toml:"driver,omitempty" json:"driver,omitempty"` // of one at USB; empty for the usual one
	Host   string `toml:"host,omitempty" json:"host,omitempty"`     // the other computer
	Port   int    `toml:"port,omitempty" json:"port,omitempty"`
	Name   string `toml:"name,omitempty" json:"name,omitempty"` // what it's called there
	// The server is switched off as soon as one of these is reached. 0 means never.
	Charge  int  `toml:"charge" json:"charge_percent"`
	Minutes int  `toml:"minutes" json:"minutes_left"`
	After   int  `toml:"after" json:"after_minutes"` // without power from outside
	Cut     bool `toml:"cut" json:"cut"`             // the UPS switches itself off at the end, so the server starts when power is back
	Share   bool `toml:"share" json:"share"`         // other computers may ask this one
	// Most is how many watts it can give, if it doesn't say that itself or says it wrongly.
	Most int `toml:"most_watts,omitempty" json:"most_watts"`
}

var (
	goodDriver = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{1,40}$`)
	goodLine   = regexp.MustCompile(`^tty(S|USB|ACM)[0-9]{1,3}$`)
	goodName   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,60}$`)
)

// Serial are NUT's drivers for a serial port, and what they're for.
var Serial = map[string]string{
	"apcsmart":     "APC Smart-UPS with a serial cable of its own",
	"nutdrv_qx":    "Simple ones of many makers (Megatec, Voltronic)",
	"mge-shut":     "MGE and Eaton",
	"bcmxcp":       "Powerware",
	"powercom":     "Powercom",
	"tripplitesu":  "Tripp Lite SmartOnline",
	"cyberpower":   "CyberPower, older ones",
	"powerpanel":   "CyberPower with PowerPanel",
	"riello_ser":   "Riello",
	"metasys":      "Meta System",
	"liebert-esp2": "Liebert GXT",
}

// Own says whether it's at this computer.
func (s Settings) Own() bool { return s.Mode == "usb" || s.Mode == "serial" }

// Usual is what is set before anybody changes it.
func Usual() Settings { return Settings{Mode: "off", Charge: 30, Minutes: 5} }

func (s *Settings) Valid() error {
	s.Driver, s.Host, s.Name = strings.TrimSpace(s.Driver), strings.TrimSpace(s.Host), strings.TrimSpace(s.Name)
	if s.Charge < 0 || s.Charge > 95 || s.Minutes < 0 || s.Minutes > 600 || s.After < 0 || s.After > 1440 {
		return errors.New("choose a charge of up to 95%, up to 600 minutes left, and up to 1440 minutes without power")
	}
	if s.Most < 0 || s.Most > 100000 {
		return errors.New("choose up to 100000 watts")
	}
	if s.Mode != "serial" {
		s.Line = ""
	}
	switch s.Mode {
	case "", "off":
		s.Mode = "off"
		return nil
	case "serial":
		if !goodLine.MatchString(s.Line) {
			return errors.New("choose the serial port")
		}
		if _, ok := Serial[s.Driver]; !ok {
			return errors.New("choose what kind of UPS it is")
		}
		s.Host, s.Port, s.Name = "", 0, ""
	case "apcupsd":
		if _, err := netip.ParseAddr(s.Host); err != nil && !goodName.MatchString(s.Host) {
			return errors.New("the other computer's name or address isn't right")
		}
		if s.Port == 0 {
			s.Port = PortAPC
		}
		if s.Port < 1 || s.Port > 65535 {
			return errors.New("the port isn't right")
		}
		s.Driver, s.Name, s.Cut, s.Share = "", "", false, false
	case "usb":
		if s.Driver != "" && !goodDriver.MatchString(s.Driver) {
			return errors.New("this isn't the name of a driver")
		}
		s.Host, s.Port, s.Name = "", 0, ""
	case "network":
		if _, err := netip.ParseAddr(s.Host); err != nil && !goodName.MatchString(s.Host) {
			return errors.New("the other computer's name or address isn't right")
		}
		if s.Name == "" {
			s.Name = "ups"
		}
		if s.Port == 0 {
			s.Port = 3493
		}
		if !goodName.MatchString(s.Name) || s.Port < 1 || s.Port > 65535 {
			return errors.New("the name of the UPS or the port isn't right")
		}
		s.Driver, s.Cut, s.Share = "", false, false
	default:
		return errors.New("choose off, usb, serial, network or apcupsd")
	}
	if s.Charge == 0 && s.Minutes == 0 && s.After == 0 {
		return errors.New("choose at least one moment for switching the server off. Otherwise the battery runs empty while disks are written")
	}
	return nil
}

// State is what a UPS says.
type State struct {
	Model   string   `json:"model,omitempty"`
	Battery bool     `json:"battery"` // there is no power from outside
	Low     bool     `json:"low,omitempty"`
	Forced  bool     `json:"forced,omitempty"`         // the computer in charge of it is switching everything off
	Replace bool     `json:"replace,omitempty"`        // its battery is worn out
	Charge  *int     `json:"charge_percent,omitempty"` // of the battery
	Left    *int     `json:"seconds_left,omitempty"`   // as it estimates
	Load    *int     `json:"load_percent,omitempty"`   // how much of what it can give is used
	Watts   *int     `json:"watts,omitempty"`          // what that is
	Volts   *float64 `json:"input_volts,omitempty"`    // from outside
	Out     *float64 `json:"output_volts,omitempty"`   // to the server
	Most    *int     `json:"nominal_watts,omitempty"`  // what it can give
	MostVA  *int     `json:"nominal_va,omitempty"`     // the same in VA, if it only says that
	Status  string   `json:"status"`                   // its own words
}

// read understands the values of NUT. https://networkupstools.org/docs/user-manual.chunked/apcs01.html
func read(v map[string]string, most int) (s State, err error) {
	s.Status = v["ups.status"]
	on := false
	for _, w := range strings.Fields(s.Status) {
		switch w {
		case "OL":
			on = true
		case "OB":
			s.Battery = true
		case "LB":
			s.Low = true
		case "FSD":
			s.Forced = true
		case "RB":
			s.Replace = true
		}
	}
	if !on && !s.Battery && !s.Forced {
		return s, fmt.Errorf("it doesn't say whether there is power (%q)", s.Status)
	}
	s.Model = strings.TrimSpace(strings.Join(strings.Fields(v["ups.mfr"]+" "+v["ups.model"]), " "))
	if s.Model == "" {
		s.Model = strings.TrimSpace(v["device.mfr"] + " " + v["device.model"])
	}
	number := func(k string) *int {
		f, err := strconv.ParseFloat(v[k], 64)
		if err != nil || f < 0 || f > 1e8 {
			return nil
		}
		n := int(f)
		return &n
	}
	s.Charge, s.Left, s.Load, s.Watts = number("battery.charge"), number("battery.runtime"), number("ups.load"), number("ups.realpower")
	if s.Most = number("ups.realpower.nominal"); s.Most == nil {
		s.MostVA = number("ups.power.nominal")
	}
	if most > 0 {
		s.Most, s.MostVA = &most, nil
	}
	if s.Watts == nil && s.Load != nil && s.Most != nil {
		w := *s.Most * *s.Load / 100
		s.Watts = &w
	}
	volts := func(k string) *float64 {
		f, err := strconv.ParseFloat(v[k], 64)
		if err != nil || f < 0 || f >= 1000 {
			return nil
		}
		return &f
	}
	s.Volts, s.Out = volts("input.voltage"), volts("output.voltage")
	return s, nil
}

// Would is what happens if the power fails now.
type Would struct {
	Known   bool   `json:"known"`         // whether the time can be told
	After   int    `json:"after_seconds"` // until the server is switched off
	Because string `json:"because"`
}

// would looks ahead. The charge is taken to go down evenly.
func (s Settings) would(x State) (w Would) {
	at := func(sec int, because string) {
		if !w.Known || sec < w.After {
			w = Would{true, max(0, sec), because}
		}
	}
	if s.Charge > 0 && x.Charge != nil {
		if because := fmt.Sprintf("the battery is down to %d%%", s.Charge); *x.Charge <= s.Charge {
			at(0, because)
		} else if x.Left != nil {
			at(*x.Left*(*x.Charge-s.Charge) / *x.Charge, because)
		}
	}
	if s.Minutes > 0 && x.Left != nil {
		at(*x.Left-60*s.Minutes, fmt.Sprintf("the battery lasts only %d more minutes", s.Minutes))
	}
	if s.After > 0 {
		at(60*s.After, fmt.Sprintf("there has been no power for %d minutes", s.After))
	}
	if !w.Known {
		w.Because = "the UPS says that its battery is almost empty"
	}
	return w
}

// why says why the server has to be switched off now, or "".
func (s Settings) why(x State, without time.Duration) string {
	switch {
	case x.Forced:
		return "the computer that is in charge of the UPS switches everything off"
	case !x.Battery:
		return ""
	case x.Low:
		return "the UPS says that its battery is almost empty"
	case s.Charge > 0 && x.Charge != nil && *x.Charge <= s.Charge:
		return fmt.Sprintf("the battery is down to %d%%", *x.Charge)
	case s.Minutes > 0 && x.Left != nil && *x.Left <= 60*s.Minutes:
		return fmt.Sprintf("the battery lasts only %d more minutes", *x.Left/60)
	case s.After > 0 && without >= time.Duration(s.After)*time.Minute:
		return fmt.Sprintf("there has been no power for %d minutes", s.After)
	}
	return ""
}

// ask reads all values of a UPS from NUT's service.
func ask(c io.ReadWriter, name string) (map[string]string, error) {
	out := map[string]string{}
	err := list(c, "VAR", name, func(rest string) {
		if k, v, ok := strings.Cut(rest, " "); ok {
			out[k] = unquote(v)
		}
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// list asks for everything of a kind, such as VAR or CMD.
func list(c io.ReadWriter, kind, name string, each func(rest string)) error {
	if _, err := fmt.Fprintf(c, "LIST %s %s\n", kind, name); err != nil {
		return err
	}
	in := bufio.NewScanner(io.LimitReader(c, 1<<20))
	for in.Scan() {
		l := in.Text()
		switch {
		case strings.HasPrefix(l, "ERR "):
			return refused(l, name)
		case strings.HasPrefix(l, "END LIST "+kind):
			return nil
		case strings.HasPrefix(l, kind+" "+name+" "):
			each(strings.TrimPrefix(l, kind+" "+name+" "))
		}
	}
	if err := in.Err(); err != nil {
		return err
	}
	return errors.New("the UPS service ended the connection")
}

// refused puts an answer of NUT that begins with ERR into words.
func refused(l, name string) error {
	e := strings.TrimSpace(strings.TrimPrefix(l, "ERR"))
	e, _, _ = strings.Cut(e, " ")
	switch e {
	case "UNKNOWN-UPS":
		return fmt.Errorf("there is no UPS named %q", name)
	case "DRIVER-NOT-CONNECTED":
		return errors.New("no UPS is connected, or its driver can't talk to it")
	case "DATA-STALE":
		return errors.New("the UPS doesn't answer any more")
	case "ACCESS-DENIED":
		return errors.New("the other computer doesn't let this one ask")
	case "CMD-NOT-SUPPORTED":
		return errors.New("this UPS can't do that")
	}
	return errors.New("the UPS service says " + e)
}

// tryout is the short test that a UPS can do with its battery.
const tryout = "test.battery.start.quick"

// command gives an order to the service at this computer.
func command(c io.ReadWriter, name, user, password, order string) error {
	in := bufio.NewReader(io.LimitReader(c, 1<<16))
	for _, l := range []string{"USERNAME " + user, "PASSWORD " + password, "INSTCMD " + name + " " + order} {
		if _, err := fmt.Fprintln(c, l); err != nil {
			return err
		}
		a, err := in.ReadString('\n')
		if err != nil {
			return errors.New("the UPS service ended the connection")
		}
		if a = strings.TrimSpace(a); !strings.HasPrefix(a, "OK") {
			return refused(a, name)
		}
	}
	return nil
}

func unquote(s string) string {
	s = strings.TrimSuffix(strings.TrimPrefix(s, `"`), `"`)
	return strings.NewReplacer(`\"`, `"`, `\\`, `\`).Replace(s)
}

// dial opens a connection that ends by itself.
func dial(host string, port int) (net.Conn, error) {
	c, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), 5*time.Second)
	if err != nil {
		return nil, errors.New("the UPS service can't be reached")
	}
	c.SetDeadline(time.Now().Add(5 * time.Second))
	return c, nil
}

// Ask is how the values are read from a computer.
func Ask(host string, port int, name string) (map[string]string, error) {
	c, err := dial(host, port)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	return ask(c, name)
}
