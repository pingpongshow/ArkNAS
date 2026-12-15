// Package unraidcfg reads a copy of an Unraid boot stick's config folder.
//
// It never opens files that hold passwords or keys: shadow, smbpasswd,
// secrets.tdb, licence keys, ssh, ssl and wireguard are only checked for.
package unraidcfg

import (
	"bufio"
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

type KV map[string]string

func (k KV) Yes(key string) bool { v := strings.ToLower(k[key]); return v == "yes" || v == "enable" }

// ReadKV reads KEY="value" lines. Unraid writes Windows line endings.
func ReadKV(path string) (KV, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	out := KV{}
	for s := bufio.NewScanner(f); s.Scan(); {
		k, v, ok := strings.Cut(strings.TrimSpace(s.Text()), "=")
		if ok && !strings.HasPrefix(k, "#") {
			out[k] = strings.Trim(v, `"`)
		}
	}
	return out, nil
}

type Pool struct {
	Name, FSType, Profile, UUID string
	DiskIDs                     []string
}

type Share struct {
	Name, UseCache, Pool, Pool2 string
	Exported, NFS               bool
}

// Placement explains Unraid's storage setting in words.
func (s Share) Placement() string {
	dst := s.Pool2
	if dst == "" {
		dst = "array"
	}
	switch s.UseCache {
	case "only":
		return s.Pool + " only"
	case "yes":
		return s.Pool + " first, then moved to " + dst
	case "prefer":
		return s.Pool + " preferred, moved back from " + dst
	}
	return "array only"
}

type Container struct {
	Name, Image, Network string
	Privileged           bool
	TouchesBoot          bool
	Issues               []string
}

type Plugin struct {
	File, Name  string
	Replacement string
	Covered     bool
}

type Config struct {
	Dir          string
	ServerName   string // private
	Version      string
	Disk, Docker KV
	VMs, Share   KV
	Pools        []Pool
	Shares       []Share
	Containers   []Container
	Compose      int
	Plugins      []Plugin
	Scripts      int
	ScriptIssues int // scripts that use Unraid-only commands
	GoLines      int // added lines in the startup script
	Users        int
	Domain       bool
	HasWireguard bool
	HasSuper     bool
	Passthrough  bool
	Warnings     []string
}

// Only reports whether a script uses commands that only Unraid has.
func Only(script string) bool { return unraidOnly.MatchString(script) }

var unraidOnly = regexp.MustCompile(`mdcmd|emcmd|/usr/local/emhttp|/usr/local/sbin/(mover|notify|emcmd)|/boot/config/plugins|installpkg|update_cron`)

// Read summarises dir, which is the stick's config folder or the stick itself.
func Read(dir string) (*Config, error) {
	c := &Config{Dir: dir}
	if _, err := os.Stat(filepath.Join(dir, "config")); err == nil {
		if b, err := os.ReadFile(filepath.Join(dir, "changes.txt")); err == nil {
			if m := regexp.MustCompile(`(?i)version\s+(\d+\.\d+\.\d+\S*)`).FindSubmatch(b); m != nil {
				c.Version = string(m[1])
			}
		}
		dir = filepath.Join(dir, "config")
		c.Dir = dir
	}
	p := func(s ...string) string { return filepath.Join(append([]string{dir}, s...)...) }
	exists := func(s ...string) bool { _, err := os.Stat(p(s...)); return err == nil }
	load := func(name string) KV {
		kv, err := ReadKV(p(name))
		if err != nil {
			if !os.IsNotExist(err) {
				c.Warnings = append(c.Warnings, name+" could not be read")
			}
			return KV{}
		}
		return kv
	}
	c.Disk, c.Docker, c.VMs, c.Share = load("disk.cfg"), load("docker.cfg"), load("domain.cfg"), load("share.cfg")
	id := load("ident.cfg")
	c.ServerName, c.Domain = id["NAME"], id["SECURITY"] == "ads" || id["security"] == "ads"
	c.HasSuper, c.HasWireguard = exists("super.dat"), len(glob(p("wireguard", "*.conf"))) > 0
	if !c.HasSuper && len(c.Disk) == 0 && !exists("share.cfg") && !exists("pools") {
		return nil, fmt.Errorf("%s doesn't look like an Unraid config folder", dir)
	}
	if b, err := os.ReadFile(p("vfio-pci.cfg")); err == nil && len(strings.TrimSpace(string(b))) > 0 {
		c.Passthrough = true
	}

	for _, f := range glob(p("pools", "*.cfg")) {
		kv, err := ReadKV(f)
		if err != nil {
			c.Warnings = append(c.Warnings, "a pool file could not be read")
			continue
		}
		x := Pool{Name: base(f), FSType: kv["diskFsType"], Profile: kv["diskFsProfile"], UUID: kv["diskUUID"]}
		type nid struct {
			n  int
			id string
		}
		var ids []nid
		for k, v := range kv {
			if v == "" {
				continue
			}
			if k == "diskId" {
				ids = append(ids, nid{0, v})
			} else if s, ok := strings.CutPrefix(k, "diskId."); ok {
				n, _ := strconv.Atoi(s)
				ids = append(ids, nid{n, v})
			}
		}
		sort.Slice(ids, func(i, j int) bool { return ids[i].n < ids[j].n })
		for _, i := range ids {
			x.DiskIDs = append(x.DiskIDs, i.id)
		}
		c.Pools = append(c.Pools, x)
	}
	for _, f := range glob(p("shares", "*.cfg")) {
		kv, err := ReadKV(f)
		if err != nil {
			c.Warnings = append(c.Warnings, "a share file could not be read")
			continue
		}
		c.Shares = append(c.Shares, Share{Name: base(f), UseCache: kv["shareUseCache"], Pool: kv["shareCachePool"], Pool2: kv["shareCachePool2"],
			Exported: kv["shareExport"] != "" && kv["shareExport"] != "-", NFS: kv["shareExportNFS"] == "e"})
	}
	for _, f := range glob(p("plugins", "dockerMan", "templates-user", "*.xml")) {
		if t, err := readTemplate(f); err == nil {
			c.Containers = append(c.Containers, t)
		} else {
			c.Warnings = append(c.Warnings, "a container template could not be read")
		}
	}
	for _, f := range glob(p("plugins", "compose.manager", "projects", "*")) {
		if s, err := os.Stat(f); err == nil && s.IsDir() {
			c.Compose++
		}
	}
	for _, f := range glob(p("plugins", "*.plg")) {
		n := base(f)
		x := Plugin{File: n, Name: n}
		if r, ok := replacements[strings.ToLower(n)]; ok {
			x.Name, x.Replacement, x.Covered = r.name, r.by, true
		}
		c.Plugins = append(c.Plugins, x)
	}
	for _, f := range glob(p("plugins", "user.scripts", "scripts", "*", "script")) {
		c.Scripts++
		if b, err := os.ReadFile(f); err == nil && unraidOnly.Match(b) {
			c.ScriptIssues++
		}
	}
	if b, err := os.ReadFile(p("go")); err == nil {
		for _, l := range strings.Split(string(b), "\n") {
			l = strings.TrimSpace(l)
			if l != "" && !strings.HasPrefix(l, "#") && !strings.Contains(l, "/usr/local/sbin/emhttp") {
				c.GoLines++
			}
		}
	}
	if b, err := os.ReadFile(p("passwd")); err == nil {
		for _, l := range strings.Split(string(b), "\n") {
			if f := strings.Split(l, ":"); len(f) > 2 {
				if n, _ := strconv.Atoi(f[2]); n >= 1000 && n < 65000 {
					c.Users++
				}
			}
		}
	}
	return c, nil
}

// glob lists matches, skipping the "._" files macOS leaves behind.
func glob(pat string) []string {
	m, _ := filepath.Glob(pat)
	var out []string
	for _, f := range m {
		if !strings.HasPrefix(filepath.Base(f), ".") {
			out = append(out, f)
		}
	}
	return out
}

func base(f string) string {
	b := filepath.Base(f)
	return strings.TrimSuffix(b, filepath.Ext(b))
}

func readTemplate(path string) (Container, error) {
	f, err := os.Open(path)
	if err != nil {
		return Container{}, err
	}
	defer f.Close()
	var t struct {
		Name, Repository, Network, Privileged, ExtraParams string
		Config                                             []struct {
			Type    string `xml:"Type,attr"`
			Default string `xml:"Default,attr"`
			Value   string `xml:",chardata"`
		}
	}
	if err := xml.NewDecoder(f).Decode(&t); err != nil {
		return Container{}, err
	}
	c := Container{Name: t.Name, Image: t.Repository, Network: t.Network, Privileged: strings.EqualFold(t.Privileged, "true")}
	for _, x := range t.Config {
		v := x.Value
		if v == "" {
			v = x.Default
		}
		if x.Type == "Path" && (v == "/boot" || strings.HasPrefix(v, "/boot/")) {
			c.TouchesBoot = true
		}
	}
	if c.Privileged {
		c.Issues = append(c.Issues, "has full access to the server")
	}
	if c.TouchesBoot {
		c.Issues = append(c.Issues, "uses the Unraid boot stick")
	}
	if strings.Contains(t.ExtraParams, "--runtime=nvidia") {
		c.Issues = append(c.Issues, "needs the Nvidia driver package")
	}
	return c, nil
}
