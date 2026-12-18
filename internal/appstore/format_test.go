package appstore

import (
	"encoding/json"
	"os/exec"
	"slices"

	"arrayinspect/internal/firewall"
	"encoding/base64"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func useApps(t *testing.T, apps map[string]string) content {
	files := map[string][]byte{}
	for n, s := range apps {
		files["apps/"+n+".toml"] = []byte(s)
	}
	c, err := readB(Ours, "", archive(t, files))
	if err != nil {
		t.Fatal(err)
	}
	s := &Store{File: filepath.Join(t.TempDir(), "s.toml"), Dir: t.TempDir()}
	s.Load()
	s.state[Ours] = &state{got: c, here: true}
	s.mu.Lock()
	s.build()
	s.mu.Unlock()
	return c
}

const head = "title = \"T\"\nkind = \"Server\"\nabout = \"A.\"\nsource = \"https://example.org\"\n"

func TestSecretForms(t *testing.T) {
	for form, want := range map[string]string{"": `^[A-Z2-7]{26}$`, "hex64": `^[0-9a-f]{64}$`, "hex17": `^[0-9a-f]{17}$`, "len32": `^[A-Za-z0-9]{32}$`, "digits6": `^[0-9]{6}$`} {
		if s, err := makeSecret(form); err != nil || !regexp.MustCompile(want).MatchString(s) {
			t.Error(form, s, err)
		}
	}
	for form, size := range map[string]int{"base64:32": 32, "base64url:32": 32} {
		s, err := makeSecret(form)
		enc := base64.StdEncoding
		if strings.HasPrefix(form, "base64url") {
			enc = base64.URLEncoding
		}
		if b, e := enc.DecodeString(s); err != nil || e != nil || len(b) != size {
			t.Error(form, s, err, e)
		}
	}
	for _, form := range []string{"hex8", "hex1000", "digits2", "base64:4", "rsa", "len"} {
		if _, err := makeSecret(form); err == nil {
			t.Error(form, "can't be made")
		}
	}
}

func TestFormat(t *testing.T) {
	c := useApps(t, map[string]string{
		"one": head + `
[app]
image = "x/one"
user = "1000:1000"
command = "--data {data} --pass {secret:len24#admin} --key {secret:hex64#key}"
options = "--init"
port_ranges = [{ first = 50000, last = 50009, protocol = "udp", title = "Media" }]
[[app.variables]]
name = "PASSWORD"
value = "{secret:len24#admin}"
secret = true
[[app.variables]]
name = "KEY"
value = "{secret#key}"
secret = true
[[app.variables]]
name = "OTHER"
value = "{secret:base64:32}"
secret = true
[[files]]
path = "config/app.yml"
text = "zone: {zone}\npassword: {secret#admin}\nkey: {env:OTHER}\n"
[[files]]
path = "keep.txt"
text = "new"
[[files]]
path = "bin/start.sh"
text = "#!/bin/sh\n"
mode = "0755"
[[files]]
path = "keyring"
text = "k"
mode = "0600"
[owners]
"." = "` + me() + `"
"db" = "` + me() + `"
`,
		"bad1": head + "[app]\nimage = \"x\"\nuser = \"a b\"\n",
		"bad2": head + "[app]\nimage = \"x\"\nport_ranges = [{ first = 1, last = 1000, protocol = \"udp\" }]\n",
		"bad3": head + "[app]\nimage = \"x\"\n[[files]]\npath = \"../x\"\ntext = \"\"\n",
		"bad4": head + "[app]\nimage = \"x\"\n[owners]\n\"/etc\" = \"0:0\"\n",
		"bad5": head + "[app]\nimage = \"x\"\ncommand = \"{secret:hex64#a} {secret:len32#a}\"\n",
		"bad7": head + "[app]\nimage = \"x\"\n[[files]]\npath = \"a\"\ntext = \"\"\nmode = \"4755\"\n",
		"bad8": head + "[app]\nimage = \"x\"\n[[files]]\npath = \"a\"\ntext = \"\"\nmode = \"0666\"\n",
		"bad6": head + "[group]\ncompose = \"services: {}\"\n[[group.asks]]\nname = \"A\"\ntitle = \"A\"\nkind = \"password\"\n",
	})
	if len(c.skipped) != 8 {
		t.Error(c.skipped)
	}
	r, err := Prepare("one", Around{Zone: "Europe/Berlin", Data: "/d"})
	if err != nil {
		t.Fatal(err)
	}
	a := r.App
	pass := a.Vars[0].Value
	if len(pass) != 24 || !strings.Contains(a.Command, "--data /d/one --pass "+pass+" --key ") || a.Options != "--user 1000:1000 --init" || len(a.Ports) != 10 || a.Ports[9].Outside != 50009 || a.Ports[0].Protocol != "udp" {
		t.Errorf("%+v", a)
	}
	if err := a.Valid(); err != nil {
		t.Error(err)
	}
	// A newer version keeps its secrets, its name and so its own folder.
	n, err := Prepare("one", Around{Data: "/d", Names: []string{"one"}, Self: "one", Was: a})
	if err != nil || n.App.Command != a.Command || len(a.Vars[1].Value) != 64 || !strings.HasSuffix(a.Command, a.Vars[1].Value) {
		t.Errorf("%+v %v", n.App, err)
	}
	if b, says := Newer(*a, *n.App); b.Vars[0].Value != pass || strings.Contains(strings.Join(says, " "), pass) {
		t.Error(says)
	}
	// Its files are put into its own folder, once.
	data := t.TempDir()
	os.MkdirAll(filepath.Join(data, "one"), 0o755)
	os.WriteFile(filepath.Join(data, "one", "keep.txt"), []byte("mine"), 0o644)
	if err := Lay("arknas/one", "one", Around{Zone: "Europe/Berlin", Data: data}, Values(*a)); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(data, "one", "config", "app.yml"))
	if string(b) != "zone: Europe/Berlin\npassword: "+pass+"\nkey: "+a.Vars[2].Value+"\n" {
		t.Error(string(b))
	}
	if b, _ := os.ReadFile(filepath.Join(data, "one", "keep.txt")); string(b) != "mine" {
		t.Error("a file that is there stays", string(b))
	}
	for f, want := range map[string]os.FileMode{"config/app.yml": 0o644, "bin/start.sh": 0o755, "keyring": 0o600} {
		if s, err := os.Stat(filepath.Join(data, "one", f)); err != nil || s.Mode().Perm() != want {
			t.Error(f, s.Mode(), err)
		}
	}
	if s, err := os.Stat(filepath.Join(data, "one", "db")); err != nil || !s.IsDir() {
		t.Error("its folders are made", err)
	}
	// A link isn't followed.
	other := t.TempDir()
	os.Symlink(other, filepath.Join(data, "two"))
	if err := Lay("arknas/one", "two", Around{Data: data}, Values(*a)); err == nil {
		t.Error("a link was followed")
	}
	if l, _ := os.ReadDir(other); len(l) != 0 {
		t.Error(l)
	}
}

func me() string { return strconv.Itoa(os.Getuid()) + ":" + strconv.Itoa(os.Getgid()) }

// Programs that use each part of the format, right and wrong: check.py and Lint say the same of
// them.
var fixtures = map[string]string{
	"keys": head + `
[group]
compose = """
services:
  app:
    image: x/app
    ports: ["${PORT}:80"]
    labels:
      org.arknas.webui: "http://[IP]:[PORT:${PORT}]/"
    environment:
      JWKS: ${JWKS}
      HASH: ${HASH}
"""
env = """
PORT=8080
PASSWORD={secret:len24#pw}
JWKS={secret:rsa2048#jwt.jwks}
VAPID={secret:vapid#v}
VAPID_PUBLIC={secret#v.public}
HASH={hash:bcrypt:PASSWORD}
"""
[[files]]
path = "tls/key.pem"
text = "{secret:cert:{host}#tls}"
mode = "0600"
[[files]]
path = "tls/cert.pem"
text = "{secret#tls.cert}"
[[setup]]
title = "Make the administrator"
service = "app"
command = ["app", "admin", "--password", "{env:PASSWORD}", "--hash", "{hash:argon2id:PASSWORD}"]
timeout = 300
`,
	"pemenv": head + `
[group]
no_page = true
compose = "services:\n  db:\n    image: x/db\n"
env = "KEY={secret:ec256#k}\nPUB={secret#k.public}\n"
`,
	"badsetup": head + `
[group]
no_page = true
compose = "services:\n  db:\n    image: x/db\n"
env = "A=1\n"
[[setup]]
title = "One"
service = "web"
command = ["db", "{env:B}", "{secret}", "{what}"]
`,
	"badhash": head + `
[app]
image = "x/one"
[[app.variables]]
name = "H"
value = "{hash:md5:P}"
[[app.variables]]
name = "G"
value = "{hash:bcrypt:NOBODY}"
`,
	"home": head + `
[app]
image = "x/hue"
home = true
[[app.ports]]
outside = 80
inside = 80
protocol = "tcp"
[[app.ports]]
outside = 443
inside = 443
protocol = "tcp"
`,
	"more": "show = [\"ADMIN\"]\n" + head + `
[app]
image = "x/more"
[[app.ports]]
outside = 8125
inside = 80
protocol = "tcp"
local = true
[[app.variables]]
name = "ADMIN"
value = "{secret:len20#admin}"
secret = true
[[app.variables]]
name = "ADMIN_HASH"
value = "{hash:pbkdf2:ADMIN}"
[[app.variables]]
name = "PRIVATE_KEY"
value = "{secret:nacl#n}"
secret = true
[[app.variables]]
name = "PUBLIC_KEY"
value = "{secret#n.public}"
[[setup]]
title = "Token"
command = ["more", "token"]
show = "Its token"
wait_port = 80
wait_path = "/up"
wait_time = 600
[[setup]]
title = "Sign in"
interactive = true
entrypoint = ["python", "-m", "more"]
command = ["auth", "--user", "{env:ADMIN}"]
`,
	"signer": "show = [\"PASS\"]\n" + head + `
[group]
no_page = true
compose = "services:\n  web:\n    image: x/sign\n    ports: [\"127.0.0.1:${PORT}:3000\"]\n"
env = "PORT=3000\nPASS={secret:len24#pw}\nCERT={secret:cert:sign.example#c.p12:pw}\n"
`,
	"p12pass": head + `
[group]
no_page = true
compose = "services:\n  web:\n    image: x/sign\n"
env = "CERT={secret:cert:sign.example#c.p12:pw}\n"
[[files]]
path = "pw"
text = "{secret:len24#pw}"
`,
	"onefile": head + `
[app]
image = "x/one"
[[files]]
path = "a.pem"
text = "{secret#k.public}"
[[app.variables]]
name = "K"
value = "key {secret:ec256#k}"
`,
}

func TestCheckAgreesOnFixtures(t *testing.T) {
	script := filepath.Join(listFolder(), "check.py")
	b, err := os.ReadFile(script)
	if err != nil {
		t.Skip("check.py isn't here")
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("no python3")
	}
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "apps"), 0o755)
	os.WriteFile(filepath.Join(dir, "check.py"), b, 0o644)
	for n, s := range fixtures {
		os.WriteFile(filepath.Join(dir, "apps", n+".toml"), []byte(s), 0o644)
	}
	out, _ := exec.Command("python3", filepath.Join(dir, "check.py"), "--json").Output()
	var said []Problem
	if err := json.Unmarshal(out, &said); err != nil {
		t.Fatal(err, string(out))
	}
	c := useApps(t, fixtures)
	if len(c.skipped) > 0 {
		t.Fatal(c.skipped)
	}
	set := func(l []Problem) []string {
		var out []string
		for _, p := range l {
			if slices.Contains(Shared, p.Rule) || p.Rule == "read" {
				out = append(out, p.ID+" "+p.Rule)
			}
		}
		slices.Sort(out)
		return slices.Compact(out)
	}
	got, want := set(said), set(Lint(firewall.Reserved(firewall.World{})))
	if !slices.Equal(got, want) {
		t.Errorf("check.py: %v\nLint:     %v", got, want)
	}
	// What is wrong is found.
	for _, x := range []string{"pemenv keys", "badsetup setup", "badhash hash", "onefile secret-shared", "p12pass secret-shared"} {
		if !slices.Contains(want, x) {
			t.Error("not found:", x)
		}
	}
	for _, x := range want {
		if strings.HasPrefix(x, "keys ") || strings.HasPrefix(x, "home ") || strings.HasPrefix(x, "more ") || strings.HasPrefix(x, "signer ") {
			t.Error("found wrong:", x)
		}
	}
}

func TestHome(t *testing.T) {
	useApps(t, fixtures)
	r, err := Prepare("home", Around{Home: "home", HomeAddress: "192.168.1.254", HomeSubnet: "192.168.1.0/24", Ports: map[string]bool{"tcp 80": true, "tcp 443": true}})
	if err != nil || r.App.Network != "home" || r.App.Address != "192.168.1.254" || len(r.Taken) != 0 || r.Home == nil || r.Home.Network != "home" || r.Home.Reach {
		t.Errorf("%+v %+v %v", r.App, r.Home, err)
	}
	if err := r.App.Valid(); err != nil {
		t.Error(err)
	}
	if r, _ := Prepare("home", Around{}); r.App.Network != "bridge" || r.Home == nil || r.Home.Network != "" {
		t.Error("without a home network, it says so", r.Home)
	}
}

func TestEmptyValues(t *testing.T) {
	vars := "[app]\nimage = \"x\"\n" +
		"[[app.variables]]\nname = \"DOMAIN\"\nvalue = \"\"\n" +
		"[[app.variables]]\nname = \"PASSWORD\"\nvalue = \"\"\nempty = true\n" +
		"[[app.variables]]\nname = \"MODE\"\nvalue = \"on\"\n" +
		"[[app.variables]]\nname = \"KEY\"\nvalue = \"\"\nrequired = true\n"
	c := useApps(t, map[string]string{"blank": head + vars, "bad": head + "[app]\nimage = \"x\"\n[[app.variables]]\nname = \"A\"\nvalue = \"\"\nrequired = true\nempty = true\n"})
	if len(c.skipped) != 1 || !strings.Contains(c.skipped[0], "required and passed when empty") {
		t.Error(c.skipped)
	}
	r, err := Prepare("blank", Around{Data: "/d"})
	if err != nil {
		t.Fatal(err)
	}
	a := *r.App
	// Every value is still there to be filled in, and the required one stays required.
	if len(a.Vars) != 4 || !a.Vars[3].Required || a.From != Ours+"/blank" {
		t.Fatalf("%+v", a)
	}
	l := a.Line()
	if strings.Contains(l, "DOMAIN") || !strings.Contains(l, "-e PASSWORD=") || !strings.Contains(l, "-e MODE=on") || strings.Contains(l, "KEY") {
		t.Error(l)
	}
	a.Vars[0].Value, a.Vars[3].Value = "example.org", "k"
	if l := a.Line(); !strings.Contains(l, "-e DOMAIN=example.org") || !strings.Contains(l, "-e KEY=k") {
		t.Error(l)
	}
	// The same made by hand passes all of them, as before.
	a.From, a.Vars[0].Value = "", ""
	if l := a.Line(); !strings.Contains(l, "-e DOMAIN=") {
		t.Error(l)
	}
	// A newer entry says again which are passed when empty.
	old := *r.App
	old.Vars = slices.Clone(old.Vars)
	old.Vars[1].Empty = false
	if b, _ := Newer(old, *r.App); !b.Vars[1].Empty {
		t.Error(b.Vars)
	}
}
