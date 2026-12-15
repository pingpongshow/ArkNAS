package lan

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Domain is the Active Directory of which the server is a member, or zero.
type Domain struct {
	Realm string `toml:"realm" json:"realm"` // such as "AD.EXAMPLE.COM"
	Short string `toml:"short" json:"short"` // its name in front of people, such as "AD"
	SID   string `toml:"sid,omitempty" json:"-"`
}

// DomainView is how it stands with the domain.
type DomainView struct {
	Domain
	Works bool   `json:"works"` // a domain controller answers, and trusts the server
	Why   string `json:"why,omitempty"`
}

// DomainNames are people and groups of the domain, as they're written in shares. Groups have
// an @ in front.
type DomainNames struct {
	People []string `json:"people"`
	Groups []string `json:"groups"`
}

// Joining makes the server a member, or ends that. The account is used once and not kept.
type Joining struct {
	Realm    string `json:"realm"`
	User     string `json:"user"` // who may add computers to the domain
	Password string `json:"password"`
	Where    string `json:"where,omitempty"` // a folder of the domain for the server, such as "Servers/Storage"
	// Forget leaves without telling the domain, if none can be reached any more.
	Forget bool `json:"forget,omitempty"`
}

var (
	realm   = regexp.MustCompile(`^[A-Z0-9]([A-Z0-9-]{0,62})(\.[A-Z0-9]([A-Z0-9-]{0,62}))+$`)
	account = regexp.MustCompile(`^[^\s"%/\\\[\]:;|=,+*?<>@][^"%/\\\[\]:;|=,+*?<>\x00-\x1f\x7f]{0,103}(@[A-Za-z0-9.-]+)?$`)
	unit    = regexp.MustCompile(`^[^"%\\=,+<>#;\x00-\x1f\x7f]{0,200}$`)
)

func (d Domain) valid() error {
	if d == (Domain{}) {
		return nil
	}
	if len(d.Realm) > 200 || !realm.MatchString(d.Realm) {
		return fmt.Errorf("%q isn't the full name of a domain, such as ad.example.com", d.Realm)
	}
	if !group.MatchString(d.Short) {
		return fmt.Errorf("%q can't be the short name of a domain", d.Short)
	}
	if domainSID.FindString(d.SID) != d.SID {
		return fmt.Errorf("%q can't be the number of a domain", d.SID)
	}
	return nil
}

var domainSID = regexp.MustCompile(`S-1-5-21-(\d{1,10})-(\d{1,10})-(\d{1,10})\b`)

// numbers are the file owner numbers of the domain's accounts: the first one and the one an
// account has in the domain, added up. The first one is worked out from the domain's own number
// as Samba's method "hash" does it, which Unraid uses. So files from there keep their owners.
// The method itself isn't used, because Samba will remove it.
func (d Domain) numbers() (from, to uint64) {
	if m := domainSID.FindStringSubmatch(d.SID); m != nil {
		var h uint64
		for _, s := range m[1:] {
			n, _ := strconv.ParseUint(s, 10, 32)
			h ^= n
		}
		from = (h>>20 + h>>8&0xfff + h&0xff) & 0xfff << 19
	}
	if from == 0 { // "hash" gives no numbers then
		from = 10_000_000
	}
	return from, from + 9_999_999
}

func (j *Joining) valid() error {
	j.Realm, j.User, j.Where = strings.ToUpper(strings.TrimSpace(j.Realm)), strings.TrimSpace(j.User), strings.Trim(j.Where, "/ ")
	if len(j.Realm) > 200 || !realm.MatchString(j.Realm) {
		return fmt.Errorf("%q isn't the full name of a domain, such as ad.example.com", j.Realm)
	}
	return j.account()
}

func (j *Joining) account() error {
	if !account.MatchString(j.User) {
		return errors.New("give the name of somebody who may add computers to the domain, without the domain in front")
	}
	if j.Password == "" || len(j.Password) > 256 || strings.ContainsAny(j.Password, "\n\r\x00") {
		return errors.New("give the password of this account")
	}
	if !unit.MatchString(j.Where) {
		return errors.New("the place in the domain is written as in Servers/Storage")
	}
	return nil
}

// secret is a file with the account, as Samba's programs read it. They don't get it as an
// argument, because everybody on the server can see those.
func (j Joining) secret() string {
	return "username = " + j.User + "\npassword = " + j.Password + "\n"
}

// shortName finds the domain's short name in the answer of "net ads workgroup" or "lookup".
func shortName(out string) string {
	for l := range strings.Lines(out) {
		for _, k := range []string{"Workgroup:", "Pre-Win2k Domain:"} {
			if v, ok := strings.CutPrefix(strings.TrimSpace(l), k); ok {
				return strings.ToUpper(strings.TrimSpace(v))
			}
		}
	}
	return ""
}

// member are Samba's settings for a member of the domain.
func (d Domain) member(set func(k, v string)) {
	from, to := d.numbers()
	set("server role", "member server")
	set("security", "ads")
	set("realm", d.Realm)
	set("workgroup", d.Short)
	// The password of the server's own account is on the stick. If it changed by itself, an
	// older copy of the settings would no longer fit.
	set("machine password timeout", "0")
	// A person's number follows from the one in the domain, so it's the same after each start.
	set("idmap config * : backend", "tdb")
	set("idmap config * : range", "500000-500999") // below anything a domain can have
	set("idmap config "+d.Short+" : backend", "rid")
	set("idmap config "+d.Short+" : range", fmt.Sprintf("%d-%d", from, to))
	set("allow trusted domains", "no")
	set("winbind use default domain", "no")
	set("winbind enum users", "no")
	set("winbind enum groups", "no")
	set("winbind refresh tickets", "yes")
	set("template shell", "/usr/sbin/nologin")
	set("template homedir", "/nonexistent")
	set("force group", "users")
}

// named is how Samba reads somebody of the domain. It's empty for others.
func (d Domain) named(n string) string {
	if pre, _, ok := strings.Cut(strings.TrimPrefix(n, "@"), `\`); ok && d.Short != "" && pre == d.Short {
		return `"` + n + `"`
	}
	return ""
}

// listed sorts wbinfo's answer into people, without those that Windows keeps for itself.
func (d Domain) listed(out, mark string) []string {
	l := []string{}
	for n := range strings.Lines(out) {
		n = strings.TrimSpace(n)
		if pre, name, ok := strings.Cut(n, `\`); ok && strings.ToUpper(pre) == d.Short && !strings.EqualFold(name, "krbtgt") && !strings.EqualFold(name, "guest") && !strings.HasSuffix(name, "$") {
			l = append(l, mark+d.Short+`\`+name)
		}
	}
	slices.SortFunc(l, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) })
	return l
}

// plain says what went wrong in words that help.
func plain(out string, err error) error {
	has := func(s ...string) bool {
		return slices.ContainsFunc(s, func(s string) bool { return strings.Contains(out, s) })
	}
	switch {
	case err == nil:
		return nil
	case has("NT_STATUS_LOGON_FAILURE", "Preauthentication failed", "NT_STATUS_WRONG_PASSWORD", "NT_STATUS_NO_SUCH_USER", "Client not found in Kerberos"):
		return errors.New("the domain doesn't accept this name and password")
	case has("Clock skew", "NT_STATUS_TIME_DIFFERENCE"):
		return errors.New("the clocks of the server and the domain differ by more than 5 minutes. Set the domain controller as time server on the page Server")
	case has("NT_STATUS_ACCESS_DENIED", "Insufficient access", "insufficient access", "Constraint violation"):
		return errors.New("this account may not add the server to the domain there")
	case has("NT_STATUS_NO_LOGON_SERVERS", "Unable to find a suitable server", "No logon servers", "NT_STATUS_DOMAIN_CONTROLLER_NOT_FOUND", "Failed to find", "Didn't find the", "NT_STATUS_INVALID_NETWORK_RESPONSE", "NT_STATUS_NOT_FOUND", "NT_STATUS_HOST_UNREACHABLE", "NT_STATUS_IO_TIMEOUT", "NT_STATUS_CANT_ACCESS_DOMAIN_INFO"):
		return errors.New("no domain controller was found. The server has to use the domain's name server, which is set on the page Network")
	}
	return fmt.Errorf("that didn't work: %w", err)
}
