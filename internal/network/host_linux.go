package network

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Linux is the running system.
type Linux struct{}

func word(f string) string { b, _ := os.ReadFile(f); return strings.TrimSpace(string(b)) }

// Cards are the real ones.
func (Linux) Cards() []Card {
	out := []Card{}
	ps, _ := filepath.Glob("/sys/class/net/*/device")
	for _, p := range ps {
		d := filepath.Dir(p)
		c := Card{Name: filepath.Base(d), MAC: permanent(d), Plug: word(d+"/carrier") == "1"}
		if c.MAC == "" || word(d+"/type") != "1" {
			continue
		}
		c.Mbit, _ = strconv.Atoi(word(d + "/speed"))
		c.Mbit = max(0, c.Mbit)
		if at, err := os.Readlink(p + "/driver"); err == nil {
			c.Model = filepath.Base(at)
		}
		if _, err := os.Stat(d + "/phy80211"); err == nil {
			c.WiFi, c.Mbit = true, 0
			out, _ := exec.Command("iw", "dev", c.Name, "link").Output()
			for l := range strings.Lines(string(out)) {
				k, v, _ := strings.Cut(strings.TrimSpace(l), ": ")
				switch k {
				case "SSID":
					c.In = unescape(v)
				case "signal":
					n, _ := strconv.ParseFloat(strings.TrimSuffix(v, " dBm"), 64)
					c.Heard = percent(n)
				}
			}
		}
		out = append(out, c)
	}
	slices.SortFunc(out, func(a, b Card) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// permanent is a card's own address. Cards that work together show the first one's
// instead, but the bond remembers theirs.
func permanent(dir string) string {
	if m := word(dir + "/bonding_slave/perm_hwaddr"); m != "" {
		return strings.ToLower(m)
	}
	return strings.ToLower(word(dir + "/address"))
}

func run(name string, args ...string) error {
	if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
		return fmt.Errorf("%s: %s", name, strings.TrimSpace(string(out)+" "+err.Error()))
	}
	return nil
}

func (l Linux) Reload(gone []string) error {
	var bad []error
	for _, n := range gone {
		if _, err := os.Stat("/sys/class/net/" + n); err == nil {
			bad = append(bad, run("networkctl", "delete", n))
		}
	}
	bad = append(bad, run("networkctl", "reload"))
	for _, c := range l.Cards() {
		run("networkctl", "reconfigure", c.Name)
	}
	return errors.Join(bad...)
}

// Addresses are those by which other computers reach the server.
func (Linux) Addresses() []string {
	out := []string{}
	is, _ := net.Interfaces()
	for _, i := range is {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagLoopback != 0 || strings.HasPrefix(i.Name, "docker") || strings.HasPrefix(i.Name, "virbr") || strings.HasPrefix(i.Name, "br-") || strings.HasPrefix(i.Name, "veth") {
			continue
		}
		as, _ := i.Addrs()
		for _, a := range as {
			if n, ok := a.(*net.IPNet); ok && !n.IP.IsLinkLocalUnicast() {
				out = append(out, n.IP.String())
			}
		}
	}
	return out
}

// Join restarts what connects wireless cards. Without a file for them it ends at once.
func (Linux) Join(cards []string) {
	for _, n := range cards {
		run("systemctl", "--no-block", "restart", "arknas-wifi@"+n+".service")
	}
}

// Scan looks for wireless networks. A card that is busy connecting is asked again.
func (Linux) Scan(card string) ([]Air, error) {
	run("ip", "link", "set", card, "up")
	var out []byte
	var err error
	for range 5 {
		ctx, stop := context.WithTimeout(context.Background(), 15*time.Second)
		out, err = exec.CommandContext(ctx, "iw", "dev", card, "scan").Output()
		stop()
		if err == nil {
			return heard(string(out)), nil
		}
		time.Sleep(time.Second)
	}
	return nil, errors.New("the wireless card can't look for networks now. It may be switched off by a switch or in the BIOS")
}

// Connect is what the service of a wireless card runs: it connects it with the network from its
// file, and returns only if there is none.
func Connect(card, dir string) error {
	mac := permanent("/sys/class/net/" + card)
	if out, err := exec.Command("ethtool", "-P", card).Output(); err == nil { // the one it has now may be made up
		if _, a, ok := strings.Cut(strings.TrimSpace(string(out)), "Permanent address: "); ok && a != "not set" {
			mac = strings.ToLower(a)
		}
	}
	f := filepath.Join(dir, strings.ReplaceAll(mac, ":", "-")+".conf")
	if _, err := os.Stat(f); err != nil {
		return nil
	}
	return syscall.Exec("/usr/sbin/wpa_supplicant", []string{"wpa_supplicant", "-i", card, "-D", "nl80211", "-c", f}, os.Environ())
}
