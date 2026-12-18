package docker

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestWords(t *testing.T) {
	for s, want := range map[string][]string{
		"":                     nil,
		" a  b ":               {"a", "b"},
		`--x="a b" 'c\d' e\ f`: {"--x=a b", `c\d`, "e f"},
		`"" x`:                 {"", "x"},
		`"a\"b"`:               {`a"b`},
	} {
		if got, err := words(s); err != nil || !slices.Equal(got, want) {
			t.Errorf("%q: %q %v", s, got, err)
		}
	}
	for _, s := range []string{`"a`, `'`, `a\`} {
		if _, err := words(s); err == nil {
			t.Errorf("%q is accepted", s)
		}
	}
	for _, w := range []string{"a b", "it's", `x"y`, "", "plain"} {
		if got, err := words(quote(w)); err != nil || len(got) != 1 || got[0] != w {
			t.Errorf("%q becomes %q", w, got)
		}
	}
}

func TestOptions(t *testing.T) {
	s := Spec{Labels: map[string]string{}}
	if err := s.options(`--cap-add=NET_ADMIN --device /dev/dri:/dev/dri -e TZ=UTC -v /mnt/user/a:/a:ro -p 127.0.0.1:8000-8001:80-81/udp --shm-size 1g --memory-swap=-1 --gpus all --ulimit nofile=1024:2048 --log-opt max-size=10m --health-cmd 'curl -f x || exit 1' --health-interval=30s --sysctl="net.x=1" --init --cpus=1.5 --runtime=nvidia -it`); err == nil {
		t.Error("-it is one word that it doesn't know, but it said nothing")
	}
	s = Spec{Labels: map[string]string{}}
	if err := s.options(`--cap-add=NET_ADMIN --device /dev/dri:/dev/dri -e TZ=UTC -v /mnt/user/a:/a:ro -p 127.0.0.1:8000-8001:80-81/udp --shm-size 1g --memory-swap=-1 --gpus all --ulimit nofile=1024:2048 --log-opt max-size=10m --health-cmd 'curl -f x || exit 1' --health-interval=30s --sysctl="net.x=1" --init --cpus=1.5 --runtime=nvidia -i -t`); err != nil {
		t.Fatal(err)
	}
	h := s.HostConfig
	if h.CapAdd[0] != "NET_ADMIN" || h.Devices[0].PathInContainer != "/dev/dri" || s.Env[0] != "TZ=UTC" || !h.Mounts[0].ReadOnly || h.PortBindings["81/udp"][0] != (Binding{"127.0.0.1", "8001"}) ||
		h.ShmSize != 1<<30 || h.MemorySwap != -1 || h.DeviceRequests[0].Count != -1 || h.Ulimits[0].Hard != 2048 || h.LogConfig.Config["max-size"] != "10m" || s.Healthcheck.Interval != 30e9 || h.Sysctls["net.x"] != "1" || !*h.Init || h.NanoCpus != 15e8 || !s.Tty {
		t.Errorf("%+v", s)
	}
	for _, bad := range []string{"--unknown", "--restart always", "--shm-size x", "word", "-v /etc/arknas:/x", "-v /:/host", "--mount type=bind,source=/mnt,target=/x", "--memory", "--label org.arknas.app=x", "--publish 1-3:1-2", "--pids-limit x", "--security-opt seccomp=/mnt/user/x", "--init=maybe"} {
		s := Spec{Labels: map[string]string{}}
		if err := s.options(bad); err == nil {
			t.Error("accepted:", bad)
		}
	}
}

func TestValid(t *testing.T) {
	good := New("plex")
	good.Image = "lscr.io/linuxserver/plex:latest"
	good.Folders = []Folder{{Outside: "/mnt/cache/appdata/plex", Inside: "/config"}}
	if err := good.Valid(); err != nil {
		t.Fatal(err)
	}
	for what, change := range map[string]func(*App){
		"name":        func(a *App) { a.Name = "../x" },
		"image":       func(a *App) { a.Image = "x y" },
		"our folder":  func(a *App) { a.Folders[0].Outside = "/etc/arknas/tls" },
		"everything":  func(a *App) { a.Folders[0].Outside = "/" },
		"drives":      func(a *App) { a.Folders[0].Outside = "/mnt" },
		"relative":    func(a *App) { a.Folders[0].Inside = "config" },
		"address":     func(a *App) { a.Address = "192.168.1.5" },
		"twice":       func(a *App) { a.Ports = []Port{{80, 1, "tcp", Help{}, false}, {80, 2, "tcp", Help{}, false}} },
		"port":        func(a *App) { a.Ports = []Port{{80, 70000, "tcp", Help{}, false}} },
		"device":      func(a *App) { a.Devices = []Device{{Outside: "/dev/../etc/shadow"}} },
		"options":     func(a *App) { a.Options = "--what" },
		"restart":     func(a *App) { a.Restart = "perhaps" },
		"variable":    func(a *App) { a.Vars = []Variable{{Name: "a=b"}} },
		"container":   func(a *App) { a.Network = "container:" },
		"host + more": func(a *App) { a.Network = "host"; a.Links = []Link{{Network: "x"}} },
	} {
		a := good
		a.Folders = slices.Clone(good.Folders)
		change(&a)
		if a.Valid() == nil {
			t.Error("accepted:", what)
		}
	}
	a := good
	a.Start, a.Comment, a.Restart = true, "x", "never"
	a.Folders = []Folder{{Outside: "/mnt/cache/appdata/plex", Inside: "/config", Help: Help{Title: "Settings"}}}
	if a.Version() != good.Version() {
		t.Error("it would be made anew, although nothing in it changes")
	}
	a.Vars = []Variable{{Name: "PASS", Value: "x", Secret: true}}
	if a.Version() == good.Version() {
		t.Error("a change isn't noticed")
	}
	b := a.hide()
	if b.Vars[0].Value != Hidden || a.Vars[0].Value != "x" {
		t.Error("secrets are shown")
	}
	if b.unhide(a); b.Vars[0].Value != "x" {
		t.Error("the secret is lost")
	}
}

func TestPage(t *testing.T) {
	a := App{Web: "http://[IP]:[PORT:8080]/web", Network: "bridge", Ports: []Port{{Outside: 9090, Inside: 8080, Protocol: "tcp"}}}
	if p := a.Page("attic", ""); p != "http://attic:9090/web" {
		t.Error(p)
	}
	if p := a.Page("attic", "192.168.1.9"); p != "http://192.168.1.9:8080/web" {
		t.Error(p)
	}
	a.Network = "host"
	if p := a.Page("attic", ""); p != "http://attic:8080/web" {
		t.Error(p)
	}
}

const sample = `<?xml version="1.0"?>
<Container version="2">
  <Name>Media-Server</Name>
  <Repository>example/media:latest</Repository>
  <Network>br0</Network>
  <MyIP>192.168.1.77</MyIP>
  <Shell>bash</Shell>
  <Privileged>false</Privileged>
  <Overview>Shows &lt;b&gt;films&lt;/b&gt;.&#xD;
    [b]And[/b] more &amp; more.</Overview>
  <WebUI>http://[IP]:[PORT:32400]/web</WebUI>
  <Icon>https://example.org/icon.png</Icon>
  <Support>https://example.org/forum</Support>
  <Project>javascript:alert(1)</Project>
  <DonateLink>https://example.org/give</DonateLink>
  <ExtraParams>--restart=unless-stopped --device=/dev/dri --hostname box --memory 2g</ExtraParams>
  <PostArgs>serve --all &amp;&amp; docker network connect proxy Media-Server &amp;&amp; echo hi</PostArgs>
  <CPUset>0,2</CPUset>
  <Config Name="Web" Target="32400" Default="32400" Mode="tcp" Description="" Type="Port" Display="always" Required="true" Mask="false">32401</Config>
  <Config Name="Settings" Target="/config" Default="" Mode="rw" Description="Where settings are" Type="Path" Display="advanced" Required="true" Mask="false">/mnt/user/appdata/media</Config>
  <Config Name="Films" Target="/films" Default="" Mode="ro,slave" Description="" Type="Path" Display="always" Required="false" Mask="false">/mnt/disks/films</Config>
  <Config Name="Not given" Target="/x" Default="" Mode="rw" Description="" Type="Path" Display="always" Required="false" Mask="false"></Config>
  <Config Name="Key" Target="API_KEY" Default="" Mode="" Description="" Type="Variable" Display="always" Required="false" Mask="true">secret</Config>
  <Config Name="Kind" Target="KIND" Default="one|two" Mode="" Description="" Type="Variable" Display="always" Required="false" Mask="false"/>
  <Config Name="Label" Target="a.b" Default="" Mode="" Description="" Type="Label" Display="always" Required="false" Mask="false">c</Config>
</Container>`

func TestUnraid(t *testing.T) {
	a, notes, err := FromUnraid([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	if a.Network != "br0" || a.Address != "192.168.1.77" || a.Restart != "always" || a.Memory != 2048 || a.Options != "--device=/dev/dri --hostname=box" || a.Command != "serve --all" || a.CPUs != "0,2" || a.Shell != "bash" || a.Comment != "Shows films . And more & more." {
		t.Errorf("%+v", a)
	}
	if a.Pages != (Pages{Support: "https://example.org/forum", Donate: "https://example.org/give"}) {
		t.Errorf("%+v", a.Pages)
	}
	if !reflect.DeepEqual(a.Links, []Link{{Network: "proxy"}}) || a.Ports[0].Outside != 32401 || a.Ports[0].Inside != 32400 || !a.Folders[1].ReadOnly || !a.Folders[1].Follow || len(a.Folders) != 2 || !a.Folders[0].Advanced || !a.Vars[0].Secret || a.Vars[1].Value != "one" || a.Labels["a.b"] != "c" {
		t.Errorf("%+v", a)
	}
	all := strings.Join(notes, "\n")
	for _, w := range []string{"echo hi", "/mnt/disks/films", "br0", "proxy"} {
		if !strings.Contains(all, w) {
			t.Errorf("nothing about %s in %s", w, all)
		}
	}
	old := `<Container><Name>xx</Name><Repository>a/b</Repository><Networking><Mode>bridge</Mode><Publish><Port><HostPort>80</HostPort><ContainerPort>8080</ContainerPort><Protocol>tcp</Protocol></Port></Publish></Networking><Data><Volume><HostDir>/mnt/user/a/</HostDir><ContainerDir>/a</ContainerDir><Mode>rw</Mode></Volume></Data><Environment><Variable><Name>A</Name><Value>1</Value></Variable></Environment></Container>`
	a, notes, err = FromUnraid([]byte(old))
	if err != nil || len(notes) > 0 || a.Ports[0].Inside != 8080 || a.Folders[0].Outside != "/mnt/user/a" || a.Vars[0].Value != "1" {
		t.Errorf("%+v %v %v", a, notes, err)
	}
	if _, _, err := FromUnraid([]byte("<html></html>")); err == nil {
		t.Error("a web page was accepted")
	}
}

func TestRisks(t *testing.T) {
	a := New("xx")
	a.Image = "x"
	a.Options = "-v /var/run/docker.sock:/var/run/docker.sock --pid host -v /mnt/user:/all -v /etc/localtime:/etc/localtime:ro"
	a.Full = true
	if r := a.Risks(); len(r) != 4 {
		t.Error(r)
	}
	for o, n := range map[string]int{"--device /dev/sda": 1, "--device /dev/dri": 0, "--device /dev/ttyUSB0": 0, "--cap-add CAP_SYS_ADMIN": 1, "--cap-add sys_admin": 1, "--cap-add SYS_MODULE": 1, "--cap-add NET_ADMIN": 0,
		"--security-opt apparmor=unconfined": 1, "--security-opt seccomp:unconfined": 1, "--security-opt no-new-privileges": 0, "--ipc host": 1, "-v /mnt/cache:/x": 1, "-v /mnt/cache:/x:ro": 0, "-v /mnt/cache/appdata/x:/x": 0,
		"-v /etc/shadow:/x:ro": 1, "-v /sys:/x:ro": 0, "-v /run/dbus/system_bus_socket:/x:ro": 1, "-v /run/udev:/x:ro": 0,
		"-v /home/x:/x": 1, "--device-cgroup-rule='c 8:* rwm'": 1} {
		a := New("xx")
		a.Image, a.Options = "x", o
		if err := a.Valid(); err != nil {
			t.Error(o, err)
		}
		if r := a.Risks(); len(r) != n {
			t.Error(o, r)
		}
	}
	for _, o := range []string{"--runtime runc", "-v /mnt/cache/.arknas-docker:/x", "-v /var/run/arknas:/x", "-v /proc/1/root:/x", "-v /mnt/user/a/../../cache/.arknas-vms:/x"} {
		a := New("xx")
		a.Image, a.Options = "x", o
		if err := a.Valid(); err == nil {
			t.Error(o, "was accepted")
		}
	}
}

func TestNameServer(t *testing.T) {
	s, err := App{Name: "x", Image: "x", Network: "bridge", Options: "-p 127.0.0.1:53:54/udp", Ports: []Port{{Outside: 53, Inside: 53, Protocol: "udp"}, {Outside: 80, Inside: 80, Protocol: "tcp"}}}.spec()
	if err != nil {
		t.Fatal(err)
	}
	s.nameServer(nil)
	if b := s.HostConfig.PortBindings; len(b["53/udp"]) != 1 || b["53/udp"][0].HostIp != "" {
		t.Error(b)
	}
	s.nameServer([]string{"10.0.0.5", "10.0.0.6"})
	if b := s.HostConfig.PortBindings; len(b["53/udp"]) != 2 || b["53/udp"][1] != (Binding{"10.0.0.6", "53"}) || b["54/udp"][0].HostIp != "127.0.0.1" || b["80/tcp"][0].HostIp != "" {
		t.Error(b)
	}
}

func TestEmptyValues(t *testing.T) {
	vars := []Variable{{Name: "DOMAIN"}, {Name: "PASSWORD", Empty: true}, {Name: "TZ_X", Value: "x"}}
	for _, c := range []struct {
		from string
		want []string
	}{
		{"", []string{"DOMAIN=", "PASSWORD=", "TZ_X=x"}},        // made by hand: all, as before
		{"arknas/vaultwarden", []string{"PASSWORD=", "TZ_X=x"}}, // from a list: empty ones only if they say so
	} {
		a := App{Name: "x", Image: "x", Network: "bridge", Vars: vars, From: c.from}
		s, err := a.spec()
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(s.Env, c.want) {
			t.Errorf("from %q: %v, not %v", c.from, s.Env, c.want)
		}
		l := a.Line()
		if strings.Contains(l, "DOMAIN") != (c.from == "") || !strings.Contains(l, "PASSWORD=") {
			t.Errorf("from %q: %s", c.from, l)
		}
	}
}
