package share

import (
	"slices"
	"strconv"
	"strings"

	"arrayinspect/internal/unraidcfg"
)

// access converts who may use a share over the network.
func access(s *Share, kv unraidcfg.KV, note func(string, ...any)) {
	m, n := &s.SMB, &s.NFS
	e := kv["shareExport"]
	switch e {
	case "", "-":
	case "e", "et":
		m.Export = "yes"
	case "eh", "eth":
		m.Export = "hidden"
	default:
		note("its SMB setting %q isn't known, so it isn't available with SMB", e)
	}
	m.TimeMachine = strings.HasPrefix(e, "et")
	if v := kv["shareVolsizelimit"]; v != "" && v != "0" {
		if mb, err := strconv.ParseInt(v, 10, 64); err == nil && mb > 0 && mb < 1<<40 {
			m.MaxSize = strconv.FormatInt(mb, 10) + "MB"
		} else {
			note("its size limit for backups %q isn't known, so there is none", v)
		}
	}
	switch kv["shareCaseSensitive"] {
	case "", "auto":
	case "yes":
		m.Names = "exact"
	case "forced":
		m.Names = "lower"
	default:
		note("how it treats capital letters, %q, isn't known, so it's the usual way", kv["shareCaseSensitive"])
	}
	m.Security = security(kv["shareSecurity"], note)
	people := func(v string) (out []string) {
		out = []string{}
		for _, p := range strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ' ' }) {
			if !person.MatchString(p) {
				note("%s can't be a user's name here, so they can't use it", p)
			} else if !slices.Contains(out, p) {
				out = append(out, p)
			}
		}
		return out
	}
	m.Write = people(kv["shareWriteList"])
	m.Read = slices.DeleteFunc(people(kv["shareReadList"]), func(p string) bool { return slices.Contains(m.Write, p) })

	switch v := kv["shareExportNFS"]; v {
	case "", "-":
	case "e":
		n.Export = "yes"
	default:
		note("its NFS setting %q isn't known, so it isn't available with NFS", v)
	}
	n.Security = security(kv["shareSecurityNFS"], note)
	hosts(n, kv["shareHostListNFS"], note)
}

func security(v string, note func(string, ...any)) string {
	switch v {
	case "public", "secure", "private":
		return v
	case "":
		return "public" // what Unraid takes it for
	}
	note("its protection %q isn't known, so only chosen users may use it", v)
	return "private"
}

// hosts converts rules such as "192.168.1.0/24(sec=sys,rw,no_root_squash) server(ro)".
func hosts(n *NFS, v string, note func(string, ...any)) {
	for _, r := range strings.Fields(strings.NewReplacer(`\n`, " ", ",(", "(").Replace(v)) {
		h, opts, has := strings.Cut(strings.TrimSuffix(r, ")"), "(")
		write, squash := false, true
		if has {
			for _, o := range strings.Split(opts, ",") {
				switch o {
				case "rw":
					write = true
				case "no_all_squash":
					n.Owners = true
				case "no_root_squash":
					squash = false
				}
			}
			if !strings.Contains(opts, "all_squash") {
				n.Owners = true
			}
		}
		if h == "*" {
			note("its NFS rule %s is for every computer. Choose \"public\" or \"secure\" if you want that", r)
			continue
		}
		if !Computer(h) {
			note("its NFS rule %s can't be taken over, so that computer can't use it", r)
			continue
		}
		if slices.Contains(n.Write, h) || slices.Contains(n.Read, h) {
			continue
		}
		if !squash {
			n.Root = true
		}
		if write {
			n.Write = append(n.Write, h)
		} else {
			n.Read = append(n.Read, h)
		}
	}
	if n.Root {
		note("administrators of the computers that use it with NFS may do everything in it, as before")
	}
}
