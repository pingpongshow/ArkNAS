package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strings"
	"text/tabwriter"

	"arrayinspect/internal/api"
	"arrayinspect/internal/share"
)

// some splits a list such as disk1,disk2.
func some(v string) []string {
	out := []string{}
	for _, d := range strings.Split(v, ",") {
		if d = strings.TrimSpace(d); d != "" {
			out = append(out, d)
		}
	}
	return out
}

func shares(c *api.Client, cmd string, o *options, in io.Reader, out io.Writer) error {
	if cmd != "share set" && len(o.set) > 0 {
		return errors.New("these choices are for \"share set\"")
	}
	var v api.Shares
	if cmd == "share import" {
		return importShares(c, o, in, out)
	}
	if err := c.Do("GET", "/shares", nil, &v); err != nil {
		return err
	}
	path := ""
	if len(o.rest) > 0 {
		path = "/shares/" + url.PathEscape(o.rest[0])
	}
	var err error
	switch cmd {
	case "share set":
		s := share.Usual(o.rest[0])
		found := false
		for _, x := range v.Shares {
			if x.Name == s.Name {
				s, found = x.Share, true
			}
		}
		p := &s.Place
		for k, v := range o.set {
			if slices.Contains([]string{"--time-machine", "--nfs-owners", "--nfs-root"}, k) && v != "yes" && v != "no" {
				return fmt.Errorf("%s is yes or no", k)
			}
			switch k {
			case "--primary":
				p.Primary = v
			case "--secondary":
				p.Secondary = v
			case "--mover":
				p.Mover = v
			case "--allocation":
				p.Allocation = v
			case "--split":
				p.SplitLevel = v
			case "--min-free":
				p.MinimumFree = v
			case "--include":
				p.Include, p.Exclude = some(v), []string{}
			case "--exclude":
				p.Include, p.Exclude = []string{}, some(v)
			case "--comment":
				s.Comment = v
			case "--smb":
				s.SMB.Export = v
			case "--access":
				s.SMB.Security = v
			case "--write":
				s.SMB.Write = some(v)
			case "--read":
				s.SMB.Read = some(v)
			case "--time-machine":
				s.SMB.TimeMachine = v == "yes"
			case "--time-machine-size":
				s.SMB.MaxSize = v
			case "--names":
				s.SMB.Names = v
			case "--nfs":
				s.NFS.Export = v
			case "--nfs-access":
				s.NFS.Security = v
			case "--nfs-write":
				s.NFS.Write = some(v)
			case "--nfs-read":
				s.NFS.Read = some(v)
			case "--nfs-owners":
				s.NFS.Owners = v == "yes"
			case "--nfs-root":
				s.NFS.Root = v == "yes"
			default:
				return fmt.Errorf("%s isn't for a share", k)
			}
		}
		if found && len(o.set) == 0 {
			return errors.New("say what to change. \"arknas help\" lists the choices")
		}
		err = c.Do("PUT", path, s, &v)
	case "share rename":
		err = c.Do("POST", path+"/rename", api.NewName{To: o.rest[1]}, &v)
	case "share remove":
		err = c.Do("DELETE", path, nil, &v)
	}
	if err != nil {
		return err
	}
	if o.json {
		return pretty(out, v)
	}
	if cmd == "share set" { // only this one
		for _, x := range v.Shares {
			if x.Name == o.rest[0] {
				v.Shares = []share.Seen{x}
			}
		}
	} else if cmd != "share list" {
		return nil
	}
	listShares(out, v)
	return nil
}

func listShares(out io.Writer, v api.Shares) {
	if len(v.Shares) == 0 {
		fmt.Fprintln(out, "There are no shares yet. Every folder on a pool or disk becomes one.")
	} else {
		w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "SHARE\tNEW FILES GO TO\tFILES ARE ON\tNETWORK\tSTATE")
		for _, s := range v.Shares {
			to := s.Place.Primary
			if s.Place.Secondary != "none" {
				to += ", then " + s.Place.Secondary
			}
			state := "ready"
			if !s.Ready {
				state = s.Why
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", s.Name, to, strings.Join(s.On, ", "), network(s.Share), state)
		}
		w.Flush()
		fmt.Fprintf(out, "\nAll of them are at %s.\n", v.At)
	}
	for _, p := range v.Problems {
		fmt.Fprintln(out, "-", p)
	}
}

// network says in a few words who may use a share from other computers.
func network(s share.Share) string {
	var out []string
	if s.SMB.Export != "no" {
		out = append(out, "SMB "+s.SMB.Security)
	}
	if s.NFS.Export != "no" {
		out = append(out, "NFS "+s.NFS.Security)
	}
	if len(out) == 0 {
		return "no"
	}
	return strings.Join(out, ", ")
}

// importShares shows what becomes of each share, and asks.
func importShares(c *api.Client, o *options, in io.Reader, out io.Writer) error {
	if o.From == "" {
		return errors.New("say where the copy of the Unraid config folder is, with --from")
	}
	var v share.Offer
	if err := c.Do("POST", "/shares/import", api.Takeover{From: o.From}, &v); err != nil {
		return err
	}
	if !o.json {
		w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "SHARE\tNEW FILES GO TO\tMOVER\tALLOCATION\tSPLIT\tKEEP FREE\tNETWORK")
		for _, s := range v.Shares {
			p, to := s.Place, s.Place.Primary
			if p.Secondary != "none" {
				to += ", then " + p.Secondary
			}
			free, _ := share.Size(p.MinimumFree)
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", s.Name, to, p.Mover, p.Allocation, p.SplitLevel, size(uint64(free)), network(s))
		}
		w.Flush()
		for _, n := range v.Notes {
			fmt.Fprintln(out, "-", n)
		}
	}
	if !o.plan {
		if !o.yes {
			fmt.Fprint(out, "Save these settings? (yes/no) ")
			if a, _ := bufio.NewReader(in).ReadString('\n'); strings.TrimSpace(a) != "yes" {
				return errors.New("nothing was changed")
			}
		}
		was := len(v.Notes)
		if err := c.Do("POST", "/shares/import", api.Takeover{From: o.From, Take: true}, &v); err != nil {
			return err
		}
		if !o.json {
			for _, n := range v.Notes[min(was, len(v.Notes)):] {
				fmt.Fprintln(out, "-", n)
			}
		}
	}
	if o.json {
		return pretty(out, v)
	}
	return nil
}
