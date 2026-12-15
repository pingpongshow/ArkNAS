package share

import (
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strings"
)

// SMB says who may use a share from Windows, a Mac or Linux.
type SMB struct {
	Export   string `toml:"export" json:"export"`     // "no", "yes", or "hidden": it works, but isn't listed
	Security string `toml:"security" json:"security"` // "public": everybody may change files. "secure": everybody may read. "private": only those below
	// Users who may change files, and those who may only read. They mean nothing if the
	// share is public.
	Write       []string `toml:"write" json:"write"`
	Read        []string `toml:"read" json:"read"`
	TimeMachine bool     `toml:"time_machine" json:"time_machine"`           // Macs may keep their backups here
	MaxSize     string   `toml:"time_machine_size" json:"time_machine_size"` // what they may fill at most; "0" is no limit
	Names       string   `toml:"names" json:"names"`                         // "auto"; "exact": a and A are different files; "lower": all names become small letters
}

// NFS says which computers may use a share the way Unix systems do. There is no password.
type NFS struct {
	Export   string   `toml:"export" json:"export"`     // "no" or "yes"
	Security string   `toml:"security" json:"security"` // as for SMB, for computers instead of people
	Write    []string `toml:"write" json:"write"`       // addresses such as 192.168.1.5, networks such as 192.168.1.0/24, or names
	Read     []string `toml:"read" json:"read"`
	// Owners keeps apart who made a file, as the other computer says. Otherwise every file
	// belongs to nobody in particular.
	Owners bool `toml:"keep_owners" json:"keep_owners"`
	Root   bool `toml:"trust_root" json:"trust_root"` // the other computer's administrator may do everything here
}

func usualSMB() SMB {
	return SMB{Export: "no", Security: "private", Write: []string{}, Read: []string{}, MaxSize: "0", Names: "auto"}
}

func usualNFS() NFS {
	return NFS{Export: "no", Security: "private", Write: []string{}, Read: []string{}}
}

var (
	person = regexp.MustCompile(`^[a-z_][a-z0-9_.-]{0,31}$`)
	// Domain is somebody in an Active Directory, or with an @ a group of it, as in AD\anna and
	// @AD\Domain Users.
	Domain   = regexp.MustCompile(`^@?[A-Z0-9][A-Z0-9_-]{0,14}\\[^\s"%/\\\[\]:;|=,+*?<>@][^"%/\\\[\]:;|=,+*?<>\x00-\x1f\x7f]{0,103}$`)
	computer = regexp.MustCompile(`^(\*\.)?[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?)*$`)
)

func oneOf(what, v string, all ...string) error {
	if slices.Contains(all, v) {
		return nil
	}
	return fmt.Errorf("%s can't be %q, only %s", what, v, strings.Join(all, ", "))
}

func twice(a, b []string) error {
	seen := map[string]bool{}
	for _, x := range append(slices.Clone(a), b...) {
		if seen[x] {
			return fmt.Errorf("%s is there twice", x)
		}
		seen[x] = true
	}
	return nil
}

func (s SMB) valid() error {
	for _, n := range append(slices.Clone(s.Write), s.Read...) {
		if !person.MatchString(n) && !Domain.MatchString(n) {
			return fmt.Errorf("%q isn't a user's name", n)
		}
	}
	if _, err := Size(s.MaxSize); err != nil {
		return err
	}
	for _, err := range []error{oneOf("SMB", s.Export, "no", "yes", "hidden"), oneOf("the protection", s.Security, "public", "secure", "private"),
		oneOf("the kind of names", s.Names, "auto", "exact", "lower"), twice(s.Write, s.Read)} {
		if err != nil {
			return err
		}
	}
	return nil
}

// Computer reports whether it's an address, a network or a name.
func Computer(h string) bool {
	if _, err := netip.ParseAddr(h); err == nil {
		return !strings.Contains(h, "%")
	}
	if _, err := netip.ParsePrefix(h); err == nil {
		return true
	}
	return len(h) < 254 && computer.MatchString(h) && strings.ContainsAny(h, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ")
}

func (s NFS) valid() error {
	for _, h := range append(slices.Clone(s.Write), s.Read...) {
		if !Computer(h) {
			return fmt.Errorf("%q isn't a computer or a network, such as 192.168.1.5 or 192.168.1.0/24", h)
		}
	}
	for _, err := range []error{oneOf("NFS", s.Export, "no", "yes"), oneOf("the protection", s.Security, "public", "secure", "private"), twice(s.Write, s.Read)} {
		if err != nil {
			return err
		}
	}
	return nil
}
