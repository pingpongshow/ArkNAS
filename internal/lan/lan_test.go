package lan

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"arrayinspect/internal/share"
	"arrayinspect/internal/users"
)

func want() Want {
	s := func(n string, f func(*share.Share)) share.Share { x := share.Usual(n); f(&x); return x }
	return Want{Care: Usual, Host: "tower.home", Seed: "1", Run: "/run/x", At: "/mnt/user", Users: []users.Account{
		{User: users.User{Name: "anna", Number: 1000}, Login: "anna", Hash: strings.Repeat("A", 32)},
		{User: users.User{Name: "backup", Number: 1001}, Login: "u-backup", Hash: strings.Repeat("B", 32)},
		{User: users.User{Name: "new", Number: 1002}, Login: "new"},
	}, Shares: []share.Share{
		s("Open", func(x *share.Share) { x.SMB.Export, x.SMB.Security, x.SMB.Write = "yes", "public", []string{"anna"} }),
		s("Films", func(x *share.Share) {
			x.Comment = "100%U \\"
			x.SMB = share.SMB{Export: "hidden", Security: "secure", Write: []string{"backup"}, Read: []string{"anna"}, Names: "lower", MaxSize: "0"}
			x.NFS = share.NFS{Export: "yes", Security: "secure", Write: []string{"10.0.0.5"}}
		}),
		s("My files", func(x *share.Share) {
			x.SMB = share.SMB{Export: "yes", Security: "private", Write: []string{"anna", "left"}, Read: []string{"backup"}, TimeMachine: true, MaxSize: "500GB", Names: "auto"}
			x.NFS = share.NFS{Export: "yes", Security: "private", Read: []string{"10.0.0.0/24"}, Owners: true}
		}),
		s("Nobody", func(x *share.Share) {
			x.SMB.Export, x.SMB.Write = "yes", []string{"left"}
			x.NFS.Export = "yes"
		}),
		s("Off", func(*share.Share) {}),
	}}
}

func part(conf, name string) string {
	_, b, _ := strings.Cut(conf, "["+name+"]\n")
	b, _, _ = strings.Cut(b, "\n[")
	return b
}

func TestMake(t *testing.T) {
	f := Make(want())
	has := func(where, text string, lines ...string) {
		t.Helper()
		for _, l := range lines {
			if not := strings.HasPrefix(l, "!"); strings.Contains(text, strings.TrimPrefix(l, "!")) == not {
				t.Errorf("%s: %s in\n%s", where, l, text)
			}
		}
	}
	has("global", part(f.SMB, "global"), "netbios name = TOWERHOME\n", "workgroup = WORKGROUP", "map to guest = Bad User", "server min protocol = SMB2_02", "guest account = shared")
	has("Open", part(f.SMB, "Open"), "guest ok = yes", "read only = no", "!write list", "!valid users", "browseable = yes")
	has("Films", part(f.SMB, "Films"), "comment = 100 U\n", "guest ok = yes", "read only = yes", `write list = "u-backup"`, "!valid users", "browseable = no", "preserve case = no")
	has("My files", part(f.SMB, "My files"), "path = /mnt/user/My files\n", "guest ok = no", "read only = yes", `write list = "anna"`+"\n", `valid users = "anna", "u-backup"`, "fruit:time machine = yes", "max size = 476837M")
	has("all", f.SMB, "![Nobody]", "![Off]")
	if f.Names != "u-backup = backup\n" {
		t.Error(f.Names)
	}
	has("passwords", f.Passwords, "anna:1000:", ":"+strings.Repeat("B", 32)+":", "!new")
	has("exports", f.Exports, "/mnt/user/Films -sync", " 10.0.0.5(rw,all_squash) *(ro,all_squash)\n", `/mnt/user/My\040files -sync`, " 10.0.0.0/24(ro,root_squash)\n", "!Nobody")
	has("announce", f.Announce, "dk0=adVN=My files,adVF=0x82", "_smb._tcp", "!Films")
	if len(f.Notes) != 2 || !strings.Contains(f.Notes[0], "Nobody") {
		t.Error(f.Notes)
	}
	if strings.Count(f.Exports, "fsid=") != 2 || SID("1") != SID("1") || SID("1") == SID("2") || uuid("1", "a") == uuid("1", "b") {
		t.Error("numbers")
	}
	w := want()
	w.SMB.Enabled, w.NFS.Enabled = false, false
	if f := Make(w); f.SMB+f.Exports+f.Announce != "" {
		t.Error(f)
	}
}

// Whoever loses a right has to be sent away.
func TestAltered(t *testing.T) {
	w := want()
	a := Make(w).SMB
	w.Shares[0].SMB.Security = "secure"
	w.Shares[1].SMB.Export = "no"
	if got := Altered(a, Make(w).SMB); !slices.Equal(got, []string{"Films", "Open"}) {
		t.Error(got)
	}
	w = want()
	w.Users = w.Users[1:] // anna is gone
	if got := Altered(a, Make(w).SMB); !slices.Equal(got, []string{"My files"}) {
		t.Error(got)
	}
}

func TestNetbios(t *testing.T) {
	for in, out := range map[string]string{"nas": "NAS", "a-very-long-name-x": "A-VERY-LONG-NAM", "---": "ARKNAS", "büro": "BRO"} {
		if n := netbios(in); n != out {
			t.Error(in, n)
		}
	}
}

func TestDirect(t *testing.T) {
	ds := []Direct{{Name: "disk1", Write: []string{"anna"}}, {Name: "disk2", Read: []string{"left"}}, {Name: "fast", Read: []string{"backup"}}, {Name: "away", Read: []string{"anna"}}}
	if err := ValidDirect(ds); err != nil {
		t.Fatal(err)
	}
	if ValidDirect([]Direct{{Name: "disk1"}}) == nil || ValidDirect(append(ds, ds[0])) == nil {
		t.Error("nobody chosen, or twice the same")
	}
	w := want()
	w.AddDirect(ds, map[string]string{"disk1": "/mnt/disk1", "disk2": "/mnt/disk2", "fast": "/mnt/fast"})
	f := Make(w)
	if p := part(f.SMB, "disk1"); !strings.Contains(p, "path = /mnt/disk1\n") || !strings.Contains(p, "guest ok = no") || !strings.Contains(p, `valid users = "anna"`) {
		t.Error(p)
	}
	if p := part(f.SMB, "fast"); !strings.Contains(p, "read only = yes") || strings.Contains(p, "write list") {
		t.Error(p)
	}
	if strings.Contains(f.SMB, "[disk2]") || strings.Contains(f.SMB, "[away]") || strings.Contains(f.Exports, "disk1") {
		t.Error("offered without a person, without being there, or with NFS")
	}
	if len(want().Shares) == len(w.Shares) {
		t.Error("nothing was added")
	}
}

func TestDomain(t *testing.T) {
	d := Domain{Realm: "AD.EXAMPLE.COM", Short: "AD"}
	s := share.Usual("Films")
	s.SMB.Export, s.SMB.Write, s.SMB.Read = "yes", []string{"anna", `AD\ben`, `OTHER\eve`}, []string{`@AD\Domain Users`}
	w := Want{Care: Usual, Host: "attic", Run: "/r", At: "/mnt/user", Shares: []share.Share{s}, Users: []users.Account{{User: users.User{Name: "anna", Number: 1000}, Login: "anna"}}, Domain: d}
	f := Make(w).SMB
	for _, l := range []string{"security = ads", "realm = AD.EXAMPLE.COM", "workgroup = AD\n", `write list = "anna", "AD\ben"` + "\n", `valid users = "anna", "AD\ben", "@AD\Domain Users"` + "\n", "idmap config AD : backend = rid"} {
		if !strings.Contains(f, l) {
			t.Errorf("%q is missing in\n%s", l, f)
		}
	}
	if strings.Contains(f, "standalone") || strings.Contains(f, "OTHER") {
		t.Error(f)
	}
	// Without the domain, its people are left out, and nobody gets in instead of them.
	w.Domain = Domain{}
	s.SMB.Write = []string{`AD\ben`}
	w.Shares = []share.Share{s}
	if m := Make(w); strings.Contains(m.SMB, "Films") || len(m.Notes) != 1 {
		t.Error(m.SMB, m.Notes)
	}
	for _, n := range []string{`AD\ben`, `@AD\Domain Users`, `AD\Jörg Müller`} {
		x := share.Usual("x")
		if x.SMB.Write = []string{n}; x.Valid() != nil {
			t.Error(n, x.Valid())
		}
	}
	for _, n := range []string{`AD\`, `AD\a"b`, `AD\%U`, "AD\\a\nb", `ad\ben`, `AD\@x`, `@@AD\x`, `AD\a\b`} {
		x := share.Usual("x")
		if x.SMB.Write = []string{n}; x.Valid() == nil {
			t.Error(n, "is accepted")
		}
	}
	if l := d.listed("AD\\administrator\nAD\\krbtgt\nAD\\ATTIC$\nAD\\Ben\nOTHER\\x\n", "@"); len(l) != 2 || l[1] != `@AD\Ben` {
		t.Error(l)
	}
	j := Joining{Realm: " ad.example.com ", User: "Administrator", Password: "x y", Where: "/Servers/Storage/"}
	if err := j.valid(); err != nil || j.Realm != d.Realm || j.Where != "Servers/Storage" {
		t.Error(err, j)
	}
	for _, j := range []Joining{{Realm: "ad", User: "a", Password: "b"}, {Realm: "ad.example.com", User: "a", Password: ""}, {Realm: "ad.example.com", User: "a", Password: "b\npassword = c"}, {Realm: "ad.example.com", User: "a%b", Password: "b"}, {Realm: "ad.example.com\n", User: "a", Password: "b", Where: "a=b"}} {
		if j.valid() == nil {
			t.Error(j, "is accepted")
		}
	}
}

func TestChoices(t *testing.T) {
	w := want()
	f := Make(w)
	if g := part(f.SMB, "global"); !strings.Contains(g, "hide dot files = no\n") || strings.Contains(g, "smb encrypt") || !strings.Contains(f.Server, "vers3=y\nvers4=y\nthreads=8\n") {
		t.Error(g, f.Server)
	}
	w.SMB.Dots, w.SMB.Encrypt, w.NFS.Threads, w.NFS.Three = true, "always", 32, false
	f = Make(w)
	if g := part(f.SMB, "global"); !strings.Contains(g, "hide dot files = yes\n") || !strings.Contains(g, "server smb encrypt = required\n") || !strings.Contains(f.Server, "vers3=n\nvers4=y\nthreads=32\n") {
		t.Error(g, f.Server)
	}
	w.NFS.Enabled = false
	if Make(w).Server != "" {
		t.Error("there is no NFS server")
	}
	if (SMB{Workgroup: "HOME", Encrypt: "some"}).Valid() == nil || (NFS{Threads: 1000}).Valid() == nil || w.NFS.Valid() != nil || w.SMB.Valid() != nil {
		t.Error("what may be chosen")
	}
}

func TestServes(t *testing.T) {
	w := want()
	a := Make(w).Server
	w.NFS.Threads = 16
	b := Make(w).Server
	w.NFS.Three = false
	c := Make(w).Server
	if r, n := serves(a, a); r || n != "" {
		t.Error("nothing is different")
	}
	if r, n := serves(a, b); r || n != "16" {
		t.Error("more threads don't need a restart", r, n)
	}
	if r, _ := serves(b, c); !r {
		t.Error("another version needs one")
	}
}

// The numbers have to be those that Samba's idmap_hash.c gives.
func TestDomainNumbers(t *testing.T) {
	for _, x := range []struct {
		sid string
		rid uint32
	}{{"S-1-5-21-1004336348-1177238915-682003330", 1104}, {"S-1-5-21-4294967295-99-4000967294", 500}, {"S-1-5-21-3623811015-3361044348-30300820", 1013}, {"S-1-5-21-7-7-5", 513}} {
		var a [3]uint32
		fmt.Sscanf(x.sid, "S-1-5-21-%d-%d-%d", &a[0], &a[1], &a[2])
		h := a[0] ^ a[1] ^ a[2] // the domain's hash, as written there
		h = (((h & 0xFFF00000) >> 20) + ((h & 0x000FFF00) >> 8) + (h & 0x000000FF)) & 0xFFF
		want := uint64(h<<19 | x.rid&0x7FFFF)
		d := Domain{Realm: "AD.EXAMPLE.COM", Short: "AD", SID: x.sid}
		if from, to := d.numbers(); h == 0 || from+uint64(x.rid) != want || to-from != 9_999_999 || from <= 500_999 || d.valid() != nil {
			t.Error(x, from, to, want, h, d.valid())
		}
	}
	for _, sid := range []string{"", "S-1-5-21-0-0-0"} { // "hash" has none for these
		if from, _ := (Domain{SID: sid}).numbers(); from != 10_000_000 {
			t.Error(sid, from)
		}
	}
	if (Domain{Realm: "AD.EXAMPLE.COM", Short: "AD", SID: "S-1-5-32-544"}).valid() == nil {
		t.Error("a wrong number is taken")
	}
}
