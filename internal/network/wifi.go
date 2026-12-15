package network

import (
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// WiFi is a wireless network that a connection joins.
type WiFi struct {
	Name     string `toml:"name" json:"name"`
	Password string `toml:"password,omitempty" json:"password,omitempty"` // never shown again. Empty keeps the known one
	Open     bool   `toml:"open,omitempty" json:"open,omitempty"`         // it has no password
	Hidden   bool   `toml:"hidden,omitempty" json:"hidden,omitempty"`     // it doesn't tell its name
	Country  string `toml:"country,omitempty" json:"country,omitempty"`   // two letters. Without it only channels are used that all countries allow
	Known    bool   `toml:"-" json:"known,omitempty"`                     // there is a password
}

// Air is a wireless network nearby.
type Air struct {
	Name    string `json:"name"`
	Percent int    `json:"percent"` // how well it's received
	Open    bool   `json:"open"`
	Works   bool   `json:"works"` // with a password alone. Those of companies need more
	GHz     string `json:"ghz"`
}

var country = regexp.MustCompile(`^([A-Z]{2})?$`)

func (w WiFi) valid(where string) error {
	if w.Name == "" || len(w.Name) > 32 || !utf8.ValidString(w.Name) {
		return fmt.Errorf("%s: a wireless network has a name with up to 32 characters", where)
	}
	if !country.MatchString(w.Country) {
		return fmt.Errorf("%s: the country is given with two capital letters, such as DE or US", where)
	}
	if w.Open {
		if w.Password != "" {
			return fmt.Errorf("%s: an open network has no password", where)
		}
		return nil
	}
	if len(w.Password) < 8 || len(w.Password) > 63 || strings.ContainsFunc(w.Password, func(r rune) bool { return r < ' ' || r > '~' }) {
		return fmt.Errorf("%s: the password of a wireless network has 8 to 63 letters, digits and signs, without accents", where)
	}
	return nil
}

// conf is what wpa_supplicant reads. The name is in hexadecimal, and the password ends at the
// last quote of its line, so nothing in them can be taken for another setting.
func (w WiFi) conf() string {
	s := "ctrl_interface=DIR=/run/arknas-wifi/control\nupdate_config=0\nsae_pwe=2\n"
	if w.Country != "" {
		s += "country=" + w.Country + "\n"
	}
	s += "network={\n\tssid=" + hex.EncodeToString([]byte(w.Name)) + "\n"
	if w.Hidden {
		s += "\tscan_ssid=1\n"
	}
	if w.Open {
		s += "\tkey_mgmt=NONE\n"
	} else {
		s += "\tkey_mgmt=SAE WPA-PSK-SHA256 WPA-PSK\n\tieee80211w=1\n\tpsk=\"" + w.Password + "\"\n\tsae_password=\"" + w.Password + "\"\n"
	}
	return s + "}\n"
}

// Wireless are the files for wpa_supplicant, named after the card.
func (c Config) Wireless() map[string]string {
	out := map[string]string{}
	for _, l := range c.Links {
		if l.WiFi != nil && len(l.Cards) == 1 {
			out[strings.ReplaceAll(l.Cards[0], ":", "-")+".conf"] = l.WiFi.conf()
		}
	}
	return out
}

// checkAir checks what a wireless card can and can't do.
func (l Link) checkAir(where string, air []string) error {
	if l.WiFi == nil {
		if slices.ContainsFunc(l.Cards, func(m string) bool { return slices.Contains(air, m) }) {
			return fmt.Errorf("%s: choose the wireless network that its card joins", where)
		}
		return nil
	}
	if len(l.Cards) != 1 || l.Bond != "" {
		return fmt.Errorf("%s: a wireless card can't work together with others", where)
	}
	if !slices.Contains(air, l.Cards[0]) {
		return fmt.Errorf("%s: this card isn't wireless", where)
	}
	if l.Bridge || len(l.VLANs) > 0 {
		return errors.New(where + ": wireless networks only take packets from the server itself. Virtual machines and containers can't join them with addresses of their own, and there are no VLANs. Use a cable for that, or let them reach the network through the server")
	}
	return l.WiFi.valid(where)
}

// hush leaves out the passwords.
func (c Config) hush() Config {
	c.Links = slices.Clone(c.Links)
	for i, l := range c.Links {
		if l.WiFi != nil {
			w := *l.WiFi
			w.Known, w.Password = w.Password != "", ""
			c.Links[i].WiFi = &w
		}
	}
	return c
}

// recall puts the known password where none was given for the same network.
func (c Config) recall(old Config) {
	for i, l := range c.Links {
		if l.WiFi == nil {
			continue
		}
		w := *l.WiFi
		w.Known = false
		if w.Password == "" && !w.Open {
			for _, o := range old.Links {
				if o.WiFi != nil && o.WiFi.Name == w.Name {
					w.Password = o.WiFi.Password
				}
			}
		}
		c.Links[i].WiFi = &w
	}
}

func percent(dbm float64) int { return int(min(100, max(1, 2*(dbm+100)))) }

// heard reads the answer of "iw dev X scan".
func heard(text string) []Air {
	best, order := map[string]Air{}, []string{}
	var a Air
	var private, rsn, psk bool
	end := func() {
		if a.Name == "" {
			return
		}
		a.Open = !private && !rsn
		a.Works = a.Open || rsn && psk
		old, ok := best[a.Name]
		if !ok {
			order = append(order, a.Name)
		}
		if !ok || a.Percent > old.Percent {
			best[a.Name] = a
		}
	}
	for l := range strings.Lines(text) {
		if strings.HasPrefix(l, "BSS ") {
			end()
			a, private, rsn, psk = Air{}, false, false, false
			continue
		}
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "RSN:") || strings.HasPrefix(l, "WPA:") {
			rsn = true
		}
		k, v, _ := strings.Cut(l, ": ")
		v = strings.TrimSpace(v)
		switch k {
		case "freq":
			f, _ := strconv.ParseFloat(v, 64)
			a.GHz = map[bool]string{true: "2.4", false: map[bool]string{true: "5", false: "6"}[f < 5925]}[f < 3000]
		case "signal":
			n, _ := strconv.ParseFloat(strings.TrimSuffix(v, " dBm"), 64)
			a.Percent = percent(n)
		case "SSID":
			a.Name = unescape(v)
		case "capability":
			private = strings.Contains(v, "Privacy")
		case "* Authentication suites":
			psk = psk || strings.Contains(v, "PSK") || strings.Contains(v, "SAE")
		}
	}
	end()
	out := []Air{}
	for _, n := range order {
		out = append(out, best[n])
	}
	slices.SortStableFunc(out, func(a, b Air) int { return b.Percent - a.Percent })
	return out
}

// unescape turns iw's \x41 back into letters.
func unescape(s string) string {
	var b []byte
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) && s[i+1] == 'x' {
			if n, err := strconv.ParseUint(s[i+2:i+4], 16, 8); err == nil {
				b = append(b, byte(n))
				i += 3
				continue
			}
		}
		b = append(b, s[i])
	}
	if strings.Trim(string(b), "\x00") == "" || !utf8.Valid(b) {
		return "" // hidden, or a name that can't be shown
	}
	return string(b)
}
