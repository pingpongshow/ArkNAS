// Package lan offers the shares to other computers: with SMB for Windows, Macs and Linux,
// and with NFS for Unix systems. The services read files that are made here from the
// shares' settings, and nothing else.
package lan

import (
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"encoding/xml"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"arrayinspect/internal/share"
	"arrayinspect/internal/users"
)

// SMB is how the server appears to Windows and Macs.
type SMB struct {
	Enabled   bool   `toml:"enabled" json:"enabled"`
	Workgroup string `toml:"workgroup" json:"workgroup"`
	Mac       bool   `toml:"mac" json:"mac"`                       // keeps what only Macs store with files, in a way they're fast with
	Discovery bool   `toml:"discovery" json:"discovery"`           // the server shows up by itself on other computers
	Several   bool   `toml:"multichannel" json:"multichannel"`     // one computer may use several connections at once
	Dots      bool   `toml:"hide_dot_files" json:"hide_dot_files"` // files that begin with a dot are marked as hidden
	// Encrypt is "" if a computer that asks for encryption gets it, "can" if each that knows
	// it has to use it, and "always" if others can't connect.
	Encrypt string `toml:"encrypt,omitempty" json:"encrypt"`
}

// NFS is for Unix systems.
type NFS struct {
	Enabled bool `toml:"enabled" json:"enabled"`
	Three   bool `toml:"version_3" json:"version_3"` // for older programs. Version 4 is always there
	// Threads is how many requests are worked on at once. 0 is the usual number.
	Threads int `toml:"threads,omitempty" json:"threads"`
}

// UsualThreads is enough for a home.
const UsualThreads = 8

func (n NFS) threads() int { return cmp.Or(n.Threads, UsualThreads) }

func (n NFS) Valid() error {
	if n.Threads < 0 || n.Threads > 256 {
		return fmt.Errorf("NFS can have 1 to 256 helpers")
	}
	return nil
}

// Care is everything that isn't about one share. The services only run while there is a
// share for them.
type Care struct {
	SMB SMB
	NFS NFS
}

var Usual = Care{SMB{Enabled: true, Workgroup: "WORKGROUP", Mac: true, Discovery: true, Several: true}, NFS{Enabled: true, Three: true}}

var group = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,14}$`)

func (s SMB) Valid() error {
	if !group.MatchString(s.Workgroup) {
		return fmt.Errorf("%q can't be a workgroup. It has up to 15 letters and digits", s.Workgroup)
	}
	if !slices.Contains([]string{"", "can", "always"}, s.Encrypt) {
		return fmt.Errorf("%q isn't a way to encrypt", s.Encrypt)
	}
	return nil
}

// Want is everything the services' files are made from.
type Want struct {
	Care
	Host     string            // the server's name
	Seed     string            // the server's own number, which never changes
	Run      string            // a folder that is empty after every start
	At       string            // where the shares are, such as /mnt/user
	Where    map[string]string // and the folders of those that are elsewhere
	Extra    string            // a file with the owner's own lines for Samba, or ""
	ExtraSum string            // changes with the file
	Shares   []share.Share
	Users    []users.Account
	Domain   Domain
	Config   string // the folder with the settings, where the account in the domain is kept
}

// Files is what the services read.
type Files struct {
	SMB       string // smb.conf, or "" if no share uses it
	Names     string // whose name in the system is another one
	Passwords string // Samba's list of people
	Exports   string // for NFS, or ""
	Server    string // how the NFS server works, or ""
	Announce  string // for Macs and Linux, or ""
	Notes     []string
}

// SID is the number by which Windows tells servers and their users apart. It's always the
// same, or files copied to a Windows computer would belong to strangers after a restart.
func SID(seed string) string {
	h := sha256.Sum256([]byte("arknas sid " + seed))
	u := func(i int) uint32 { return binary.BigEndian.Uint32(h[i:]) }
	return fmt.Sprintf("S-1-5-21-%d-%d-%d", u(0), u(4), u(8))
}

func uuid(seed, name string) string {
	h := sha256.Sum256([]byte("arknas export " + seed + "\x00" + name))
	h[6], h[8] = h[6]&0x0f|0x80, h[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", h[0:4], h[4:6], h[6:8], h[8:10], h[10:16])
}

func yes(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

// text makes a comment harmless: Samba replaces what follows a percent sign, and a line
// that ends with a backslash goes on in the next one.
func text(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < ' ' || r == 127 || r == '%' || r == '\\' || r == '"' {
			return ' '
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

// Make writes every file. It never opens a share to more people than its settings say; in
// doubt it leaves it out, and says so.
func Make(w Want) (f Files) {
	logins := map[string]string{}
	for _, u := range w.Users {
		logins[u.Name] = u.Login
		if u.Login != u.Name {
			f.Names += u.Login + " = " + u.Name + "\n"
		}
		if u.Hash != "" {
			f.Passwords += fmt.Sprintf("%s:%d:%s:%s:[U          ]:LCT-65000000:\n", u.Login, u.Number, strings.Repeat("X", 32), u.Hash)
		}
	}
	shares := slices.Clone(w.Shares)
	slices.SortFunc(shares, func(a, b share.Share) int { return strings.Compare(a.Name, b.Name) })
	if w.SMB.Enabled {
		var b strings.Builder
		for _, s := range shares {
			if s.SMB.Export != "no" {
				w.smb(&b, s, logins, &f.Notes)
			}
		}
		if b.Len() > 0 {
			f.SMB = w.global() + b.String()
		}
	}
	if w.NFS.Enabled {
		for _, s := range shares {
			if s.NFS.Export == "yes" {
				f.Exports += w.export(s, &f.Notes)
			}
		}
	}
	if f.Exports != "" {
		f.Server = fmt.Sprintf("[nfsd]\nvers3=%s\nvers4=y\nthreads=%d\n[mountd]\nport=20048\n[statd]\nport=20049\n[lockd]\nport=20050\nudp-port=20050\n", yes(w.NFS.Three)[:1], w.NFS.threads())
	}
	if f.SMB != "" && w.SMB.Discovery {
		f.Announce = w.announce(shares)
	}
	return f
}

func (w Want) global() string {
	var b strings.Builder
	set := func(k, v string) { b.WriteString("\t" + k + " = " + v + "\n") }
	b.WriteString("# Made by ArkNAS from the settings of the shares. Changes here are lost.\n[global]\n")
	if w.Domain.Short != "" {
		w.Domain.member(set)
	} else {
		set("server role", "standalone server")
		set("workgroup", strings.ToUpper(w.SMB.Workgroup))
	}
	set("netbios name", netbios(w.Host))
	set("server string", "ArkNAS")
	// Version 1 isn't safe, and nothing made after 2007 needs it.
	set("server min protocol", "SMB2_02")
	set("disable netbios", "yes")
	set("smb ports", "445")
	for _, d := range []string{"private dir", "lock directory", "state directory", "cache directory", "pid directory", "ncalrpc dir"} {
		set(d, w.Run+"/samba")
	}
	set("passdb backend", "smbpasswd:"+w.Run+"/smbpasswd")
	set("username map", w.Run+"/names")
	// An unknown name is a guest, who gets only what is open to everybody. A wrong
	// password is never accepted.
	set("map to guest", "Bad User")
	set("guest account", users.Nobody)
	set("invalid users", "root")
	set("logging", "systemd")
	set("log level", "1")
	set("load printers", "no")
	set("printcap name", "/dev/null")
	set("disable spoolss", "yes")
	set("usershare max shares", "0")
	set("multicast dns register", "no")
	set("wide links", "no")
	set("server multi channel support", yes(w.SMB.Several))
	set("unix extensions", "no")
	set("hide dot files", yes(w.SMB.Dots))
	switch w.SMB.Encrypt {
	case "can":
		set("server smb encrypt", "desired")
	case "always":
		set("server smb encrypt", "required")
	}
	// Everyone in a share can change what others made there.
	set("create mask", "0777")
	set("force create mode", "0666")
	set("directory mask", "0777")
	set("force directory mode", "0777")
	set("nt acl support", "no")
	set("map archive", "no")
	set("map hidden", "no")
	set("map system", "no")
	set("store dos attributes", "yes")
	set("veto files", "/.arknas-*/.mergerfs/")
	if w.SMB.Mac {
		set("vfs objects", "catia fruit streams_xattr")
		set("fruit:metadata", "stream")
		set("fruit:encoding", "native")
		set("fruit:nfs_aces", "no")
		set("fruit:model", "MacSamba")
		set("fruit:posix_rename", "yes")
		set("fruit:veto_appledouble", "no")
		set("fruit:wipe_intentionally_left_blank_rfork", "yes")
		set("fruit:delete_empty_adfiles", "yes")
	}
	if w.Extra != "" {
		b.WriteString("\t# version " + w.ExtraSum + "\n")
		set("include", w.Extra)
	}
	return b.String()
}

// netbios is a name that old programs can use too.
func netbios(host string) string {
	n := strings.Trim(strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' {
			return r - 32
		}
		if r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' {
			return r
		}
		return -1
	}, host), "-")
	if n = strings.Trim(n[:min(len(n), 15)], "-"); n == "" {
		return "ARKNAS"
	}
	return n
}

func (w Want) smb(b *strings.Builder, s share.Share, logins map[string]string, notes *[]string) {
	people := func(names []string) (out []string) {
		for _, n := range names {
			if l, ok := logins[n]; ok {
				out = append(out, `"`+l+`"`)
			} else if l := w.Domain.named(n); l != "" {
				out = append(out, l)
			}
		}
		return out
	}
	write, read := people(s.SMB.Write), people(s.SMB.Read)
	if s.SMB.Security == "private" && len(write)+len(read) == 0 {
		// An empty list would mean that everybody may connect.
		*notes = append(*notes, s.Name+": isn't available with SMB, because it's private and no user was chosen")
		return
	}
	set := func(k, v string) { b.WriteString("\t" + k + " = " + v + "\n") }
	b.WriteString("[" + s.Name + "]\n")
	at := w.At + "/" + s.Name
	if d := w.Where[s.Name]; d != "" {
		at = d
	}
	set("path", at)
	set("comment", text(s.Comment))
	set("browseable", yes(s.SMB.Export == "yes"))
	set("guest ok", yes(s.SMB.Security != "private"))
	set("read only", yes(s.SMB.Security != "public"))
	if s.SMB.Security != "public" && len(write) > 0 {
		set("write list", strings.Join(write, ", "))
	}
	if s.SMB.Security == "private" {
		set("valid users", strings.Join(append(write, read...), ", "))
	}
	switch s.SMB.Names {
	case "exact":
		set("case sensitive", "yes")
	case "lower":
		set("case sensitive", "yes")
		set("default case", "lower")
		set("preserve case", "no")
		set("short preserve case", "no")
	}
	if s.SMB.TimeMachine {
		if !w.SMB.Mac {
			*notes = append(*notes, s.Name+": Time Machine needs the support for Macs, which is switched off")
			return
		}
		set("fruit:time machine", "yes")
		if n, err := share.Size(s.SMB.MaxSize); err == nil && n > 0 {
			set("fruit:time machine max size", fmt.Sprintf("%dM", max(1, n>>20)))
		}
	}
}

// quote keeps spaces and other special characters of a name in the list of exports.
func quote(s string) string {
	var b strings.Builder
	for _, c := range []byte(s) {
		if c <= ' ' || c == '"' || c == '\\' || c == '#' || c == 127 {
			fmt.Fprintf(&b, `\%03o`, c)
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}

func (w Want) export(s share.Share, notes *[]string) string {
	n := s.NFS
	squash := ",all_squash"
	if n.Root {
		squash = ",no_root_squash"
	} else if n.Owners {
		squash = ",root_squash"
	}
	var to []string
	add := func(hosts []string, how string) {
		for _, h := range hosts {
			to = append(to, h+"("+how+squash+")")
		}
	}
	if n.Security != "public" { // the narrower rule comes first
		add(n.Write, "rw")
	}
	switch n.Security {
	case "public":
		to = append(to, "*(rw,all_squash)") // a stranger is never trusted with owners
	case "secure":
		to = append(to, "*(ro,all_squash)")
	default:
		add(n.Read, "ro")
	}
	if len(to) == 0 {
		*notes = append(*notes, s.Name+": isn't available with NFS, because it's private and no computer was chosen")
		return ""
	}
	// Macs use high ports, which is called insecure here. It means nothing today.
	return fmt.Sprintf("%s -sync,no_subtree_check,insecure,anonuid=%d,anongid=%d,fsid=%s %s\n",
		quote(w.At+"/"+s.Name), users.Guest, users.Group, uuid(w.Seed, s.Name), strings.Join(to, " "))
}

func (w Want) announce(shares []share.Share) string {
	var b strings.Builder
	esc := func(s string) string { var o strings.Builder; xml.EscapeText(&o, []byte(s)); return o.String() }
	b.WriteString(xml.Header + "<!DOCTYPE service-group SYSTEM \"avahi-service.dtd\">\n<service-group>\n <name replace-wildcards=\"yes\">%h</name>\n")
	service := func(kind string, port int, txt ...string) {
		fmt.Fprintf(&b, " <service>\n  <type>%s</type>\n  <port>%d</port>\n", kind, port)
		for _, t := range txt {
			b.WriteString("  <txt-record>" + esc(t) + "</txt-record>\n")
		}
		b.WriteString(" </service>\n")
	}
	service("_smb._tcp", 445)
	if w.SMB.Mac {
		service("_device-info._tcp", 0, "model=MacSamba")
		txt := []string{"sys=waMa=0,adVF=0x100"}
		for _, s := range shares {
			if s.SMB.Export != "no" && s.SMB.TimeMachine {
				txt = append(txt, fmt.Sprintf("dk%d=adVN=%s,adVF=0x82", len(txt)-1, s.Name))
			}
		}
		if len(txt) > 1 {
			service("_adisk._tcp", 9, txt...)
		}
	}
	b.WriteString("</service-group>\n")
	return b.String()
}

var section = regexp.MustCompile(`(?m)^\[(.+)\]$`)

// Altered names the shares whose settings are different now, or that are gone.
func Altered(was, now string) (out []string) {
	split := func(t string) map[string]string {
		m := map[string]string{}
		at := section.FindAllStringSubmatchIndex(t, -1)
		for i, x := range at {
			end := len(t)
			if i+1 < len(at) {
				end = at[i+1][0]
			}
			m[t[x[2]:x[3]]] = t[x[1]:end]
		}
		return m
	}
	b := split(now)
	for n, x := range split(was) {
		if n != "global" && b[n] != x {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return out
}

var helpers = regexp.MustCompile(`(?m)^threads=(\d+)$`)

// serves says what has to be done for another way of serving: to start the server again,
// which makes its users wait, or only to give it another number of threads.
func serves(was, now string) (restart bool, threads string) {
	if was == now {
		return false, ""
	}
	if n := helpers.FindStringSubmatch(now); n != nil && helpers.ReplaceAllString(was, "") == helpers.ReplaceAllString(now, "") {
		return false, n[1]
	}
	return true, ""
}
