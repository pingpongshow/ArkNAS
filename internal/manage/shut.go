package manage

import (
	"os"
	"path/filepath"

	"github.com/BurntSushi/toml"

	"arrayinspect/internal/notify"
)

// Up to 1.3.0, names could be reached from the internet, by "Public addresses". That is gone:
// ArkNAS opens nothing to the internet any more. A router that still passes the ports on would
// now lead to all pages, so a server that used it goes on refusing everybody from there.

// Guard is for the web part.
type Guard struct {
	Shut bool `json:"shut"` // who comes from the internet is refused
}

// WasPublic says whether names were public, as the settings of then say. What can't be read
// counts as yes.
func WasPublic(config string) bool {
	var x struct {
		On bool `toml:"on"`
	}
	_, err := toml.DecodeFile(filepath.Join(config, "public.toml"), &x)
	return err != nil && !os.IsNotExist(err) || x.On
}

func (s *Server) shutFacts(add func(key string, l notify.Level, title, text, do, page string)) {
	if WasPublic(s.Config) {
		add("network:public gone", notify.Warning, "Public addresses are switched off for good", "Your names answer only at home and over the VPN now.", "Take the forwarding of ports 80 and 443 out of your router. From outside, use the VPN or Tailscale", "/settings/vpn")
	}
}

// The certificates of then have private keys. A backup isn't encrypted, so they stay out of it.
func init() { not = append(not, "public") }
