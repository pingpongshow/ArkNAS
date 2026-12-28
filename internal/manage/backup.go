package manage

import (
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/chacha20poly1305"

	"arrayinspect/internal/access"
	"arrayinspect/internal/docker"
	"arrayinspect/internal/rest"
	"arrayinspect/internal/script"
	"arrayinspect/internal/settings"
	"arrayinspect/internal/sshd"
	"arrayinspect/internal/users"
	"arrayinspect/internal/vm"
)

// A backup is one line that says what it is, one line of JSON, and then the settings,
// compressed and, if the owner gave a passphrase, encrypted.
const first = "ArkNAS backup 1\n"

// About is the beginning of a backup. It can be read without the passphrase.
type About struct {
	Server  string    `json:"server"`
	Version string    `json:"version"`
	Made    time.Time `json:"made"`
	Salt    []byte    `json:"salt,omitempty"` // only of an encrypted one
	// Nonce is given if several were encrypted with the same key.
	Nonce []byte `json:"nonce,omitempty"`
}

// BackupWish asks for a backup.
type BackupWish struct {
	Password   string `json:"password"`             // one's own, because a backup holds everybody's
	Passphrase string `json:"passphrase,omitempty"` // to encrypt it with
}

// Restoring takes settings from a backup.
type Restoring struct {
	Password   string `json:"password"`
	Passphrase string `json:"passphrase,omitempty"`
	Backup     []byte `json:"backup,omitempty"`
	// Copy is the name of one that the server made by itself, in place of Backup.
	Copy string `json:"copy,omitempty"`
	// Parts are taken alone. Without any, it's everything.
	Parts []string `json:"parts,omitempty"`
	Take  bool     `json:"take"` // otherwise it only says what would happen
}

// Restored says what a backup is, and what happens with it.
type Restored struct {
	Server  string    `json:"server"`
	Version string    `json:"version"`
	Made    time.Time `json:"made"`
	Steps   []string  `json:"steps"`
	// Changes says how it differs from the present settings.
	Changes []string `json:"changes"`
	// Holds is what in it gives others power over this server.
	Holds []string `json:"holds"`
}

// WithoutHeader names machines whose firmware files couldn't be put into a backup.
const WithoutHeader = "X-Without"

// These describe which disks are where. They only fit to the present disks.
var layout = []string{"array", "pools.toml", "pools-past.json"}

// Restoredfile has the date of the backup whose layout is in use, until storage was started with it.
const Restoredfile = "restored"

// not are files that make no sense on another day.
var not = []string{"array/reports", "array/earlier", "restore.tar", "restore.json", Restoredfile}

func seal(passphrase string, a About, data []byte) ([]byte, error) {
	var key []byte
	if passphrase != "" {
		a.Salt = make([]byte, 16) // the key is used once, because this is new each time
		rand.Read(a.Salt)
		key = stretch(passphrase, a.Salt)
	}
	return sealWith(key, a, data)
}

// sealWith is the same with a key that fits to a.Salt, or without any.
func sealWith(key []byte, a About, data []byte) ([]byte, error) {
	var z bytes.Buffer
	w := gzip.NewWriter(&z)
	w.Write(data)
	if err := w.Close(); err != nil {
		return nil, err
	}
	h, err := json.Marshal(a)
	if err != nil {
		return nil, err
	}
	head := append([]byte(first), append(h, '\n')...)
	if key == nil {
		return append(head, z.Bytes()...), nil
	}
	c, err := chacha20poly1305.NewX(key)
	if err != nil {
		return nil, err
	}
	nonce, err := a.nonce()
	if err != nil {
		return nil, err
	}
	return append(head, c.Seal(nil, nonce, z.Bytes(), head)...), nil
}

func (a About) nonce() ([]byte, error) {
	switch len(a.Nonce) {
	case 0:
		return make([]byte, chacha20poly1305.NonceSizeX), nil
	case chacha20poly1305.NonceSizeX:
		return a.Nonce, nil
	}
	return nil, rest.Invalid("the backup is damaged")
}

func stretch(passphrase string, salt []byte) []byte {
	return argon2.IDKey([]byte(passphrase), salt, 3, 64<<10, 2, chacha20poly1305.KeySize)
}

func unseal(passphrase string, b []byte) (a About, data []byte, err error) {
	after, ok := bytes.CutPrefix(b, []byte(first))
	h, body, cut := bytes.Cut(after, []byte("\n"))
	if !ok || !cut || json.Unmarshal(h, &a) != nil {
		return a, nil, rest.Invalid("this isn't a backup of ArkNAS settings")
	}
	if len(a.Salt) > 0 {
		if passphrase == "" {
			return a, nil, rest.Fail(http.StatusUnprocessableEntity, "passphrase", "this backup is encrypted, so its passphrase is needed")
		}
		c, err := chacha20poly1305.NewX(stretch(passphrase, a.Salt))
		if err != nil {
			return a, nil, err
		}
		nonce, err := a.nonce()
		if err != nil {
			return a, nil, err
		}
		if body, err = c.Open(nil, nonce, body, b[:len(b)-len(body)]); err != nil {
			return a, nil, rest.Fail(http.StatusUnprocessableEntity, "passphrase", "the passphrase is wrong, or the backup is damaged")
		}
	}
	r, err := gzip.NewReader(bytes.NewReader(body))
	if err == nil {
		data, err = io.ReadAll(io.LimitReader(r, settings.Size))
	}
	if err != nil {
		return a, nil, rest.Invalid("the backup is damaged")
	}
	return a, data, nil
}

// newer compares versions such as 0.1.10 and 0.2.0.
func newer(a, b string) bool {
	x, y := strings.Split(a, "."), strings.Split(b, ".")
	for i := range max(len(x), len(y)) {
		n := func(v []string) int {
			if i >= len(v) {
				return 0
			}
			d, _ := strconv.Atoi(strings.TrimFunc(v[i], func(r rune) bool { return r < '0' || r > '9' }))
			return d
		}
		if n(x) != n(y) {
			return n(x) > n(y)
		}
	}
	return false
}

// pick makes a copy of the settings without what doesn't belong into a backup.
func pick(dir string, more map[string][]byte) ([]byte, error) {
	b, err := settings.Pack(dir)
	if err != nil {
		return nil, err
	}
	tmp, err := os.MkdirTemp("", "backup-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	if err := settings.Unpack(b, tmp); err != nil {
		return nil, err
	}
	for _, n := range not {
		if err := os.RemoveAll(filepath.Join(tmp, n)); err != nil {
			return nil, err
		}
	}
	for n, b := range more {
		f := filepath.Join(tmp, n)
		if err := errors.Join(os.MkdirAll(filepath.Dir(f), 0o700), os.WriteFile(f, b, 0o600)); err != nil {
			return nil, err
		}
	}
	return settings.Pack(tmp)
}

func chip(name string) string { return filepath.Join("vms", vm.Chips, name) }

func tooBig(b []byte) bool { return len(b) > settings.Size*3/4 }

func (s *Server) backup(w http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
	var x BackupWish
	if err := rest.Read(q, &x); err != nil {
		return nil, err
	}
	if err := s.Keeper.Again(who, x.Password, client(q)); err != nil {
		return nil, err
	}
	name, b, without, err := s.Packed(x.Passphrase)
	if err != nil {
		return nil, err
	}
	if len(without) > 0 {
		w.Header().Set(WithoutHeader, url.PathEscape(strings.Join(without, ", ")))
	}
	s.confTook(who)
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, name))
	w.Write(b)
	return nil, nil
}

func (s *Server) restore(_ http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
	var x Restoring
	if err := rest.Read(q, &x); err != nil {
		return nil, err
	}
	if err := s.trying("Restoring a backup"); err != nil {
		return nil, err
	}
	if err := s.Keeper.Again(who, x.Password, client(q)); err != nil {
		return nil, err
	}
	for _, k := range x.Parts {
		if !slices.ContainsFunc(confParts, func(p Part) bool { return p.Key == k }) {
			return nil, rest.Invalid("%q isn't a part of the settings", k)
		}
	}
	if x.Copy != "" {
		b, err := s.fetched(x.Copy)
		if err != nil {
			return nil, err
		}
		x.Backup = b
	}
	a, data, err := unseal(x.Passphrase, x.Backup)
	if err != nil {
		return nil, err
	}
	if newer(a.Version, s.Version) {
		return nil, rest.Fail(http.StatusConflict, "refused", "the backup was made with version %s, which is newer than this one (%s). Update the server first", a.Version, s.Version)
	}
	tmp, err := os.MkdirTemp("", "restore-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	if err := settings.Unpack(data, tmp); err != nil {
		return nil, rest.Invalid("the backup can't be used: %v", err)
	}
	if _, err := settings.Open(tmp, ""); err != nil { // in the format of this version, also for taking parts
		return nil, rest.Invalid("the backup can't be used: %v", err)
	}
	for _, n := range []string{"users.toml", "machine-id"} {
		if _, err := os.Stat(filepath.Join(tmp, n)); err != nil {
			return nil, rest.Invalid("the backup isn't complete: %s is missing", n)
		}
	}
	out := Restored{Server: a.Server, Version: a.Version, Made: a.Made, Steps: []string{"Take the shares, users, passwords, keys for programs, network name and all other settings from the backup. Changes since then are lost"}}
	if out.Holds, err = power(tmp); err != nil {
		return nil, err
	}
	out.Changes = s.differences(tmp)
	out.Steps = append(out.Steps, "Keep the present settings for 30 days. Until then, this can be taken back on the page Config")
	if len(x.Parts) > 0 {
		names := []string{}
		for _, p := range confParts {
			if slices.Contains(x.Parts, p.Key) {
				names = append(names, p.Name)
			}
		}
		out.Steps = []string{"Take only these from the backup: " + strings.Join(names, "; "), out.Steps[1], "Leave everything else as it is now", "Restart the server"}
		if slices.Contains(x.Parts, "users") {
			out.Steps[3] += ". Then everybody has to sign in again, with the passwords of the backup"
		}
		if !x.Take {
			return out, nil
		}
		mix, err := s.mixed(tmp, x.Parts)
		if err != nil {
			return nil, err
		}
		defer os.RemoveAll(mix)
		return out, s.replace(mix, "Restoring a part of a backup", stays, true)
	}
	has := func(dir string) bool {
		return exists(filepath.Join(dir, "array", "array.dat")) || exists(filepath.Join(dir, "pools.toml"))
	}
	var keep []string
	switch {
	case has(s.Config):
		keep = slices.Clone(layout)
		out.Steps = append(out.Steps, "Keep the array and the pools as they are now")
	case has(tmp):
		for _, n := range not {
			os.RemoveAll(filepath.Join(tmp, n))
		}
		if err := os.WriteFile(filepath.Join(tmp, Restoredfile), []byte(a.Made.Format(time.RFC3339)+"\n"), 0o600); err != nil {
			return nil, err
		}
		out.Steps = append(out.Steps, "Take the layout of the array and the pools from the backup. They aren't started until you do that, because a disk may have been replaced since then")
	}
	out.Steps = append(out.Steps, "Restart the server. Then everybody has to sign in again, with the passwords of the backup")
	if !x.Take {
		return out, nil
	}
	if err := s.replace(tmp, "Restoring a backup", keep, true); err != nil {
		return nil, err
	}
	return out, nil
}

// power lists what the owner should know about a backup that may come from somebody else.
// One with which nobody could sign in is refused.
func power(dir string) ([]string, error) {
	m := &users.Manager{Dir: dir}
	if err := m.Load(); err != nil {
		return nil, rest.Invalid("the users in this backup can't be read: %v", err)
	}
	out, admins := []string{}, []string{}
	for _, u := range m.List() {
		if u.Role == users.Admin && u.Password {
			admins = append(admins, u.Name)
		}
	}
	if len(admins) == 0 {
		return nil, rest.Invalid("nobody could sign in with this backup, because it has no administrator with a password")
	}
	out = append(out, "These may do everything on the server: "+strings.Join(admins, ", "))
	var keys struct {
		Tokens []struct {
			Name string `toml:"name"`
		} `toml:"token"`
	}
	if b, err := os.ReadFile(filepath.Join(dir, "access.toml")); err == nil {
		if err := toml.Unmarshal(b, &keys); err != nil {
			return nil, rest.Invalid("the keys for programs in this backup can't be read: %v", err)
		}
		if n := len(keys.Tokens); n > 0 {
			l := []string{}
			for _, t := range keys.Tokens {
				l = append(l, t.Name)
			}
			out = append(out, fmt.Sprintf("Programs with these %d keys get in without a password: %s", n, strings.Join(l, ", ")))
		}
	}
	if b, err := os.ReadFile(filepath.Join(dir, "ssh", "authorized_keys")); err == nil {
		l := []string{}
		for _, k := range strings.Split(string(b), "\n") {
			if f := strings.Fields(k); len(f) > 1 && !strings.HasPrefix(k, "#") {
				l = append(l, f[len(f)-1][max(0, len(f[len(f)-1])-40):])
			}
		}
		if len(l) > 0 {
			out = append(out, "Whoever has one of these SSH keys may do everything on the server: "+strings.Join(l, ", "))
		}
	}
	if door := (&sshd.Manager{File: filepath.Join(dir, "ssh.toml"), Dir: filepath.Join(dir, "ssh")}); door.Load() == nil && door.Port() > 0 && door.Password() {
		out = append(out, "Whoever knows the password for SSH in it may do everything on the server")
	}
	if b, err := os.ReadFile(filepath.Join(dir, "smb-extra.conf")); err == nil && strings.TrimSpace(string(b)) != "" {
		out = append(out, "It has extra settings for Windows shares, which can start programs")
	}
	run := filepath.Join(dir, "-") // nothing is there
	boxes := &docker.Manager{Dir: filepath.Join(dir, "docker"), Run: run}
	boxes.Load()
	for _, n := range boxes.Names() {
		if a, ok := boxes.App(n); ok {
			for _, r := range a.Risks() {
				out = append(out, "Container "+n+": "+strings.ToLower(r[:1])+r[1:])
			}
		}
	}
	if n := boxes.Stacks(); len(n) > 0 {
		out = append(out, "Compose groups, whose files you can look at afterwards: "+strings.Join(n, ", "))
	}
	own := &script.Manager{Dir: filepath.Join(dir, "scripts"), Run: run}
	own.Load()
	for _, x := range own.List() {
		when := "runs when an administrator starts it"
		if x.When != "hand" && !x.Off {
			when = "runs by itself"
		}
		out = append(out, "Script "+x.Name+", which can do everything on the server: it "+when)
	}
	fs, _ := filepath.Glob(filepath.Join(dir, "vms", "machines", "*.xml"))
	for _, f := range fs {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		x, _ := vm.Read(string(b))
		for _, r := range vm.Risks(string(b)) {
			out = append(out, "Machine "+x.Name+": "+strings.ToLower(r[:1])+r[1:])
		}
	}
	return out, nil
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }
