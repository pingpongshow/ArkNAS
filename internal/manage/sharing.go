package manage

import (
	"cmp"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"arrayinspect/internal/access"
)

// Sharing is how the two services that offer shares to other computers are doing.
type Sharing struct {
	SMB Service `json:"smb"`
	NFS Service `json:"nfs"`
	// Names are the names and numbers by which other computers find the server.
	Names []string `json:"names"`
}

// Service is one of them. It only runs while a share uses it.
type Service struct {
	Running bool     `json:"running"`
	Clients []Client `json:"clients"`
	// Busy is how often, in percent, nobody was free to answer a computer at once. It's only
	// known for NFS.
	Busy int `json:"busy_percent"`
}

// Client is another computer that is connected now.
type Client struct {
	Who       string    `json:"who,omitempty"`
	From      string    `json:"from"`
	Shares    []string  `json:"shares"`
	Files     int       `json:"files"`             // how many are open
	Version   string    `json:"version,omitempty"` // of the language it speaks with the server
	Encrypted bool      `json:"encrypted"`
	Since     time.Time `json:"since,omitzero"`
}

func (s *Server) sharing(_ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
	ctx, stop := context.WithTimeout(q.Context(), 6*time.Second)
	defer stop()
	v := s.Host.Sharing(ctx)
	name := strings.ToLower(s.Host.Name())
	v.Names = []string{name, name + ".local"}
	for _, a := range addresses() {
		if a.To4() != nil || a.IsGlobalUnicast() && !a.IsPrivate() {
			v.Names = append(v.Names, a.String())
		}
	}
	return v, nil
}

// stamp reads a time as Samba writes it.
func stamp(s string) time.Time {
	for _, l := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999-0700", "2006-01-02 15:04:05.999999 -0700"} {
		if t, err := time.Parse(l, s); err == nil {
			return t.UTC().Truncate(time.Second)
		}
	}
	return time.Time{}
}

// dialects are Samba's words for the versions, and what others call them.
var dialects = map[string]string{"SMB2_02": "SMB 2.0.2", "SMB2_10": "SMB 2.1", "SMB3_00": "SMB 3.0", "SMB3_02": "SMB 3.0.2", "SMB3_11": "SMB 3.1.1"}

// smbClients understands what "smbstatus --json" says about who is connected.
func smbClients(b []byte) []Client {
	type server struct {
		PID string `json:"pid"`
	}
	type cipher struct {
		Degree string `json:"degree"`
	}
	var x struct {
		Sessions map[string]struct {
			Server  server `json:"server_id"`
			Name    string `json:"username"`
			From    string `json:"remote_machine"`
			Where   string `json:"hostname"`
			Dialect string `json:"session_dialect"`
			Cipher  cipher `json:"encryption"`
		} `json:"sessions"`
		Trees map[string]struct {
			Share  string `json:"service"`
			Server server `json:"server_id"`
			Since  string `json:"connected_at"`
		} `json:"tcons"`
	}
	json.Unmarshal(b, &x)
	open := map[string]int{}
	for _, o := range smbCounts(b) {
		open[o.Who+"\x00"+o.From] += o.Count
	}
	by := map[string]*Client{}
	of := map[string][]*Client{} // of each process
	for _, s := range x.Sessions {
		from := cmp.Or(s.From, s.Where)
		k := s.Name + "\x00" + from
		c := by[k]
		if c == nil {
			c = &Client{Who: s.Name, From: from, Shares: []string{}, Files: open[k], Version: cmp.Or(dialects[s.Dialect], s.Dialect), Encrypted: true}
			by[k] = c
		}
		c.Encrypted = c.Encrypted && s.Cipher.Degree == "full"
		of[s.Server.PID] = append(of[s.Server.PID], c)
	}
	for _, t := range x.Trees {
		at := stamp(t.Since)
		for _, c := range of[t.Server.PID] {
			if t.Share != "IPC$" && !slices.Contains(c.Shares, t.Share) {
				c.Shares = append(c.Shares, t.Share)
			}
			if !at.IsZero() && (c.Since.IsZero() || at.Before(c.Since)) {
				c.Since = at
			}
		}
	}
	return sorted(by)
}

func sorted(by map[string]*Client) []Client {
	out := []Client{}
	for _, c := range by {
		slices.Sort(c.Shares)
		out = append(out, *c)
	}
	slices.SortFunc(out, func(a, b Client) int {
		return cmp.Or(strings.Compare(a.Who, b.Who), strings.Compare(a.From, b.From))
	})
	return out
}

// nfsClients puts together what the kernel knows about computers with version 4, and those
// that are only connected, which use version 3. proc is "/proc".
func nfsClients(proc, known string) []Client {
	by := map[string]*Client{}
	dirs, _ := filepath.Glob(filepath.Join(proc, "fs/nfsd/clients/*"))
	for _, d := range dirs {
		info, err := os.ReadFile(filepath.Join(d, "info"))
		if err != nil {
			continue
		}
		c := Client{Version: "NFS 4", Shares: []string{}}
		for l := range strings.Lines(string(info)) {
			k, v, _ := strings.Cut(strings.TrimSpace(l), ": ")
			switch v = strings.Trim(v, `"`); k {
			case "address":
				c.From = v
				if h, _, err := net.SplitHostPort(v); err == nil {
					c.From = h
				}
			case "minor version":
				c.Version = "NFS 4." + v
			}
		}
		if c.From = bare(c.From); c.From == "" {
			continue
		}
		states, _ := os.ReadFile(filepath.Join(d, "states"))
		for l := range strings.Lines(string(states)) {
			if strings.Contains(l, "type: open") {
				c.Files++
			}
			if _, n, ok := strings.Cut(l, `filename: "`); ok {
				n, _, _ = strings.Cut(strings.TrimPrefix(n, "/"), "/")
				if n = strings.Trim(unescape(n), `"`); n != "" && !slices.Contains(c.Shares, n) {
					c.Shares = append(c.Shares, n)
				}
			}
		}
		if was := by[c.From]; was != nil { // one computer can be there several times
			was.Files += c.Files
			for _, n := range c.Shares {
				if !slices.Contains(was.Shares, n) {
					was.Shares = append(was.Shares, n)
				}
			}
			continue
		}
		by[c.From] = &c
	}
	// Version 3 only leaves a list of who mounted what, which is seldom tidied up.
	mounts := map[string][]string{}
	b, _ := os.ReadFile(known)
	for l := range strings.Lines(string(b)) {
		if i := strings.Index(l, ":/"); i > 0 {
			at, _, _ := strings.Cut(l[i+1:], ":0x")
			h := bare(strings.Trim(l[:i], "[]"))
			mounts[h] = append(mounts[h], filepath.Base(strings.TrimSpace(at)))
		}
	}
	for _, f := range []string{"tcp", "tcp6"} {
		b, _ := os.ReadFile(filepath.Join(proc, "net", f))
		for _, from := range connected(string(b), 2049) {
			if by[from] == nil {
				by[from] = &Client{From: from, Version: "NFS 3", Shares: slices.Compact(slices.Sorted(slices.Values(mounts[from])))}
				if by[from].Shares == nil {
					by[from].Shares = []string{}
				}
			}
		}
	}
	return sorted(by)
}

// unescape turns \040 into a space.
func unescape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// bare writes an address in the usual way.
func bare(a string) string {
	h, _, _ := strings.Cut(a, "%")
	if ip := net.ParseIP(h); ip != nil {
		return ip.String()
	}
	return a
}

// connected lists the computers that have a connection to a port of this one, from the
// kernel's own table.
func connected(table string, port uint64) (out []string) {
	for l := range strings.Lines(table) {
		f := strings.Fields(l)
		if len(f) < 4 || f[3] != "01" {
			continue
		}
		_, p, _ := strings.Cut(f[1], ":")
		if n, err := strconv.ParseUint(p, 16, 16); err != nil || n != port {
			continue
		}
		h, _, _ := strings.Cut(f[2], ":")
		var ip net.IP
		for i := 0; i+8 <= len(h); i += 8 { // each part is a number as the processor keeps it
			n, err := strconv.ParseUint(h[i:i+8], 16, 32)
			if err != nil {
				break
			}
			ip = append(ip, byte(n), byte(n>>8), byte(n>>16), byte(n>>24))
		}
		if a := ip.String(); (len(ip) == 4 || len(ip) == 16) && !ip.IsLoopback() && !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	return out
}

// lacking says how often no thread of the NFS server was idle when a request came, in percent.
// It's 0 until there were enough of them to tell.
func lacking(stats string) int {
	var asked, woken uint64
	for l := range strings.Lines(stats) {
		f := strings.Fields(l)
		if len(f) < 4 || f[0] == "#" {
			continue
		}
		a, _ := strconv.ParseUint(f[2], 10, 64)
		w, _ := strconv.ParseUint(f[3], 10, 64)
		asked, woken = asked+a, woken+w
	}
	if asked < 10000 || woken >= asked {
		return 0
	}
	return int((asked - woken) * 100 / asked)
}
