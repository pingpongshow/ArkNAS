package manage

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"arrayinspect/internal/access"
	"arrayinspect/internal/api"
	"arrayinspect/internal/docker"
	"arrayinspect/internal/guest"
	"arrayinspect/internal/notify"
	"arrayinspect/internal/rest"
	"arrayinspect/internal/spare"
)

// Aside says which notices are put aside.
type Aside struct {
	IDs  []int `json:"ids"`
	Back bool  `json:"back,omitempty"`
}

func noticeRoutes() []Route {
	r := func(method, path, says string, right Right, in, out any, do func(*Server, http.ResponseWriter, *http.Request, access.Who) (any, error)) Route {
		return Route{rest.Route{Method: method, Path: path, Says: says, In: in, Out: out}, right, do}
	}
	return []Route{
		r("GET", "/notices", "What people should know, newest first, and which ways to tell them don't work.", Right{Group: "system"}, nil, notify.View{}, func(s *Server, _ http.ResponseWriter, _ *http.Request, _ access.Who) (any, error) {
			return s.Notices.View(), nil
		}),
		r("POST", "/notices/archive", "Puts notices aside that somebody has read, or back with “back”. What isn't in order stays so, and is only new again if it happens anew.", Right{Group: "system", Change: true}, Aside{}, notify.View{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x Aside
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			s.Notices.Archive(x.IDs, !x.Back)
			return s.Notices.View(), nil
		}),
		r("GET", "/notices/settings", "By which ways people are told. Passwords and tokens aren't shown.", Right{Group: "settings"}, nil, notify.Settings{}, func(s *Server, _ http.ResponseWriter, _ *http.Request, _ access.Who) (any, error) {
			return s.Notices.Settings(), nil
		}),
		r("PUT", "/notices/settings", "Changes them. What isn't given stays as it was, also a password or token. If “ways” are given, all of them are needed. “was” is the name that a way had until now.", Right{Group: "settings", Change: true}, notify.Settings{}, notify.Settings{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			was := s.Notices.Settings()
			x := was
			x.Ways, x.PopUps.Takes = nil, nil // lists are given whole
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			if x.Ways == nil {
				x.Ways = was.Ways
			}
			if x.PopUps.Takes == nil {
				x.PopUps.Takes = was.PopUps.Takes
			}
			if err := s.Notices.Set(x); err != nil {
				return nil, refuse(err)
			}
			return s.Notices.Settings(), nil
		}),
		r("POST", "/notices/test", "Sends a message by one way now, also if it isn't saved yet.", Right{Group: "settings", Change: true}, notify.Way{}, Accepted{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x notify.Way
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			return Accepted{}, refuse(s.Notices.Test(q.Context(), x))
		}),
		r("POST", "/notices/telegram", "Finds the chats in which somebody has written to a Telegram bot, so that nobody has to look for their numbers.", Right{Group: "settings", Change: true}, notify.Way{}, []notify.Chat{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x notify.Way
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			l, err := s.Notices.Chats(q.Context(), x)
			return l, refuse(err)
		}),
		r("GET", "/logs", "What the server's programs say, newest last. ?of= chooses a part, ?find= a text, ?lines= how many, ?bad=1 only warnings and errors, and ?run= an earlier run from /logs/runs.", Right{Group: "system", Person: true, Admin: true}, nil, []Line{}, (*Server).logs),
		r("GET", "/logs/parts", "Whose lines can be chosen, and the earlier runs of the server whose lines are still there.", Right{Group: "system", Person: true, Admin: true}, nil, LogParts{}, (*Server).logParts),
		r("GET", "/logs/view", "The log with lines put together that belong together, newest last. ?of= chooses a part, also “container:NAME”, “machine:NAME” or “plugin:NAME”, ?find= a text, ?from= one program, ?lines= how many, ?level= the mildest kind from 0 to 7, ?boot= an earlier run, and ?at= a time to which to go.", Right{Group: "system", Person: true, Admin: true}, nil, LogView{}, (*Server).logView),
		r("GET", "/system/report", "A report for someone who helps. It has no names of shares, people or files, and no addresses, serial numbers or keys.", Right{Group: "system", Change: true}, nil, "text/plain; charset=utf-8", (*Server).report),
	}
}

// sortOf says which notes are about newer versions, as people may want those elsewhere.
func sortOf(key string) string {
	for _, x := range [][2]string{{"server:update ", "system"}, {"server:nvidia new", "plugins"}, {"plugins:", "plugins"}, {"docker:updates", "containers"}} {
		if strings.HasPrefix(key, x[0]) {
			return x[1]
		}
	}
	return ""
}

// Notices are only for what matters: trouble with the server or its drives, storage that is
// nearly full, and a new ArkNAS. pageOnly facts are shown on the page Problems, but aren't
// notices.
func pageOnly(key string) bool {
	return key == "docker:updates" || key == "plugins:updates" || key == "server:terms" || strings.HasPrefix(key, "server:") && strings.HasSuffix(key, " new")
}

// Noticed are the facts that become notices.
func Noticed(fs []notify.Fact, unsure func(key string) bool) ([]notify.Fact, func(key string) bool) {
	return slices.DeleteFunc(fs, func(f notify.Fact) bool { return pageOnly(f.Key) }), unsure
}

// Retired says which notices of earlier versions are of a kind that isn't made any more, so
// that they're dropped after the update.
func Retired(key string, l notify.Level) bool {
	if pageOnly(key) || strings.HasPrefix(key, "docker renewed ") || strings.HasPrefix(key, "docker port53 ") || strings.HasPrefix(key, "docker card ") {
		return true
	}
	for _, p := range []string{"started ", "check ", "docker backup ", "report ", "network ", "port ", "backup ", "problems "} {
		if strings.HasPrefix(key, p) && l == notify.Note {
			return true
		}
	}
	return false
}

// ReportNow says how the server is, in a few lines.
func (s *Server) ReportNow(ctx context.Context, booted time.Time) notify.Fact {
	ctx, done := context.WithTimeout(ctx, 20*time.Second)
	defer done()
	c := api.Dial(s.Storage)
	c.HTTP.Timeout = 15 * time.Second
	var a api.Array
	var ps []api.Pool
	bad := c.Do("GET", "/array", nil, &a)
	c.Do("GET", "/pools", nil, &ps)
	open := 0
	var first []string
	for _, n := range s.Notices.View().Notices {
		if n.Lasts && n.Level != notify.Note {
			if open++; open <= 5 {
				first = append(first, n.Title)
			}
		}
	}
	return report(a, bad, ps, open, first, time.Now(), booted)
}

func report(a api.Array, bad error, ps []api.Pool, open int, first []string, now, booted time.Time) notify.Fact {
	// All in order, it only goes to the ways that take reports. Otherwise it's a notice too.
	f := notify.Fact{Key: "report " + now.Format(time.RFC3339), Level: notify.Note, Title: "Report: everything is in order", Page: "/"}
	var l []string
	if open > 0 {
		f.Level = notify.Warning
		f.Title = fmt.Sprintf("Report: %d things need attention", open)
		if open == 1 {
			f.Title = "Report: 1 thing needs attention"
		}
		l = append(l, first...)
		if open > len(first) {
			l = append(l, fmt.Sprintf("And %d more", open-len(first)))
		}
	}
	room := func(used, all uint64) string {
		return fmt.Sprintf("%s of %s used (%d%%)", size(used), size(all), 100*used/max(1, all))
	}
	if bad != nil {
		f.Level, f.Title = notify.Warning, "Report: the storage service doesn't answer"
	} else if len(a.Slots) > 0 {
		var used, all, errs uint64
		ok := 0
		for _, x := range a.Slots {
			if errs += x.Errors; x.Condition == "ok" {
				ok++
			}
			if !x.Parity {
				used, all = used+x.Used, all+x.Room
			}
		}
		t := fmt.Sprintf("Array: %s, %d of %d disks in order", a.State, ok, len(a.Slots))
		if all > 0 {
			t += ", " + room(used, all)
		}
		if errs > 0 {
			t += fmt.Sprintf(", %d errors", errs)
		}
		l = append(l, t)
		if r := a.LastRun; r != nil && !r.Ended.IsZero() {
			l = append(l, fmt.Sprintf("Last parity check: %s, %d errors", r.Ended.Local().Format("2 January 2006"), r.Errors))
		}
	}
	for _, p := range ps {
		if !p.Known {
			continue
		}
		t := "Pool " + p.Name + ": " + p.State
		if p.State == "open" && p.Bytes > 0 {
			t += ", " + room(p.Used, p.Bytes)
		}
		if p.Trouble != "" {
			t += ", " + p.Trouble
		}
		l = append(l, t)
	}
	if d := int(now.Sub(booted).Hours() / 24); d == 1 {
		l = append(l, "Running for 1 day")
	} else if d > 1 {
		l = append(l, fmt.Sprintf("Running for %d days", d))
	}
	if len(l) > 0 {
		f.Text = strings.Join(l, ".\n") + "."
	}
	return f
}

func size(n uint64) string {
	x, i := float64(n), 0
	for x >= 999.5 && i < 5 {
		x, i = x/1000, i+1
	}
	return fmt.Sprintf("%.3g %s", x, []string{"B", "KB", "MB", "GB", "TB", "PB"}[i])
}

const tries = 10 // failed sign-ins in ten minutes

// Facts says what isn't in order now, and tells what has happened. For the parts that don't
// answer, unsure is true.
func (s *Server) Facts(ctx context.Context, booted time.Time) (out []notify.Fact, unsure func(key string) bool) {
	ctx, done := context.WithTimeout(ctx, 20*time.Second)
	defer done()
	var silent []string
	add := func(key string, l notify.Level, title, text, do, page string) {
		f := notify.Fact{Key: key, Level: l, Title: title, Text: capital(text), Do: do, Page: page}
		if l == notify.Note {
			f.Sort = sortOf(key)
		}
		out = append(out, f)
	}
	c := api.Dial(s.Storage)
	c.HTTP.Timeout = 15 * time.Second
	var a api.Array
	if err := c.Do("GET", "/array", nil, &a); err != nil {
		silent = append(silent, "storage:")
		add("server:storage", notify.Urgent, "The storage service doesn't answer", "", "Look at the server's log, and restart the server if it stays like this", "/tools/logs")
	} else {
		storageFacts(a, add)
		if r := a.LastRun; r != nil && !r.Ended.IsZero() && r.Outcome == "finished" {
			key := "check " + r.Ended.UTC().Format(time.RFC3339)
			switch {
			case r.Ended.Before(booted): // it was told before the restart
				s.Notices.Known(key)
			case r.Errors == 0:
				if s.Notices.Known(key) {
					log.Print("the parity check found no errors")
				}
			default:
				n := fmt.Sprintf("%d errors", r.Errors)
				if r.Errors == 1 {
					n = "1 error"
				}
				s.Notices.Once(notify.Fact{Key: key, Level: notify.Warning, Title: "The parity check found " + n, Text: r.Advice, Page: "/main"})
			}
		}
	}
	if s.Starter != nil && exists(filepath.Join(s.Config, spare.File)) {
		if v, err := s.Starter.recent(ctx); err != nil {
			silent = append(silent, "server:start ")
		} else {
			startFacts(v, time.Now(), add)
		}
	}
	var g guest.View
	if err := c.Do("GET", "/guests", nil, &g); err == nil {
		for _, p := range g.Problems {
			add("storage:guest "+p, notify.Warning, capital(p), "", "", "/main")
		}
	}
	var m api.Mover
	if err := c.Do("GET", "/mover", nil, &m); err == nil && m.Last != nil && m.Last.State == "failed" {
		s.Notices.Once(notify.Fact{Key: "mover " + m.Last.Ended.UTC().Format(time.RFC3339), Level: notify.Warning, Title: "The mover had to give up", Text: capital(m.Last.Why), Page: "/shares"})
	}

	if d, err := s.Docker.Look(ctx, ""); err != nil {
		silent = append(silent, "docker:")
	} else {
		if d.State == "failed" {
			add("docker:", notify.Warning, "Docker doesn't run", d.Why, "", "/docker")
		}
		for _, n := range d.Notes {
			add("docker:note "+n, notify.Warning, "A container's description can't be used", n, "", "/docker")
		}
		var fresh, card []string
		for _, x := range d.Apps {
			if x.State == "restarting" {
				add("docker:loop "+x.Name, notify.Warning, "The container "+x.Name+" ends again and again", x.Status, "Its log says why", "/docker")
			} else if docker.NeedsCard(x.Why) {
				card = append(card, x.Name)
			} else if x.Start && x.Why != "" && x.State != "waiting" && x.State != "running" {
				add("docker:app "+x.Name, notify.Warning, "The container "+x.Name+" doesn't run", x.Why, "", "/docker")
			}
			if x.Update {
				fresh = append(fresh, x.Name)
			}
		}
		for _, x := range d.Stacks {
			if x.Start && x.Why != "" && x.State != "waiting" && x.State != "running" {
				add("docker:stack "+x.Name, notify.Warning, "The group "+x.Name+" doesn't run", x.Why, "", "/docker")
			}
			if x.Update {
				fresh = append(fresh, x.Name)
			}
		}
		if len(card) > 0 { // one notice for all of them
			add("docker:card", notify.Warning, "Containers need an Nvidia card", "This server has none. Not started: "+strings.Join(card, ", "), "Remove the card from their settings to start them without one", "/docker")
		}
		if len(fresh) > 0 {
			add("docker:updates", notify.Note, "There are updates for containers", "For "+strings.Join(fresh, ", "), "", "/docker")
		}
	}
	if v, err := s.VMs.Look(); err != nil {
		silent = append(silent, "vms:")
	} else {
		if v.State == "failed" {
			add("vms:", notify.Warning, "Virtual machines can't run", v.Why, "", "/vms")
		}
		for _, n := range v.Notes {
			add("vms:note "+n, notify.Warning, "Something is wrong with virtual machines", n, "", "/vms")
		}
		for _, x := range v.Machines {
			if x.Start && x.Why != "" && x.State == "stopped" {
				add("vms:machine "+x.Name, notify.Warning, "The machine "+x.Name+" doesn't run", x.Why, "", "/vms")
			}
		}
	}

	vpnFacts(s.VPN.View(), add)
	s.certFacts(time.Now(), add)
	firewallFacts(s.Firewall.View(), add)
	tailnetFacts(s.Tailnet.View(), add)
	upsFacts(s.UPS.View(), s.UPS.Silent(), add)
	s.healthFacts(add)
	s.publicFacts(add)
	if s.DDNS != nil {
		for _, p := range s.DDNS.Problems() {
			add("network:ddns "+p.Name, notify.Warning, p.Name+" doesn't follow the public address", p.Why, "Look at the provider's token and the name under Settings, Dynamic DNS. It's tried again every 5 minutes", "/settings/ddns")
		}
	}

	n, from := 0, ""
	for _, e := range s.SignIns.List() {
		if time.Since(e.Time) < 10*time.Minute && e.Problem != "" {
			n++
			from = e.From
		}
	}
	if n >= tries {
		add("server:sign-in", notify.Warning, "Somebody tries to sign in again and again", "The last attempts came from "+from, "If it's nobody you know, find out which computer that is. Each wrong attempt makes the next one slower", "/tools/logs")
	}
	s.updateFacts(ctx, add)
	termsFacts(s.Terms(), add)
	if s.Plugins != nil {
		var fresh []string
		for _, p := range s.Plugins.List() {
			if p.Newer != "" {
				fresh = append(fresh, p.Manifest.Name)
			}
		}
		if len(fresh) > 0 {
			add("plugins:updates", notify.Note, "There are updates for plugins", "For "+strings.Join(fresh, ", "), "", "/plugins")
		}
	}
	coolingFacts(s.Cooler, add)
	s.scriptFacts(add)
	packageFacts("nvidia", "Nvidia's driver", "Containers that use the card can't run until then. Get the version that fits on its page", "/plugins/nvidia", s.Extra.View(), add)
	packageFacts("tailscale package", "Tailscale", "Install it again on the page Plugins", "/plugins", s.Tail.View(), add)
	if v := s.Journal.View(); v.SendWhy != "" {
		add("server:log send", notify.Warning, "The log can't be sent to "+v.To, v.SendWhy, "", "/settings/logs")
	} else if v.TakeWhy != "" {
		add("server:log take", notify.Warning, "Logs of other devices can't come in", v.TakeWhy, "", "/settings/logs")
	}
	if v := s.Boot.See(ctx); v.State == "failed" {
		add("server:boot options", notify.Warning, "The new boot options didn't work", "The server was started once with them, but something didn't run. The former ones are used again.", "Change them, or undo what was changed", "/settings/boot")
	}
	for d, why := range s.ZFS.Faults() {
		add("server:snapshots "+d, notify.Warning, "Snapshots of "+d+" weren't made", why, "Make one by hand on the page ZFS to see whether it works again", "/tools/zfs")
	}
	if s.More != nil {
		out = append(out, s.More()...)
	}
	return out, func(key string) bool {
		for _, p := range silent {
			if strings.HasPrefix(key, p) {
				return true
			}
		}
		return false
	}
}

func storageFacts(a api.Array, add func(key string, l notify.Level, title, text, do, page string)) {
	if a.Error != "" {
		add("storage:state", notify.Urgent, "The array's state is unknown", a.Error, "", "/main")
	}
	if a.Stick != "" {
		add("storage:stick", notify.Warning, "Settings can't be saved on the boot stick", a.Stick, "", "/main")
	}
	if a.Cut != "" {
		add("storage:cut", notify.Warning, "A change to the array was cut short", a.Cut, "", "/main")
	}
	said := map[string]bool{}
	for _, x := range a.Alerts {
		said[x.Text] = true
		l := notify.Level(x.Level)
		if l != notify.Note && l != notify.Urgent {
			l = notify.Warning
		}
		t := capital(x.Text)
		if x.Name != "" {
			t = capital(x.Name) + ": " + x.Text
		}
		about := ""
		if x.Drive != "" {
			about = "The drive is " + x.Drive
		}
		add("storage:"+x.What+" "+x.Drive, l, t, about, x.Do, "/main")
	}
	for _, x := range a.Notices {
		if !said[x.Text] && !strings.HasSuffix(x.Text, "waits for its key") { // there is an alert for all of these together
			t := capital(x.Text)
			if x.Slot != "" {
				t = capital(x.Slot) + ": " + x.Text
			}
			add("storage:notice "+x.Slot+" "+x.Text, notify.Warning, t, "", "", "/main")
		}
	}
}

func capital(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
