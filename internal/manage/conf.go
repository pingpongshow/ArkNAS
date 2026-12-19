package manage

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/BurntSushi/toml"
	"golang.org/x/crypto/chacha20poly1305"

	"arrayinspect/internal/access"
	"arrayinspect/internal/api"
	"arrayinspect/internal/notify"
	"arrayinspect/internal/rest"
	"arrayinspect/internal/settings"
	"arrayinspect/internal/task"
)

// The page Config: copies of the settings that the server makes by itself, restoring them, and
// resetting or erasing them. Nothing here touches the files of shares.

// Part is a part of the settings that can be restored or reset alone.
type Part struct {
	Key  string `json:"key"`
	Name string `json:"name"`
	// Alone says that it can be reset by itself.
	Alone bool   `json:"alone"`
	Says  string `json:"says,omitempty"` // what a reset does

	files []string
}

// confParts names every file of the settings. One that isn't here, such as of a later version, is
// only part of "everything".
var confParts = []Part{
	{"users", "Users, passwords and keys for programs", false, "", []string{"users.toml", "access.toml", "pictures"}},
	{"shares", "Settings of the shares", true, "Every share becomes private, and nobody can open it until you choose who may.", []string{"shares"}},
	{"storage", "Disk settings, schedules, and sharing with SMB and NFS", true, "Sleep, limits, parity check, mover, scrub, and what SMB and NFS offer are as after installing.", []string{"storage.toml", "smb-extra.conf", "snapshots.toml", "history.toml"}},
	{"network", "Network", true, "The server asks your router for an address. It may be another one than now.", []string{"network.toml", "proxy.toml", "ddns.toml", "public.toml", "public"}},
	{"firewall", "Firewall", true, "Nothing is blocked that isn't blocked after installing.", []string{"firewall.toml"}},
	{"vpn", "VPN and Tailscale", true, "Devices from outside can't connect any more until you set it up again.", []string{"vpn.toml", "tailscale.toml", "tailscale", "tailscale-containers"}},
	{"server", "Server, clock, power, start and fine tuning", true, "Name, time zone, ports of these pages, power, and start options are as after installing.", []string{"manage.toml", "assistant.toml", "tune.toml", "idle.toml", "boot.toml", "log.toml", "bays.toml", "ups.toml"}},
	{"ssh", "SSH and the certificate", true, "SSH is off, its keys are gone, and browsers warn about the new certificate.", []string{"ssh.toml", "ssh", "tls"}},
	{"notices", "Notifications", true, "Messages only appear in these pages until you set up a way again.", []string{"notify.toml"}},
	{"look", "Display, themes and home page", true, "For all users.", []string{"themes.toml", "home.toml", "home-keys.toml", "home-background.jpg"}},
	{"docker", "Containers", false, "", []string{"docker", "appsave.toml", "names.toml", "pihole.toml"}},
	{"vms", "Virtual machines", false, "", []string{"vms"}},
	{"backup", "Backup jobs", false, "", []string{"backup.toml", "backup-history.json", "backup"}},
	{"extras", "Plugins, packages and scripts", false, "", []string{"plugins", "extra.toml", "extra-tailscale.toml", "extra-intel.toml", "extra-amd.toml", "graphics.json", "scripts"}},
	{"away", "Disks and shares of other computers, and ways to unlock", false, "", []string{"guests.toml", "unlock.toml"}},
}

// kept is what stays through every reset but the last: who this server is, and which disks are where.
var stays = append([]string{"machine-id"}, layout...)

// What was there before is kept in the settings themselves, so that it comes and goes with them.
const (
	undoFile = "undo.tar.gz"
	undoNote = "undo.json"
	undoFor  = 30 * 24 * time.Hour
)

func init() { not = append(not, undoFile, undoNote, access.SessionsFile) }

// Undo says what can be taken back.
type Undo struct {
	What  string    `json:"what"` // such as "Restoring a config"
	Made  time.Time `json:"made"`
	Until time.Time `json:"until"`
	// Without says that the firmware of machines isn't in it.
	Without bool `json:"without_firmware,omitempty"`
}

// Copies are the choices for copies that the server makes by itself.
type Copies struct {
	On     bool   `toml:"on" json:"on"`
	Folder string `toml:"folder" json:"folder"` // below /mnt
	Keep   int    `toml:"keep" json:"keep"`
	// Key is made from the passphrase, with Salt. It's enough to encrypt, and can't be turned
	// back into the passphrase.
	Key  string `toml:"key" json:"-"`
	Salt string `toml:"salt" json:"-"`
	// Set says that there is a passphrase, and Passphrase sets a new one.
	Set        bool   `toml:"-" json:"has_passphrase"`
	Passphrase string `toml:"-" json:"passphrase,omitempty"`
}

// Copy is one of these copies.
type Copy struct {
	Name  string    `json:"name"`
	Bytes int64     `json:"bytes"`
	Made  time.Time `json:"made"`
}

// CopyLast says how the last copy went.
type CopyLast struct {
	At    time.Time `json:"at,omitzero"`
	Error string    `json:"error,omitempty"`
}

// ConfigView is what the page shows.
type ConfigView struct {
	Copies Copies   `json:"copies"`
	List   []Copy   `json:"list"`
	Last   CopyLast `json:"last"`
	// Stale says that no copy was made for long, or never, by hand or otherwise.
	Stale bool   `json:"stale"`
	Undo  *Undo  `json:"undo,omitempty"`
	Parts []Part `json:"parts"`
	// Counts are what would go away, such as "users".
	Counts map[string]int `json:"counts"`
	// Stops are reasons why nothing can be reset now, and StopsErase those for erasing everything.
	Stops      []string `json:"stops"`
	StopsErase []string `json:"stops_erase"`
	// Vaults is encrypted storage.
	Vaults []string `json:"encrypted"`
	Trial  bool     `json:"trial"`
	Ending *Ending  `json:"ending,omitempty"`
}

// Ending is a reset that begins in a moment, if nobody stops it.
type Ending struct {
	What string    `json:"what"`
	By   string    `json:"by"`
	At   time.Time `json:"at"`
}

// Reset asks for one.
type Reset struct {
	What     string `json:"what"` // "part", "settings" or "everything"
	Part     string `json:"part,omitempty"`
	Password string `json:"password"`
	Name     string `json:"name"` // of the server, typed by hand
	Code     string `json:"code,omitempty"`
	Unsaved  bool   `json:"unsaved"` // going on without a copy of the settings
	// Given are names of encrypted storage whose files are given up, as nobody knows the passphrase.
	Given []string `json:"given_up,omitempty"`
	Keys  []string `json:"passphrases,omitempty"`
}

const confFile = "config-copies.toml"

// confs keeps what belongs to this page.
type confs struct {
	mu     sync.Mutex
	set    *Copies
	last   time.Time
	error  string
	sum    string    // of what was saved the last time
	asked  time.Time // when somebody took a copy to their own computer
	ending *Ending
	stop   func()
	proof  map[string]time.Time // sessions that have taken a copy
}

type confNote struct {
	Copies
	Last  time.Time `toml:"last,omitempty"`
	Error string    `toml:"error,omitempty"`
	Sum   string    `toml:"sum,omitempty"`
	Asked time.Time `toml:"asked,omitempty"`
}

// conf reads the file once. s.confs.mu is locked.
func (s *Server) conf() *Copies {
	c := &s.confs
	if c.set == nil {
		x := confNote{Copies: Copies{Keep: 30}}
		if _, err := toml.DecodeFile(filepath.Join(s.Config, confFile), &x); err != nil && !os.IsNotExist(err) {
			log.Printf("the choices for copies of the config can't be read: %v", err)
		}
		x.Set = x.Key != ""
		c.set, c.last, c.error, c.sum, c.asked = &x.Copies, x.Last, x.Error, x.Sum, x.Asked
	}
	return c.set
}

func (s *Server) keepConf() error {
	c := &s.confs
	var b bytes.Buffer
	if err := toml.NewEncoder(&b).Encode(confNote{*s.conf(), c.last, c.error, c.sum, c.asked}); err != nil {
		return err
	}
	if err := put(filepath.Join(s.Config, confFile), b.String(), 0o600); err != nil {
		return err
	}
	return s.Persist()
}

// spot opens the folder for copies without following links out of the share or pool.
func spot(folder string) (*os.Root, string, error) {
	f := filepath.Clean(folder)
	p := strings.Split(strings.TrimPrefix(f, mntFolder+"/"), "/")
	if !strings.HasPrefix(f, mntFolder+"/") || p[0] == "" {
		return nil, "", errors.New("the copies need a folder in a share or on a pool, such as /mnt/user/backups/config")
	}
	base, rest := filepath.Join(mntFolder, p[0]), p[1:]
	if p[0] == "user" {
		if len(rest) == 0 {
			return nil, "", errors.New("choose a share, or a folder in one")
		}
		base, rest = filepath.Join(base, rest[0]), rest[1:]
	}
	if i, err := os.Lstat(base); err != nil || !i.IsDir() {
		return nil, "", fmt.Errorf("%s isn't there. Is storage started?", base)
	}
	r, err := os.OpenRoot(base)
	if err != nil {
		return nil, "", err
	}
	in := filepath.Join(rest...)
	if in == "" {
		in = "."
	}
	return r, in, nil
}

var mntFolder = "/mnt"

const copyEnd = ".arknas"

// copies lists what is there, the newest first.
func (s *Server) copies(folder string) ([]Copy, error) {
	if folder == "" {
		return []Copy{}, nil
	}
	r, in, err := spot(folder)
	if err != nil {
		return []Copy{}, err
	}
	defer r.Close()
	f, err := r.Open(in)
	if os.IsNotExist(err) {
		return []Copy{}, nil
	} else if err != nil {
		return []Copy{}, err
	}
	defer f.Close()
	es, err := f.ReadDir(-1)
	out := []Copy{}
	for _, e := range es {
		if i, err := e.Info(); err == nil && i.Mode().IsRegular() && strings.HasSuffix(e.Name(), copyEnd) {
			out = append(out, Copy{e.Name(), i.Size(), i.ModTime().UTC()})
		}
	}
	slices.SortFunc(out, func(a, b Copy) int { return b.Made.Compare(a.Made) })
	return out, err
}

// CopyConfig makes a copy if one is due: at most once a day, and only if something has changed.
func (s *Server) CopyConfig(now time.Time, force bool) error {
	s.confs.mu.Lock()
	defer s.confs.mu.Unlock()
	x, c := s.conf(), &s.confs
	if !x.On || !x.Set || !force && now.Sub(c.last) < 24*time.Hour && now.After(c.last) {
		return nil
	}
	did, err := s.copyConfig(now, force)
	if err == nil && !did {
		return nil
	}
	was := c.error
	if c.error = ""; err != nil {
		c.error = err.Error()
		if !force {
			// It's tried again in an hour, and told only once.
			c.last = now.Add(-23 * time.Hour)
			if was == "" && s.Notices != nil {
				s.Notices.Once(notify.Fact{Key: "config copy " + now.Format(time.DateOnly), Level: notify.Warning, Title: "The config wasn't copied", Text: capital(c.error), Do: "Look at the page Config. The copies from before are still there", Page: "/tools/config"})
			}
		}
	} else {
		c.last = now.UTC()
	}
	return errors.Join(err, s.keepConf())
}

func (s *Server) copyConfig(now time.Time, force bool) (bool, error) {
	x, c := s.conf(), &s.confs
	data, _, err := s.plainConfig()
	if err != nil {
		return false, err
	}
	h := sha256.Sum256(data)
	sum := hex.EncodeToString(h[:])
	if sum == c.sum && !force {
		return false, nil
	}
	key, e1 := hex.DecodeString(x.Key)
	salt, e2 := hex.DecodeString(x.Salt)
	if err := errors.Join(e1, e2); err != nil {
		return false, errors.New("the passphrase for the copies is damaged. Set it again")
	}
	a := About{Server: s.Host.Name(), Version: s.Version, Made: now.UTC().Truncate(time.Second), Salt: salt, Nonce: make([]byte, chacha20poly1305.NonceSizeX)}
	rand.Read(a.Nonce)
	b, err := sealWith(key, a, data)
	if err != nil {
		return false, err
	}
	r, in, err := spot(x.Folder)
	if err != nil {
		return false, err
	}
	defer r.Close()
	if err := r.MkdirAll(in, 0o700); err != nil {
		return false, err
	}
	name := filepath.Join(in, fmt.Sprintf("%s-%s%s", a.Server, now.Format("2006-01-02-150405"), copyEnd))
	f, err := r.OpenFile(name+".part", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if os.IsExist(err) {
		if err = r.Remove(name + ".part"); err == nil {
			f, err = r.OpenFile(name+".part", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		}
	}
	if err != nil {
		return false, err
	}
	_, err = f.Write(b)
	if err = errors.Join(err, f.Sync(), f.Close()); err == nil {
		err = r.Rename(name+".part", name)
	}
	if err != nil {
		return false, errors.Join(err, r.Remove(name+".part"))
	}
	c.sum = sum
	// Only those that this server made by its own name are cleared away.
	all, err := s.copies(x.Folder)
	n := 0
	for _, y := range all {
		if rest, ok := strings.CutPrefix(y.Name, a.Server+"-"); !ok || len(rest) != len("2006-01-02-150405")+len(copyEnd) {
			continue
		}
		if n++; n > x.Keep {
			err = errors.Join(err, r.Remove(filepath.Join(in, y.Name)))
		}
	}
	return true, err
}

// plainConfig is all settings in one tar, with the firmware of machines if it fits.
func (s *Server) plainConfig() (b []byte, without []string, err error) {
	more := map[string][]byte{}
	if s.VMs != nil {
		var chips map[string][]byte
		chips, without = s.VMs.Backup()
		for n, b := range chips {
			more[chip(n)] = b
		}
	}
	if b, err = pick(s.Config, more); err == nil && tooBig(b) { // it must fit on the stick again
		without = s.VMs.Names()
		b, err = pick(s.Config, nil)
	}
	return b, without, err
}

func (s *Server) undo() *Undo {
	b, err := os.ReadFile(filepath.Join(s.Config, undoNote))
	var u Undo
	if err != nil || json.Unmarshal(b, &u) != nil || time.Now().After(u.Until) || !exists(filepath.Join(s.Config, undoFile)) {
		return nil
	}
	return &u
}

// replace stages other settings, with the present ones beside them, and restarts the server.
// dir has the new ones. keep are files that stay as they are at that moment.
func (s *Server) replace(dir, what string, keep []string, undo bool) error {
	for _, n := range []string{undoFile, undoNote} {
		if err := os.RemoveAll(filepath.Join(dir, n)); err != nil {
			return err
		}
	}
	if undo {
		now, without, err := s.plainConfig()
		if err != nil {
			return err
		}
		add := func(b []byte, without bool) error {
			var z bytes.Buffer
			w := gzip.NewWriter(&z)
			w.Write(b)
			if err := w.Close(); err != nil {
				return err
			}
			made := time.Now().UTC().Truncate(time.Second)
			note, err := json.Marshal(Undo{what, made, made.Add(undoFor), without})
			return errors.Join(err, os.WriteFile(filepath.Join(dir, undoFile), z.Bytes(), 0o600), os.WriteFile(filepath.Join(dir, undoNote), note, 0o600))
		}
		if err := add(now, len(without) > 0); err != nil {
			return err
		}
		if b, err := settings.Pack(dir); err != nil {
			return err
		} else if tooBig(b) { // then without the firmware of machines, which is most of it
			if now, err = pick(s.Config, nil); err != nil {
				return err
			}
			if err := add(now, true); err != nil {
				return err
			}
		}
	}
	data, err := settings.Pack(dir)
	if err != nil {
		return err
	}
	if tooBig(data) {
		return errors.New("the settings are too large for keeping the present ones beside them on the boot drive. Download a copy, and remove machines that you don't need")
	}
	if err := s.busy(); err != nil {
		return err
	}
	if err := settings.Stage(s.Config, data, keep); err != nil {
		return err
	}
	if err := s.Persist(); err != nil {
		return errors.Join(err, settings.Unstage(s.Config))
	}
	if err := s.Host.Power("reboot"); err != nil {
		return errors.Join(err, settings.Unstage(s.Config), s.Persist())
	}
	return nil
}

// mixed makes a folder with the present settings, in which some confParts come from another folder,
// or are missing if that is "".
func (s *Server) mixed(from string, keys []string) (string, error) {
	tmp, err := os.MkdirTemp("", "config-")
	if err != nil {
		return "", err
	}
	b, _, err := s.plainConfig()
	if err == nil {
		err = settings.Unpack(b, tmp)
	}
	for _, p := range confParts {
		if err != nil || !slices.Contains(keys, p.Key) {
			continue
		}
		for _, f := range p.files {
			if err = errors.Join(err, os.RemoveAll(filepath.Join(tmp, f))); from != "" && err == nil {
				if e := os.Rename(filepath.Join(from, f), filepath.Join(tmp, f)); e != nil && !os.IsNotExist(e) {
					err = e
				}
			}
		}
	}
	if err != nil {
		os.RemoveAll(tmp)
		return "", err
	}
	return tmp, nil
}

// Differences says in words how other settings differ from the present ones.
func (s *Server) differences(dir string) []string {
	out := []string{}
	names := func(of string, pattern string) []string {
		fs, _ := filepath.Glob(filepath.Join(of, pattern))
		l := []string{}
		for _, f := range fs {
			l = append(l, strings.TrimSuffix(filepath.Base(f), filepath.Ext(f)))
		}
		return l
	}
	people := func(of string) []string {
		var x struct {
			User []struct {
				Name string `toml:"name"`
			} `toml:"user"`
		}
		toml.DecodeFile(filepath.Join(of, "users.toml"), &x)
		l := []string{}
		for _, u := range x.User {
			l = append(l, u.Name)
		}
		return l
	}
	compare := func(one, many string, then, now []string) {
		more, gone := []string{}, []string{}
		for _, n := range then {
			if !slices.Contains(now, n) {
				more = append(more, n)
			}
		}
		for _, n := range now {
			if !slices.Contains(then, n) {
				gone = append(gone, n)
			}
		}
		say := func(l []string, f string) {
			if len(l) > 0 {
				w := many
				if len(l) == 1 {
					w = one
				}
				some := l
				if len(l) > 8 {
					some = append(slices.Clone(l[:8]), "…")
				}
				out = append(out, fmt.Sprintf(f, len(l), w, strings.Join(some, ", ")))
			}
		}
		say(more, "%d %s more than now: %s")
		say(gone, "%d %s would be missing: %s")
	}
	compare("user", "users", people(dir), people(s.Config))
	compare("share with settings", "shares with settings", names(dir, "shares/*.toml"), names(s.Config, "shares/*.toml"))
	compare("container", "containers", names(dir, "docker/apps/*.toml"), names(s.Config, "docker/apps/*.toml"))
	compare("virtual machine", "virtual machines", names(dir, "vms/machines/*.xml"), names(s.Config, "vms/machines/*.xml"))
	for _, p := range confParts {
		if slices.Contains([]string{"users", "shares", "docker", "vms"}, p.Key) {
			continue
		}
		for _, f := range p.files {
			if !same(filepath.Join(dir, f), filepath.Join(s.Config, f)) {
				out = append(out, "Other settings: "+p.Name)
				break
			}
		}
	}
	return out
}

func same(a, b string) bool {
	x, e1 := settings.Pack(a)
	y, e2 := settings.Pack(b)
	if i, err := os.Stat(a); err == nil && !i.IsDir() {
		x, e1 = os.ReadFile(a)
		y, e2 = os.ReadFile(b)
	}
	return (e1 == nil) == (e2 == nil) && bytes.Equal(x, y)
}

// stops says why settings can't be reset now.
func (s *Server) stops(all bool) []string {
	out := []string{}
	var a api.Array
	if err := s.api.Do("GET", "/array", nil, &a); err != nil {
		return append(out, "The storage service doesn't answer, so nobody knows what it does now")
	}
	if a.Work != nil {
		out = append(out, "The array is working: "+a.Work.What+". Wait until it's done")
	} else if a.Busy {
		out = append(out, "Storage is being changed. Wait until that's done")
	}
	if s.Backups != nil {
		for _, j := range s.Backups.View().Jobs {
			if j.Now != nil {
				out = append(out, "The backup "+j.Name+" is running. Wait for its end, or stop it")
			}
		}
	}
	if s.Tasks != nil && slices.ContainsFunc(s.Tasks.List(), func(t task.Task) bool { return t.State == task.Running }) {
		out = append(out, "Something is being done with containers or machines. Wait until it's done")
	}
	if s.Files != nil && s.Files.Busy() {
		out = append(out, "Files are being copied or moved. Wait until it's done")
	}
	if all {
		for _, d := range a.Slots {
			if d.Condition != "ok" && d.Condition != "empty" && d.Condition != "" {
				out = append(out, capital(d.Name)+" isn't in order. Without the layout of the array, its files couldn't be had back from parity")
			}
		}
	}
	return out
}

func (s *Server) configView(q *http.Request) (any, error) {
	s.confs.mu.Lock()
	defer s.confs.mu.Unlock()
	v := ConfigView{Copies: *s.conf(), Parts: confParts, Counts: map[string]int{}, Undo: s.undo(), Stops: s.stops(false), StopsErase: []string{}, Vaults: []string{}, Trial: s.trying("") != nil, Ending: s.confs.ending}
	v.StopsErase = s.stops(true)
	var err error
	if v.List, err = s.copies(v.Copies.Folder); err != nil && v.Copies.On {
		v.Last.Error = err.Error()
	}
	v.Last.At = s.confs.last
	if s.confs.error != "" {
		v.Last.Error = s.confs.error
	}
	newest := s.confs.asked
	if len(v.List) > 0 && v.List[0].Made.After(newest) {
		newest = v.List[0].Made
	}
	v.Stale = time.Since(newest) > 30*24*time.Hour
	count := func(what, pattern string) {
		fs, _ := filepath.Glob(filepath.Join(s.Config, pattern))
		v.Counts[what] = len(fs)
	}
	count("shares", "shares/*.toml")
	count("containers", "docker/apps/*.toml")
	count("machines", "vms/machines/*.xml")
	count("scripts", "scripts/*")
	var us api.People
	if s.api.Do("GET", "/users", nil, &us) == nil {
		v.Counts["users"] = len(us.Users)
	}
	v.Vaults = s.vaults()
	return v, nil
}

func (s *Server) setCopies(_ http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
	s.confs.mu.Lock()
	x := *s.conf()
	s.confs.mu.Unlock()
	if err := rest.Read(q, &x); err != nil {
		return nil, err
	}
	if x.Keep < 1 || x.Keep > 1000 {
		return nil, rest.Invalid("between 1 and 1000 copies can be kept")
	}
	if x.Passphrase != "" {
		if len([]rune(x.Passphrase)) < 10 {
			return nil, rest.Invalid("the passphrase needs at least 10 characters. Everything that a thief would want is in these copies")
		}
		salt := make([]byte, 16)
		rand.Read(salt)
		x.Salt, x.Key, x.Passphrase = hex.EncodeToString(salt), hex.EncodeToString(stretch(x.Passphrase, salt)), ""
	}
	x.Set = x.Key != ""
	if x.On && !x.Set {
		return nil, rest.Invalid("the copies need a passphrase")
	}
	if x.On || x.Folder != "" {
		r, _, err := spot(x.Folder)
		if err != nil {
			return nil, rest.Invalid("%v", err)
		}
		r.Close()
		x.Folder = filepath.Clean(x.Folder)
	}
	s.confs.mu.Lock()
	first := x.On && (!s.conf().On || s.conf().Folder != x.Folder || s.conf().Key != x.Key)
	s.confs.set = &x
	err := s.keepConf()
	s.confs.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if first {
		if err := s.CopyConfig(time.Now(), true); err != nil {
			return nil, rest.Fail(http.StatusConflict, "refused", "it's set up, but the first copy didn't work: %v", err)
		}
	}
	return s.configView(q)
}

// vaults names encrypted storage, as the storage service does.
func (s *Server) vaults() []string {
	out := []string{}
	var a api.Array
	if s.api.Do("GET", "/array", nil, &a) == nil {
		for _, d := range a.Slots {
			if d.Encrypted {
				out = append(out, d.Name)
			}
		}
	}
	var ps []api.Pool
	if s.api.Do("GET", "/pools", nil, &ps) == nil {
		for _, p := range ps {
			if p.Encrypted {
				out = append(out, "pool "+p.Name)
			}
		}
	}
	return out
}

// fetched gives the bytes of one of the server's own copies.
func (s *Server) fetched(name string) ([]byte, error) {
	s.confs.mu.Lock()
	folder := s.conf().Folder
	s.confs.mu.Unlock()
	if name != filepath.Base(name) || !strings.HasSuffix(name, copyEnd) || folder == "" {
		return nil, rest.Fail(http.StatusNotFound, "unknown", "there is no such copy")
	}
	r, in, err := spot(folder)
	if err != nil {
		return nil, rest.Invalid("%v", err)
	}
	defer r.Close()
	f, err := r.Open(filepath.Join(in, name))
	if err != nil {
		return nil, rest.Fail(http.StatusNotFound, "unknown", "there is no such copy")
	}
	defer f.Close()
	if i, err := f.Stat(); err != nil || !i.Mode().IsRegular() || i.Size() > 2*settings.Size {
		return nil, rest.Invalid("this isn't a copy of the config")
	}
	return io.ReadAll(f)
}

// takeBack puts the settings from before a restore or reset in place again.
func (s *Server) takeBack(_ http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
	var x BackupWish
	if err := rest.Read(q, &x); err != nil {
		return nil, err
	}
	if err := s.trying("Taking back a change of the config"); err != nil {
		return nil, err
	}
	if err := s.Keeper.Again(who, x.Password, client(q)); err != nil {
		return nil, err
	}
	u := s.undo()
	if u == nil {
		return nil, rest.Fail(http.StatusConflict, "refused", "there is nothing that can be taken back")
	}
	f, err := os.Open(filepath.Join(s.Config, undoFile))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var data []byte
	z, err := gzip.NewReader(f)
	if err == nil {
		data, err = io.ReadAll(io.LimitReader(z, settings.Size))
	}
	if err != nil {
		return nil, fmt.Errorf("what was kept is damaged: %w", err)
	}
	tmp, err := os.MkdirTemp("", "undo-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	if err := settings.Unpack(data, tmp); err != nil {
		return nil, err
	}
	if err := s.replace(tmp, "Taking back: "+u.What, stays, true); err != nil {
		return nil, err
	}
	return Accepted{}, nil
}

var waits = time.Minute // until a reset really begins

// reset prepares one, and begins it a minute later if nobody stops it.
func (s *Server) reset(_ http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
	var x Reset
	if err := rest.Read(q, &x); err != nil {
		return nil, err
	}
	if err := s.trying("Resetting the config"); err != nil {
		return nil, err
	}
	what, i := "", slices.IndexFunc(confParts, func(p Part) bool { return p.Key == x.Part && p.Alone })
	switch x.What {
	case "part":
		if i < 0 {
			return nil, rest.Invalid("%q can't be reset by itself", x.Part)
		}
		what = "Resetting: " + confParts[i].Name
	case "settings":
		what = "Resetting all settings"
	case "everything":
		what = "Erasing the config"
	default:
		return nil, rest.Invalid("%q can't be reset", x.What)
	}
	if err := s.Keeper.Proof(who, x.Password, x.Code, client(q)); err != nil {
		return nil, err
	}
	if x.What != "part" {
		if !strings.EqualFold(strings.TrimSpace(x.Name), s.Host.Name()) {
			return nil, rest.Invalid("type the name of this server, %s, to agree", s.Host.Name())
		}
		s.confs.mu.Lock()
		at := s.confs.proof[who.Session]
		s.confs.mu.Unlock()
		if !x.Unsaved && time.Since(at) > time.Hour {
			return nil, rest.Fail(http.StatusConflict, "refused", "download the config first, or say that you don't want it")
		}
	}
	if l := s.stops(x.What == "everything"); len(l) > 0 {
		return nil, rest.Fail(http.StatusConflict, "busy", "%s", strings.Join(l, ". "))
	}
	if x.What == "everything" {
		if err := s.opens(x); err != nil {
			return nil, err
		}
	}
	s.confs.mu.Lock()
	defer s.confs.mu.Unlock()
	if s.confs.ending != nil {
		return nil, rest.Fail(http.StatusConflict, "busy", "%s begins in a moment already", strings.ToLower(s.confs.ending.What[:1])+s.confs.ending.What[1:])
	}
	ctx, cancel := context.WithCancel(context.Background())
	e := &Ending{what, who.Name, time.Now().Add(waits).UTC()}
	s.confs.ending, s.confs.stop = e, cancel
	log.Printf("%s was asked for by %s and begins in %s", what, who.Name, waits)
	go func() {
		defer func() {
			s.confs.mu.Lock()
			s.confs.ending, s.confs.stop = nil, nil
			s.confs.mu.Unlock()
		}()
		select {
		case <-ctx.Done():
			return
		case <-time.After(waits):
		}
		if err := s.doReset(x, what); err != nil {
			log.Printf("%s: %v", what, err)
			if s.Notices != nil {
				s.Notices.Once(notify.Fact{Key: "config reset " + e.At.Format(time.RFC3339), Level: notify.Warning, Title: what + " didn't work", Text: capital(err.Error()), Do: "Nothing was changed", Page: "/tools/config"})
			}
		}
	}()
	return e, nil
}

// opens checks that the passphrases of encrypted storage are known, as the layout goes away.
func (s *Server) opens(x Reset) error {
	left := s.vaults()
	for _, k := range x.Keys {
		if k == "" {
			continue
		}
		var t api.Tried
		if err := s.api.Do("POST", "/unlock/try", api.Opening{Key: k}, &t); err != nil {
			return err
		}
		left = slices.DeleteFunc(left, func(n string) bool { return slices.Contains(t.Opens, n) })
	}
	left = slices.DeleteFunc(left, func(n string) bool { return slices.Contains(x.Given, n) })
	if len(left) > 0 {
		return rest.Fail(http.StatusConflict, "refused", "no passphrase that you typed opens %s. Without it, nobody can read these files again", strings.Join(left, ", "))
	}
	return nil
}

func (s *Server) doReset(x Reset, what string) error {
	if l := s.stops(x.What == "everything"); len(l) > 0 { // it may have begun within this minute
		return errors.New(strings.Join(l, ". "))
	}
	switch x.What {
	case "part":
		tmp, err := s.mixed("", []string{x.Part})
		if err != nil {
			return err
		}
		defer os.RemoveAll(tmp)
		return s.replace(tmp, what, stays, true)
	}
	tmp, err := os.MkdirTemp("", "config-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if x.What == "settings" {
		return s.replace(tmp, what, stays, true)
	}
	// Both copies on the boot drive have to go, so the start is told to do that too.
	if err := os.WriteFile(filepath.Join(tmp, settings.Fresh), nil, 0o600); err != nil {
		return err
	}
	return s.replace(tmp, what, nil, false)
}

func (s *Server) stopReset(http.ResponseWriter, *http.Request, access.Who) (any, error) {
	s.confs.mu.Lock()
	defer s.confs.mu.Unlock()
	if s.confs.stop == nil {
		return nil, rest.Fail(http.StatusConflict, "refused", "nothing is about to be reset")
	}
	s.confs.stop()
	s.confs.ending, s.confs.stop = nil, nil
	return Accepted{}, nil
}

// confTook remembers that somebody has a copy of the settings.
func (s *Server) confTook(who access.Who) {
	s.confs.mu.Lock()
	defer s.confs.mu.Unlock()
	if s.confs.proof == nil {
		s.confs.proof = map[string]time.Time{}
	}
	s.conf()
	s.confs.proof[who.Session], s.confs.asked = time.Now(), time.Now().UTC().Truncate(time.Second)
	if err := s.keepConf(); err != nil {
		log.Print(err)
	}
}

// ConfTick is called now and then.
func (s *Server) ConfTick(now time.Time) {
	if err := s.CopyConfig(now, false); err != nil {
		log.Printf("the config wasn't copied: %v", err)
	}
	if exists(filepath.Join(s.Config, undoFile)) && s.undo() == nil { // the 30 days are over
		if err := errors.Join(os.Remove(filepath.Join(s.Config, undoFile)), os.RemoveAll(filepath.Join(s.Config, undoNote)), s.Persist()); err != nil {
			log.Print(err)
		}
	}
}

func confRoutes() []Route {
	admin := Right{Group: "settings", Change: true, Person: true, Admin: true}
	r := func(method, path, about string, right Right, in, out any, do func(*Server, http.ResponseWriter, *http.Request, access.Who) (any, error)) Route {
		return Route{rest.Route{Method: method, Path: path, Says: about, In: in, Out: out}, right, do}
	}
	return []Route{
		r("GET", "/system/config", "Copies of the settings, what can be taken back, and what would go away with a reset.", admin, nil, ConfigView{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			return s.configView(q)
		}),
		r("PUT", "/system/config/copies", "Where the server copies its settings by itself, at most once a day. What isn't given stays as it was.", admin, Copies{}, ConfigView{}, (*Server).setCopies),
		r("POST", "/system/config/undo", "Puts the settings from before the last restore or reset in place again, and restarts the server.", admin, BackupWish{}, Accepted{}, (*Server).takeBack),
		r("POST", "/system/config/reset", "Resets a part of the settings or all of them, or erases everything. It begins after a minute, and then the server restarts. The files of shares stay.", admin, Reset{}, Ending{}, (*Server).reset),
		r("POST", "/system/config/stop", "Stops a reset within its first minute.", admin, nil, Accepted{}, (*Server).stopReset),
		r("GET", "/system/ending", "A reset that begins in a moment, or nothing.", Right{Group: "system"}, nil, Ending{}, func(s *Server, _ http.ResponseWriter, _ *http.Request, _ access.Who) (any, error) {
			s.confs.mu.Lock()
			defer s.confs.mu.Unlock()
			if s.confs.ending == nil {
				return Ending{}, nil
			}
			return s.confs.ending, nil
		}),
	}
}
