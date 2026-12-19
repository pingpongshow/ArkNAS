package takeover

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"arrayinspect/internal/docker"
	"arrayinspect/internal/mover"
	"arrayinspect/internal/network"
)

func lay(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for n, s := range files {
		if err := put(filepath.Join(dir, n), []byte(s)); err != nil {
			t.Fatal(err)
		}
	}
}

// stick is a made-up one.
func stick(t *testing.T) string {
	d := t.TempDir()
	lay(t, d, map[string]string{
		"changes.txt":                        "# Version 7.1.4 2025-06-18\n",
		"config/super.dat":                   "x",
		"config/Pro.key":                     "licence",
		"config/shadow":                      "root:secret",
		"config/ssh/root/id_rsa":             "key",
		"config/wireguard/wg0.conf":          "PrivateKey=abc",
		"config/wireguard/wg1.conf":          "PrivateKey=def",
		"config/ident.cfg":                   "NAME=\"Barn\"\r\ntimeZone=\"Europe/Oslo\"\r\nWORKGROUP=\"HOME\"\r\nUSE_NTP=\"yes\"\r\nNTP_SERVER1=\"time.example.org\"\r\nNTP_SERVER2=\"\"\r\n",
		"config/share.cfg":                   "shareMoverSchedule=\"20 4 * * 1\"\n",
		"config/docker.cfg":                  "DOCKER_ENABLED=\"yes\"\nDOCKER_IMAGE_FILE=\"/mnt/user/system/docker/docker.img\"\n",
		"config/domain.cfg":                  "SERVICE=\"enable\"\nIMAGE_FILE=\"/mnt/user/system/libvirt/libvirt.img\"\n",
		"config/network-rules.cfg":           "SUBSYSTEM==\"net\", ACTION==\"add\", DRIVERS==\"?*\", ATTR{address}==\"52:54:00:00:00:02\", ATTR{type}==\"1\", NAME=\"eth0\"\n",
		"config/network.cfg":                 "IFNAME[0]=\"br0\"\nBRNAME[0]=\"br0\"\nBRNICS[0]=\"eth0\"\nPROTOCOL[0]=\"ipv4\"\nUSE_DHCP[0]=\"no\"\nIPADDR[0]=\"192.0.2.10\"\nNETMASK[0]=\"255.255.255.0\"\nGATEWAY[0]=\"192.0.2.1\"\nDNS_SERVER1=\"192.0.2.1\"\nVLANID[0,1]=\"30\"\nUSE_DHCP[0,1]=\"yes\"\nSYSNICS=\"1\"\n",
		"config/smb-extra.conf":              "[global]\nfruit:model = x\n",
		"config/plugins/a.plg":               "much",
		"config/plugins/._b.xml":             "mac",
		"config/go":                          "#!/bin/bash\n/usr/local/sbin/emhttp &\nmdcmd spindown 1\n",
		"config/plugins/dynamix/dynamix.cfg": "[parity]\nmode=\"3\"\nhour=\"30 2\"\ndotm=\"1\"\nwrite=\"NOCORRECT\"\n[notify]\nentity=\"1\"\n",
		"config/plugins/dockerMan/templates-user/my-web.xml":                   "<?xml version=\"1.0\"?>\n<Container version=\"2\"><Name>web</Name><Repository>example/web</Repository><Network>br0</Network><MyIP>192.0.2.50</MyIP><Config Name=\"c\" Target=\"/config\" Default=\"\" Mode=\"rw\" Type=\"Path\">/mnt/user/appdata/web</Config></Container>",
		"config/plugins/dockerMan/templates-user/my-gone.xml":                  "<?xml version=\"1.0\"?>\n<Container version=\"2\"><Name>gone</Name><Repository>example/gone</Repository><Network>bridge</Network></Container>",
		"config/plugins/dockerMan/templates-user/my-bad.xml":                   "nothing",
		"config/plugins/compose.manager/projects/My App/docker-compose.yml":    "services:\r\n  a:\r\n    image: x\r\n",
		"config/plugins/compose.manager/projects/My App/name":                  "My App\n",
		"config/plugins/compose.manager/projects/My App/autostart":             "true",
		"config/plugins/compose.manager/projects/My App/compose.override.yaml": "services:\r\n  a:\r\n    labels: {x: y}\r\n",
		"config/plugins/compose.manager/projects/My App/.env":                  "A=1\n",
		"config/plugins/user.scripts/schedule.json":                            `{"/boot/config/plugins/user.scripts/scripts/clean/script":{"script":"/boot/config/plugins/user.scripts/scripts/clean/script","frequency":"custom","id":"x","custom":"0 3 * * *"}}`,
		"config/plugins/user.scripts/scripts/clean/script":                     "#!/bin/bash\necho hello\n",
	})
	return d
}

func image(t *testing.T) string {
	d := t.TempDir()
	box := func(id, s string) { lay(t, d, map[string]string{"containers/" + id + "/config.v2.json": s}) }
	box("1", `{"Name":"/web","Config":{"Image":"example/web","Labels":{"net.unraid.docker.managed":"dockerman"}},"MountPoints":{"/data":{"Type":"volume","Name":"webdata","Destination":"/data"},"/tmp/x":{"Type":"volume","Name":"`+strings.Repeat("a1", 32)+`","Destination":"/tmp/x"},"/config":{"Type":"bind","Name":"","Destination":"/config"}},"NetworkSettings":{"Networks":{"br0":{"IPAddress":"192.0.2.50","Gateway":"192.0.2.1","IPPrefixLen":24,"IPAMConfig":{"IPv4Address":"192.0.2.50"}}}}}`)
	box("2", `{"Name":"/my-app-a-1","Config":{"Image":"x","Labels":{"com.docker.compose.project":"myapp"}},"MountPoints":{"/d":{"Type":"volume","Name":"myapp_d","Destination":"/d"}}}`)
	box("3", `{"Name":`)
	lay(t, d, map[string]string{"unraid-autostart": "other\nweb 15\n", "volumes/webdata/_data/f": "x"})
	return d
}

func TestCopy(t *testing.T) {
	from, to := stick(t), filepath.Join(t.TempDir(), "x")
	os.Symlink("/etc/hosts", filepath.Join(from, "config", "evil.cfg"))
	lay(t, from, map[string]string{"config/shares/big.cfg": strings.Repeat("x", mostFile+1)})
	left, err := Copy(from, to)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(left)
	if strings.Join(left, " ") != "evil.cfg shares/big.cfg" {
		t.Error(left)
	}
	size := func(n string) int64 {
		s, err := os.Stat(filepath.Join(to, "config", n))
		if err != nil {
			return -1
		}
		return s.Size()
	}
	for n, want := range map[string]int64{"Pro.key": -1, "ssh/root/id_rsa": -1, "shadow": 0, "wireguard/wg0.conf": 0, "plugins/a.plg": 0, "plugins/._b.xml": -1, "super.dat": 1, "evil.cfg": -1} {
		if got := size(n); got != want {
			t.Errorf("%s: %d, not %d", n, got, want)
		}
	}
	if _, err := Copy(t.TempDir(), to); err == nil {
		t.Error("it took an empty folder")
	}
}

func TestFound(t *testing.T) {
	to := filepath.Join(t.TempDir(), "x")
	if _, err := Copy(stick(t), to); err != nil {
		t.Fatal(err)
	}
	f, err := Load(to)
	if err != nil {
		t.Fatal(err)
	}
	if f.Name() != "barn" || f.Workgroup() != "HOME" || f.Zone() != "Europe/Oslo" || !slices.Equal(f.TimeServers(), []string{"time.example.org"}) {
		t.Error(f.Name(), f.Workgroup(), f.Zone(), f.TimeServers())
	}
	if p, note := f.Parity(); p.Every != "month" || p.Day != 1 || p.From != 150 || p.Correct || note != "" || p.Valid() != nil {
		t.Errorf("%+v %s %v", p, note, p.Valid())
	}
	if c, note, ok := f.Mover(mover.Usual); !ok || c.Every != "week" || c.Weekday != "monday" || c.At != "04:20" || note != "" {
		t.Errorf("%+v %s", c, note)
	}
	n, notes, sure := f.Network([]network.Card{{MAC: "52:54:00:00:00:01"}, {MAC: "52:54:00:00:00:02"}})
	if !sure || len(notes) > 0 || len(n.Links) != 1 || n.Links[0].Cards[0] != "52:54:00:00:00:02" || n.Links[0].At.IP4 != "192.0.2.10/24" || !n.Links[0].Bridge || len(n.Links[0].VLANs) != 1 || n.Links[0].VLANs[0].ID != 30 {
		t.Errorf("%+v %v %v", n, notes, sure)
	}

	dir := image(t)
	boxes, err := Boxes(dir)
	if err != nil || len(boxes) != 2 {
		t.Fatal(err, boxes)
	}
	apps, bad := f.Apps(boxes)
	if len(apps) != 2 || len(bad) != 1 {
		t.Fatal(apps, bad)
	}
	for _, a := range apps {
		switch a.App.Name {
		case "web":
			if a.Was == nil || !a.App.Start || a.App.Wait != 15 || !slices.Equal(a.Was.Keeps, []string{"webdata"}) || !slices.Equal(a.Was.Hidden, []string{"/tmp/x"}) {
				t.Errorf("%+v %+v", a, a.Was)
			}
			nets, _ := f.Networks([]docker.App{a.App}, boxes, func(s string) string { return s })
			if len(nets) != 1 || nets[0].Name != "br0" || !strings.HasPrefix(nets[0].Subnet, "192.0.2.0/24") {
				t.Errorf("%+v", nets)
			}
		case "gone":
			if a.Was != nil {
				t.Error("it's said to be there")
			}
		}
	}
	gs, why := f.Groups(boxes)
	if len(gs) != 1 || gs[0].Name != "myapp" || !gs[0].Start || gs[0].Env != "A=1\n" || strings.Contains(gs[0].Compose, "\r") || gs[0].Override != "services:\n  a:\n    labels: {x: y}\n" || len(why) != 0 {
		t.Errorf("%+v %v", gs, why)
	}
	if says("# nothing\nservices:\n") || !says("services:\n  a: {}\n") {
		t.Error("a second file with nothing in it")
	}
	if at, err := Volume(dir, "webdata"); err != nil || !strings.HasSuffix(at, "volumes/webdata/_data") {
		t.Error(at, err)
	}
	for _, v := range []string{"none", "../volumes/webdata", ""} {
		if _, err := Volume(dir, v); err == nil {
			t.Error(v)
		}
	}
	ss := f.ScriptList()
	if len(ss) != 2 || ss[0].When != "custom: 0 3 * * *" || ss[0].Unraid || ss[1].Name != "go" || !ss[1].Unraid || strings.Contains(ss[1].Text, "emhttp") {
		t.Errorf("%+v", ss)
	}
	if o := strings.Join(f.Others(), "\n"); !strings.Contains(o, "WireGuard") || !strings.Contains(o, "Samba") || strings.Contains(o, "Active Directory") {
		t.Error(o)
	}
}

func TestMachines(t *testing.T) {
	d, keep := t.TempDir(), t.TempDir()
	const id = "11111111-2222-3333-4444-5555555555aa"
	lay(t, d, map[string]string{
		"qemu/a.xml":           "<domain><uuid>" + id + "</uuid><os><nvram>/etc/libvirt/qemu/nvram/" + id + "_VARS-pure-efi.fd</nvram></os></domain>",
		"qemu/b.xml":           "<domain><uuid>../../../../etc/passwd/../../../aaaaaaa</uuid></domain>",
		"qemu/autostart/a.xml": "",
		"qemu/nvram/" + id + "_VARS-pure-efi-tpm.fd":            "wrong",
		"qemu/nvram/" + id + "_VARS-pure-efi.fd":                "right",
		"qemu/swtpm/tpm-states/" + id + "/tpm2/tpm2-00.permall": "chip",
	})
	vs, err := Machines(d, keep)
	if err != nil || len(vs) != 2 {
		t.Fatal(err, vs)
	}
	a, _ := os.ReadFile(vs[0].Vars)
	b, _ := os.ReadFile(vs[0].TPM)
	if string(a) != "right" || string(b) != "chip" || !vs[0].Start || vs[1].Start || vs[1].Vars != "" {
		t.Errorf("%s %s %+v", a, b, vs)
	}
}

func TestSerialUPS(t *testing.T) {
	for cfg, want := range map[string]bool{
		"SERVICE=\"enable\"\r\nUPSCABLE=\"smart\"\r\nUPSTYPE=\"apcsmart\"\r\nDEVICE=\"/dev/ttyS0\"\r\n": true,
		"SERVICE=\"enable\"\r\nUPSCABLE=\"usb\"\r\nUPSTYPE=\"usb\"\r\nDEVICE=\"\"\r\n":                  false,
		"SERVICE=\"disable\"\r\nUPSCABLE=\"simple\"\r\nUPSTYPE=\"dumb\"\r\n":                            false,
	} {
		d := t.TempDir()
		lay(t, d, map[string]string{"config/super.dat": "x", "config/plugins/dynamix.apcupsd/dynamix.apcupsd.cfg": cfg})
		f, err := Load(d)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(strings.Join(f.Others(), "\n"), "serial"); got != want {
			t.Errorf("%q: %v", cfg, got)
		}
	}
}

func TestUPS(t *testing.T) {
	for cfg, want := range map[string]string{
		// at USB, and the UPS switches off at the end. It's never shared, whatever else is written there.
		"SERVICE=\"enable\"\nUPSCABLE=\"usb\"\nUPSTYPE=\"usb\"\nDEVICE=\"\"\nBATTERYLEVEL=\"20\"\nMINUTES=\"8\"\nTIMEOUT=\"90\"\nKILLUPS=\"yes\"\nNETSERVER=\"on\"\nNISIP=\"0.0.0.0\"\n": "by USB, off at 20% charge or 8 minutes left or 2 minutes on battery, then the UPS switches off",
		"SERVICE=\"enable\"\nUPSCABLE=\"usb\"\nUPSTYPE=\"usb\"\nBATTERYLEVEL=\"100\"\nMINUTES=\"0\"\nTIMEOUT=\"0\"\nKILLUPS=\"no\"\n":                                                    "by USB, off at 95% charge",
		// watched by another computer
		"SERVICE=\"enable\"\nUPSCABLE=\"ether\"\nUPSTYPE=\"net\"\nDEVICE=\"192.0.2.7:3552\"\nBATTERYLEVEL=\"10\"\nMINUTES=\"10\"\nTIMEOUT=\"0\"\n": "at 192.0.2.7:3552 (apcupsd), off at 10% charge or 10 minutes left",
		"SERVICE=\"enable\"\nUPSCABLE=\"ether\"\nUPSTYPE=\"net\"\nDEVICE=\"nas.example\"\nBATTERYLEVEL=\"10\"\n":                                   "at nas.example:3551 (apcupsd), off at 10% charge",
		// what isn't taken over
		"SERVICE=\"enable\"\nUPSCABLE=\"smart\"\nUPSTYPE=\"apcsmart\"\nDEVICE=\"/dev/ttyS0\"\nBATTERYLEVEL=\"10\"\n":    "",
		"SERVICE=\"enable\"\nUPSCABLE=\"usb\"\nUPSTYPE=\"usb\"\nDEVICE=\"/dev/ttyUSB0\"\nBATTERYLEVEL=\"10\"\n":         "",
		"SERVICE=\"enable\"\nUPSCABLE=\"ether\"\nUPSTYPE=\"snmp\"\nDEVICE=\"192.0.2.8:161:APC\"\nBATTERYLEVEL=\"10\"\n": "",
		"SERVICE=\"enable\"\nUPSCABLE=\"ether\"\nUPSTYPE=\"net\"\nDEVICE=\"\"\nBATTERYLEVEL=\"10\"\n":                   "",
		"SERVICE=\"enable\"\nUPSCABLE=\"usb\"\nUPSTYPE=\"usb\"\nBATTERYLEVEL=\"0\"\nMINUTES=\"0\"\nTIMEOUT=\"0\"\n":     "",
		// Unraid's UPS is off
		"SERVICE=\"disable\"\nUPSCABLE=\"usb\"\nUPSTYPE=\"usb\"\nBATTERYLEVEL=\"10\"\n": "",
	} {
		d := t.TempDir()
		lay(t, d, map[string]string{"config/super.dat": "x", "config/plugins/dynamix.apcupsd/dynamix.apcupsd.cfg": cfg})
		f, err := Load(d)
		if err != nil {
			t.Fatal(err)
		}
		s, ok := f.UPS()
		if got := map[bool]string{true: UPSText(s)}[ok]; got != want {
			t.Errorf("%q:\n got %q\nwant %q", cfg, got, want)
		}
		if serial := strings.Contains(strings.Join(f.Others(), "\n"), "serial"); serial != strings.Contains(cfg, "tty") {
			t.Errorf("%q: serial %v", cfg, serial)
		}
	}
	d := t.TempDir() // without the plugin's settings
	lay(t, d, map[string]string{"config/super.dat": "x"})
	if f, err := Load(d); err != nil {
		t.Fatal(err)
	} else if _, ok := f.UPS(); ok {
		t.Error("a UPS without settings")
	}
}

// Projects that ran with Compose itself: from the file that Docker names, or from a template.
func TestProjects(t *testing.T) {
	f, err := Load(func() string {
		to := filepath.Join(t.TempDir(), "x")
		if _, err := Copy(stick(t), to); err != nil {
			t.Fatal(err)
		}
		return to
	}())
	if err != nil {
		t.Fatal(err)
	}
	lay(t, f.Dir(), map[string]string{"plugins/dockerMan/templates-user/my-tracker.xml": `<Container><Name>tracker</Name><Repository>tracker:latest</Repository></Container>`})
	was := under
	under = t.TempDir()
	defer func() { under = was }()
	lay(t, under, map[string]string{
		"mnt/docker/dinner/docker-compose.yml": "services:\r\n  app:\r\n    image: dinner:latest\r\n    volumes: [./data:/data]\r\n",
		"mnt/docker/dinner/.env":               "A=1\n",
	})
	d := t.TempDir()
	box := func(id, s, host string) {
		lay(t, d, map[string]string{"containers/" + id + "/config.v2.json": s, "containers/" + id + "/hostconfig.json": host})
	}
	label := func(project, files string) string {
		return `"com.docker.compose.project":"` + project + `","com.docker.compose.project.config_files":"` + files + `","com.docker.compose.project.working_dir":"/mnt/docker/` + project + `"`
	}
	box("1", `{"Name":"/dinner","Image":"sha256:d1","Config":{"Image":"dinner:latest","Labels":{`+label("dinner", "/mnt/docker/dinner/docker-compose.yml")+`}}}`, `{"RestartPolicy":{"Name":"unless-stopped"}}`)
	box("2", `{"Name":"/tracker","Image":"sha256:t1","Config":{"Image":"tracker:latest","Labels":{`+label("anesthesia", "")+`}}}`, `{"RestartPolicy":{"Name":"always"}}`)
	box("3", `{"Name":"/lost","Config":{"Image":"lost","Labels":{`+label("lost", "")+`}}}`, `{}`)
	box("5", `{"Name":"/web","Image":"sha256:w1","Config":{"Image":"example/web","Labels":{}}}`, `{}`)
	lay(t, d, map[string]string{"image/overlay2/repositories.json": `{"Repositories":{"dinner":{"dinner:latest":"sha256:d1"},"tracker":{"tracker:latest":"sha256:t1"},"example/web":{"example/web:latest":"sha256:w1","example/web@sha256:abc":"sha256:w1"}}}`})
	box("4", `{"Name":"/far","Config":{"Image":"far","Labels":{`+label("far", "/mnt/docker/far/compose.yml")+`}}}`, `{}`)
	boxes, err := Boxes(d)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range boxes {
		if b.Local != (b.Name == "dinner" || b.Name == "tracker") {
			t.Error(b.Name, "local", b.Local)
		}
	}
	gs, why := f.Groups(boxes)
	gs = slices.DeleteFunc(gs, func(x docker.Stack) bool { return x.Name == "myapp" }) // from the plugin
	if len(gs) != 1 || gs[0].Name != "dinner" || gs[0].Home != "/mnt/docker/dinner" || !gs[0].Start || gs[0].Env != "A=1\n" || strings.Contains(gs[0].Compose, "\r") || gs[0].Renew != "no" {
		t.Errorf("%+v", gs)
	}
	if len(why) != 1 || !strings.Contains(why["far"][0], "/mnt/docker/far/compose.yml can't be read") {
		t.Error(why)
	}
	apps, _ := f.Apps(boxes)
	i := slices.IndexFunc(apps, func(a Template) bool { return a.App.Name == "tracker" })
	if i < 0 || apps[i].Was == nil || !apps[i].App.Start || !slices.Contains(apps[i].Notes, "Made from its template, not as part of the Compose project anesthesia") || apps[i].App.Renew != "no" {
		t.Errorf("%+v", apps)
	}
	if x, why := project(Box{Group: "x", Files: []string{"/boot/x.yml"}}); why == "" {
		t.Error(x)
	}
}
