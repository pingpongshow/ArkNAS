package firewall

import "testing"

func TestReserved(t *testing.T) {
	r := Reserved(World{SSH: 2200, Home: 8900})
	for k, want := range map[string]string{"tcp 80": "The server's pages", "tcp 443": "The server's pages", "tcp 22": "Command line (SSH)", "tcp 2200": "Command line (SSH)", "tcp 8800": "The home page", "tcp 8900": "The home page", "tcp 445": "Shares for Windows and Mac (SMB)", "udp 137": "Shares for Windows and Mac (SMB)", "tcp 20049": "Shares for Linux (NFS)", "udp 51820": "VPN", "udp 41641": "Tailscale", "tcp 5950": "Screens of virtual machines (VNC)", "udp 514": "Logs of other devices", "tcp 3493": "Battery backup for other computers"} {
		if r[k] != want {
			t.Errorf("%s: %q", k, r[k])
		}
	}
	for _, k := range []string{"tcp 8080", "udp 53", "tcp 32400", "tcp 6000"} {
		if r[k] != "" {
			t.Errorf("%s is kept by %s", k, r[k])
		}
	}
}
