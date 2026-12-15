package backup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

// CloudKind is a kind of cloud, and what it needs to know.
type CloudKind struct {
	ID     string       `json:"id"`
	Name   string       `json:"name"`
	Help   string       `json:"help"`
	Fields []CloudField `json:"fields"`
	// What the first part of the path is there, such as "bucket".
	Path   string `json:"path"`
	SignIn bool   `json:"sign_in,omitempty"` // in the browser of the owner

	fixed map[string]string
}

// CloudField is one of them.
type CloudField struct {
	Name    string        `json:"name"`
	Label   string        `json:"label"`
	Kind    string        `json:"kind"` // "text", "secret" or "choice"
	Help    string        `json:"help,omitempty"`
	Example string        `json:"example,omitempty"`
	Of      []CloudChoice `json:"choices,omitempty"`
	Needed  bool          `json:"needed,omitempty"`
	More    bool          `json:"more,omitempty"` // most people don't need it

	hidden bool // rclone wants it obscured
	ours   bool // isn't given to rclone as it is
}

// CloudChoice is a value that can be chosen.
type CloudChoice struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

var ownID = []CloudField{
	{Name: "client_id", Label: "Own client ID", Kind: "text", More: true, Help: "Without one, the general one of rclone is used. It's shared by many people and can be slow"},
	{Name: "client_secret", Label: "Own client secret", Kind: "secret", More: true},
}

var cloudKinds = []CloudKind{
	{ID: "s3", Name: "S3 and what speaks like it", Path: "bucket", Help: "Many companies offer this, and you can run it on a server of your own.", fixed: map[string]string{"no_check_bucket": "true"}, Fields: []CloudField{
		{Name: "provider", Label: "Company", Kind: "choice", Needed: true, Of: []CloudChoice{{"Other", "Another one"}, {"AWS", "Amazon"}, {"Cloudflare", "Cloudflare"}, {"DigitalOcean", "DigitalOcean"}, {"Minio", "MinIO"}, {"Scaleway", "Scaleway"}, {"Wasabi", "Wasabi"}}},
		{Name: "endpoint", Label: "Address", Kind: "text", Help: "The company shows it, as “endpoint”. Amazon needs none", Example: "https://s3.example.com"},
		{Name: "region", Label: "Region", Kind: "text", Help: "Such as eu-central-1. Some companies need none"},
		{Name: "access_key_id", Label: "Access key", Kind: "text", Needed: true},
		{Name: "secret_access_key", Label: "Secret key", Kind: "secret", Needed: true}}},
	{ID: "b2", Name: "Backblaze B2", Path: "bucket", Help: "Make an application key for one bucket that may read, write and delete. In the bucket, choose to keep only the last version of each file.", fixed: map[string]string{"hard_delete": "true"}, Fields: []CloudField{
		{Name: "account", Label: "keyID", Kind: "text", Needed: true},
		{Name: "key", Label: "applicationKey", Kind: "secret", Needed: true}}},
	{ID: "webdav", Name: "WebDAV", Path: "folder", Help: "Nextcloud, ownCloud and many storage boxes know it.", Fields: []CloudField{
		{Name: "url", Label: "Address", Kind: "text", Needed: true, Example: "https://cloud.example.com/remote.php/dav/files/name"},
		{Name: "vendor", Label: "Program", Kind: "choice", Needed: true, Of: []CloudChoice{{"other", "Another one"}, {"nextcloud", "Nextcloud"}, {"owncloud", "ownCloud"}}},
		{Name: "user", Label: "User name", Kind: "text", Needed: true},
		{Name: "pass", Label: "Password", Kind: "secret", Needed: true, hidden: true, Help: "With Nextcloud, make an app password in its settings under Security"}}},
	{ID: "sftp", Name: "SFTP", Path: "folder", Help: "For storage that is reached with SSH, but can't run rsync. For another server of your own, choose “Another server”: that is faster.", fixed: map[string]string{"shell_type": "none", "md5sum_command": "none", "sha1sum_command": "none", "set_modtime": "false"}, Fields: []CloudField{
		{Name: "host", Label: "Address", Kind: "text", Needed: true, ours: true},
		{Name: "port", Label: "Port", Kind: "text", ours: true, Example: "22"},
		{Name: "user", Label: "User name", Kind: "text", Needed: true},
		{Name: "pass", Label: "Password", Kind: "secret", hidden: true, Help: "Or leave it empty, and add the key of this server there"},
		{Name: "known", Label: "Its key", Kind: "text", ours: true, Help: "Confirm that this is the right server"}}},
	{ID: "drive", Name: "Google Drive", Path: "folder", SignIn: true, Help: "ArkNAS sees only the files that it made itself.", fixed: map[string]string{"scope": "drive.file", "use_trash": "false"}, Fields: ownID},
	{ID: "onedrive", Name: "OneDrive", Path: "folder", SignIn: true, Fields: ownID},
	{ID: "dropbox", Name: "Dropbox", Path: "folder", SignIn: true, Fields: ownID},
}

// CloudKinds are those that can be set up on the page.
func CloudKinds() []CloudKind { return cloudKinds }

func cloudKind(id string) *CloudKind {
	if i := slices.IndexFunc(cloudKinds, func(k CloudKind) bool { return k.ID == id }); i >= 0 {
		return &cloudKinds[i]
	}
	return nil
}

func (k *CloudKind) check(v map[string]string) error {
	for _, f := range k.Fields {
		x := v[f.Name]
		if strings.ContainsFunc(x, func(r rune) bool { return r < ' ' || r == 127 }) || len(x) > 4000 {
			return fmt.Errorf("“%s” has a character that can't be in it", f.Label)
		}
		if f.Needed && x == "" {
			return fmt.Errorf("“%s” is missing", f.Label)
		}
		if f.Kind == "choice" && !slices.ContainsFunc(f.Of, func(c CloudChoice) bool { return c.Value == x }) {
			return fmt.Errorf("choose one of the list under “%s”", f.Label)
		}
		if f.Name == "endpoint" && x == "" && v["provider"] != "AWS" {
			return fmt.Errorf("“%s” is missing", f.Label)
		}
		if f.Name == "url" || f.Name == "endpoint" && strings.Contains(x, "://") {
			if u, err := url.Parse(x); err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" || u.User != nil {
				return errors.New("the address has to begin with https://, or with http:// at home, and has no name or password in it")
			}
		}
	}
	if k.ID == "sftp" {
		if p, err := strconv.Atoi(v["port"]); v["port"] != "" && (err != nil || p < 1 || p > 65535) || !validHost.MatchString(v["host"]) {
			return errors.New("SFTP needs an address, and a port such as 22")
		}
		if v["known"] == "" {
			return errUnknownServer
		}
	}
	if k.SignIn && v["token"] == "" {
		return errors.New("sign in to " + k.Name + " first")
	}
	return nil
}

var errUnknownServer = errors.New("the key of the other server isn't confirmed yet. Do that on the page Destinations")

// --- What is saved ---

const accessFile = "access" // among the secrets of a destination

func (m *Manager) access(place string) map[string]string {
	v := map[string]string{}
	json.Unmarshal([]byte(m.secret(place, accessFile)), &v)
	return v
}

// CloudAccess is what is known about the access to a cloud. Secrets are never part of it.
type CloudAccess struct {
	Values   map[string]string `json:"values"`
	Has      []string          `json:"has"` // secrets that are there
	SignedIn bool              `json:"signed_in,omitempty"`
	Key      bool              `json:"key,omitempty"` // the key of the encryption is there
}

// CloudAccess says how a cloud is reached.
func (m *Manager) CloudAccess(place string) (*CloudAccess, error) {
	s := m.Settings()
	p := s.place(place)
	if p == nil || p.Kind != "cloud" {
		return nil, errors.New("this destination isn't there any more")
	}
	out := &CloudAccess{Values: map[string]string{}, Has: []string{}, Key: m.secret(place, "key") != ""}
	v := m.access(place)
	if k := cloudKind(p.Cloud); k != nil {
		for _, f := range k.Fields {
			if f.Kind == "secret" {
				if v[f.Name] != "" {
					out.Has = append(out.Has, f.Name)
				}
			} else {
				out.Values[f.Name] = v[f.Name]
			}
		}
	}
	out.SignedIn = v["token"] != ""
	return out, nil
}

// merge puts new values over those that are saved. One that isn't given stays. "sign_in" is the
// number of a sign-in that is complete.
func (m *Manager) merge(p *Place, values map[string]string) (map[string]string, error) {
	k := cloudKind(p.Cloud)
	if k == nil {
		return nil, errors.New("this kind of cloud isn't known")
	}
	v := map[string]string{}
	if p.ID != "" {
		v = m.access(p.ID)
	}
	was := map[string]string{}
	for n, x := range v {
		was[n] = x
	}
	for n, x := range values {
		switch {
		case n == "key": // of the encryption
		case n == "sign_in":
			got, err := signs.take(x, p.Cloud)
			if err != nil {
				return nil, err
			}
			for a, b := range got {
				v[a] = b
			}
		case slices.ContainsFunc(k.Fields, func(f CloudField) bool { return f.Name == n }):
			v[n] = strings.TrimSpace(x)
		default:
			return nil, fmt.Errorf("%s has no value “%s”", k.Name, n)
		}
	}
	// A password that is saved goes only to where it was meant for.
	for _, n := range []string{"endpoint", "url", "host", "port"} {
		if was[n] != "" && v[n] != was[n] {
			for _, f := range k.Fields {
				if f.Kind == "secret" && was[f.Name] != "" && values[f.Name] == "" {
					return nil, fmt.Errorf("the address is another one, so type “%s” again", f.Label)
				}
			}
			if values["known"] == "" && n != "endpoint" && n != "url" {
				delete(v, "known")
			}
		}
	}
	return v, nil
}

// PutCloudAccess saves how a cloud is reached. If it's encrypted, its key is made too, or "key"
// is the one of a backup that is there already.
func (m *Manager) PutCloudAccess(place string, values map[string]string) error {
	s := m.Settings()
	p := s.place(place)
	if p == nil || p.Kind != "cloud" {
		return errors.New("this destination isn't there any more")
	}
	v, err := m.merge(p, values)
	if err != nil {
		return err
	}
	if err := cloudKind(p.Cloud).check(v); err != nil && !errors.Is(err, errUnknownServer) {
		return err
	}
	if has, key := m.secret(place, "key"), strings.TrimSpace(values["key"]); p.Encrypt && has == "" {
		if key == "" {
			key = newKey()
		}
		if len(key) < 20 || strings.ContainsAny(key, "\r\n\x00") {
			return errors.New("this isn't the key of a backup. It has eight groups of four characters")
		}
		if err := m.setSecret(place, "key", key); err != nil {
			return err
		}
	} else if key != "" && key != has {
		return errors.New("this destination has another key already. Make a new destination for a backup with this one")
	}
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err := m.setSecret(place, accessFile, string(b)); err != nil {
		return err
	}
	signs.drop(values["sign_in"])
	return nil
}

// --- Trying it ---

// CloudTry is a cloud that may not be saved yet. With the number of one that is, its saved
// secrets are used.
type CloudTry struct {
	Place  Place             `json:"place"`
	Values map[string]string `json:"values"`
}

// CloudSeen is what came of it.
type CloudSeen struct {
	OK      bool     `json:"ok"`                // files can be written, read and deleted there
	Why     string   `json:"why,omitempty"`     // or what is wrong
	Missing bool     `json:"missing,omitempty"` // the bucket or folder isn't there. It can be made
	Folders []string `json:"folders"`           // what is in it
	Free    int64    `json:"free_bytes,omitempty"`
	Size    int64    `json:"size_bytes,omitempty"`
	// With SFTP: the key of the other server, which has to be confirmed first.
	Known       string `json:"known,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
	OurKey      string `json:"our_key,omitempty"`
}

func (m *Manager) try(ctx context.Context, t CloudTry) (*rclone, Place, map[string]string, error) {
	p := t.Place
	if p.ID != "" {
		s := m.Settings()
		was := s.place(p.ID)
		if was == nil || was.Kind != "cloud" || was.Cloud != p.Cloud {
			return nil, p, nil, errors.New("this destination isn't there any more")
		}
	}
	p.Name, p.Kind = "test", "cloud"
	if err := p.valid(); err != nil {
		return nil, p, nil, err
	}
	v, err := m.merge(&p, t.Values)
	if err != nil {
		return nil, p, nil, err
	}
	r, err := m.reach(ctx, p, v, (&work{m: m, place: p, rules: m.Settings().Rules}).meterer())
	return r, p, v, err
}

// TestCloud looks whether a cloud can be used. If it can, a small file is written and deleted.
func (m *Manager) TestCloud(ctx context.Context, t CloudTry) (*CloudSeen, error) {
	ctx, stop := context.WithTimeout(ctx, 2*time.Minute)
	defer stop()
	out := &CloudSeen{Folders: []string{}}
	if t.Place.Cloud == "sftp" {
		// First it has to be known who answers.
		v, err := m.merge(&t.Place, t.Values)
		if err != nil {
			return nil, err
		}
		port, _ := strconv.Atoi(v["port"])
		if !validHost.MatchString(v["host"]) || !validUser.MatchString(v["user"]) {
			return nil, errors.New("SFTP needs an address and a name")
		}
		if out.OurKey, err = m.SSHKey(); err != nil {
			return nil, err
		}
		c, known, err := m.dial(ctx, &Place{Host: v["host"], Port: port, User: v["user"], Known: v["known"]}, "", nil)
		if c != nil {
			c.Close()
		}
		if known == "" || v["known"] != "" && known != v["known"] {
			out.Why = err.Error()
			return out, nil
		}
		if k, _, _, _, err := ssh.ParseAuthorizedKey([]byte(known)); err == nil {
			out.Known, out.Fingerprint = known, ssh.FingerprintSHA256(k)
		}
		if v["known"] == "" {
			out.Why = "compare its key, and confirm it"
			return out, nil
		}
	}
	r, p, _, err := m.try(ctx, t)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	l, err := r.folders(ctx, p)
	if errors.Is(err, errCloudNone) {
		out.Missing, out.Why = true, "“"+p.Path+"” isn't there yet"
		return out, nil
	} else if err != nil {
		out.Why = err.Error()
		return out, nil
	}
	out.Folders = l
	if p.Path == "" && cloudKind(p.Cloud).Path == "bucket" {
		out.Why = "choose a bucket"
		return out, nil
	}
	name := ".arknas-try-" + word()[:12]
	at := strings.TrimSuffix(r.base, "/") + "/" + name
	if p.Path == "" {
		at = r.base + name
	}
	f := filepath.Join(r.dir, "try")
	err = errors.Join(os.WriteFile(f, []byte(name), 0o600), r.do(ctx, nil, nil, "copyto", f, at))
	if err == nil {
		var b []byte
		if b, err = r.text(ctx, at); err == nil && string(b) != name {
			err = errors.New("a file that was written there came back different")
		}
		err = errors.Join(err, r.do(ctx, nil, nil, "deletefile", at))
	}
	if err != nil {
		out.Why = err.Error()
		return out, nil
	}
	out.OK = true
	out.Free, out.Size = r.room(ctx)
	return out, nil
}

// room asks how much is free. Not all clouds know.
func (r *rclone) room(ctx context.Context) (free, size int64) {
	var b strings.Builder
	if r.do(ctx, nil, func(l string) { b.WriteString(l) }, "about", r.base, "--json") != nil {
		return 0, 0
	}
	var x struct{ Free, Total int64 }
	json.Unmarshal([]byte(b.String()), &x)
	return x.Free, x.Total
}

// folders lists them. A bucket in which nothing is isn't a missing one.
func (r *rclone) folders(ctx context.Context, p Place) ([]string, error) {
	out := []string{}
	err := r.do(ctx, nil, func(l string) {
		if len(out) < 2000 {
			out = append(out, strings.TrimSuffix(l, "/"))
		}
	}, "lsf", r.base, "--dirs-only")
	if errors.Is(err, errCloudNone) && p.Path != "" && cloudKind(p.Cloud).Path == "bucket" {
		if b, more, _ := strings.Cut(p.Path, "/"); more != "" { // folders there are only names of files
			return out, r.do(ctx, nil, nil, "lsf", "far:"+b, "--dirs-only")
		}
	}
	slices.Sort(out)
	return out, err
}

// CloudFolders lists the buckets, or the folders in the path of the destination.
func (m *Manager) CloudFolders(ctx context.Context, t CloudTry) ([]string, error) {
	ctx, stop := context.WithTimeout(ctx, time.Minute)
	defer stop()
	r, p, _, err := m.try(ctx, t)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return r.folders(ctx, p)
}

// MakeCloudFolder makes the bucket or folder that the destination names.
func (m *Manager) MakeCloudFolder(ctx context.Context, t CloudTry) error {
	ctx, stop := context.WithTimeout(ctx, time.Minute)
	defer stop()
	if strings.Trim(t.Place.Path, "/ ") == "" {
		return errors.New("type a name first")
	}
	r, p, _, err := m.try(ctx, t)
	if err != nil {
		return err
	}
	defer r.Close()
	if p.Cloud == "s3" {
		r.env = append(r.env, "RCLONE_CONFIG_FAR_NO_CHECK_BUCKET=false")
	}
	return r.do(ctx, nil, nil, "mkdir", r.base)
}

// --- Signing in to a cloud in the browser ---

// rclone waits on a port of this server for the answer of the cloud. The browser of the owner is
// on another computer, so the page there can't be opened. But its address has what is needed,
// and the owner copies it.

const signAt = "127.0.0.1:53682" // the clouds know only this address

type signing struct {
	cloud string
	stop  func()
	over  chan error
	done  bool
	got   map[string]string
}

type signingIn struct {
	mu sync.Mutex
	of map[string]*signing
}

var signs = &signingIn{of: map[string]*signing{}}

func (s *signingIn) take(id, cloud string) (map[string]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	x := s.of[id]
	if x == nil || !x.done || x.cloud != cloud {
		return nil, errors.New("this sign-in isn't complete, or too old. Begin again")
	}
	return x.got, nil
}

func (s *signingIn) drop(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if x := s.of[id]; x != nil {
		x.stop()
		delete(s.of, id)
	}
}

// CloudSignIn is a sign-in that was begun.
type CloudSignIn struct {
	ID  string `json:"id"`
	URL string `json:"url"` // to be opened by the owner
}

var signLink = regexp.MustCompile(`http://127\.0\.0\.1:53682/auth\?state=\S+`)

// SignInCloud begins to sign in. Only one can be going on.
func (m *Manager) SignInCloud(ctx context.Context, t CloudTry) (*CloudSignIn, error) {
	k := cloudKind(t.Place.Cloud)
	if k == nil || !k.SignIn {
		return nil, errors.New("nobody signs in to this kind of cloud")
	}
	v, err := m.merge(&t.Place, t.Values)
	if err != nil {
		return nil, err
	}
	signs.mu.Lock()
	for id, x := range signs.of {
		if !x.done {
			x.stop()
			delete(signs.of, id)
		}
	}
	signs.mu.Unlock()
	long, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Minute)
	v["token"] = "{}"
	r, err := m.reach(long, Place{Cloud: t.Place.Cloud}, v, &meterer{})
	if err != nil {
		cancel()
		return nil, err
	}
	conf := filepath.Join(r.dir, "rclone.conf")
	if err := os.WriteFile(conf, []byte("[far]\ntype = "+t.Place.Cloud+"\n"), 0o600); err != nil {
		cancel()
		r.Close()
		return nil, err
	}
	for _, e := range cloudTestEnv {
		r.env = append(r.env, e)
	}
	x := &signing{cloud: t.Place.Cloud, stop: cancel, over: make(chan error, 1)}
	link := make(chan string, 1)
	see := func(l string) {
		if u := signLink.FindString(l); u != "" {
			select {
			case link <- u:
			default:
			}
		}
	}
	go func() {
		var words []string
		err := program(long, append(slices.Clone(r.env), "RCLONE_AUTO_CONFIRM=true"), nil, see, func(l string) { see(l); words = append(words, l) }, "rclone", "config", "reconnect", "far:", "--log-level=NOTICE")
		if err == nil {
			x.got, err = readFar(conf)
		} else if err = r.fault(code(err), slices.DeleteFunc(words, func(l string) bool {
			return !strings.Contains(l, "Fatal") && !strings.Contains(l, "Error") && !strings.Contains(l, "Failed")
		})); long.Err() != nil {
			err = errors.New("nobody signed in, so this was ended")
		}
		r.Close()
		x.over <- err
		time.AfterFunc(time.Hour, func() { // then it isn't kept in memory either
			signs.mu.Lock()
			defer signs.mu.Unlock()
			cancel()
			for id, y := range signs.of {
				if y == x {
					delete(signs.of, id)
				}
			}
		})
	}()
	var at string
	select {
	case at = <-link:
	case err := <-x.over:
		cancel()
		return nil, errors.Join(errors.New("the sign-in can't begin"), err)
	case <-time.After(30 * time.Second):
		cancel()
		return nil, errors.New("the sign-in can't begin: rclone doesn't answer")
	}
	c := &http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	a, err := c.Get(at)
	if err != nil {
		cancel()
		return nil, errors.New("the sign-in can't begin: rclone doesn't answer")
	}
	a.Body.Close()
	to := a.Header.Get("Location")
	if !strings.HasPrefix(to, "https://") && cloudTestEnv == nil {
		cancel()
		return nil, errors.New("the sign-in can't begin: there is no address for it")
	}
	id := word()
	signs.mu.Lock()
	signs.of[id] = x
	signs.mu.Unlock()
	return &CloudSignIn{ID: id, URL: to}, nil
}

// SignedInCloud ends it. back is the address at which the browser of the owner arrived. Its
// page can't be opened there, which is as it should be.
func (m *Manager) SignedInCloud(ctx context.Context, id, back string) error {
	signs.mu.Lock()
	x, done := signs.of[id], false
	if x != nil {
		done = x.done
	}
	signs.mu.Unlock()
	if x == nil {
		return errors.New("this sign-in is too old. Begin again")
	}
	if done {
		return nil
	}
	u, err := url.Parse(strings.TrimSpace(back))
	if err != nil || u.Query().Get("state") == "" {
		return errors.New("this isn't the address. After you have agreed, the browser shows a page that can't be opened. Copy the whole address of that page, which begins with http://127.0.0.1:53682/ or http://localhost:53682/")
	}
	if why := u.Query().Get("error"); why != "" {
		return errors.New("the cloud didn't let us in: " + strings.ToValidUTF8(why[:min(len(why), 200)], ""))
	}
	q := url.Values{"state": {u.Query().Get("state")}, "code": {u.Query().Get("code")}}
	c := &http.Client{Timeout: time.Minute, Transport: &http.Transport{DisableKeepAlives: true}}
	a, err := c.Get("http://" + signAt + "/?" + q.Encode())
	if err != nil {
		signs.drop(id)
		return errors.New("this sign-in is too old. Begin again")
	}
	io.Copy(io.Discard, io.LimitReader(a.Body, 1<<20))
	a.Body.Close()
	if a.StatusCode/100 != 2 {
		return errors.New("this address isn't from this sign-in. Copy the one of the last page")
	}
	select {
	case err = <-x.over:
	case <-time.After(90 * time.Second):
		err = errors.New("the cloud doesn't answer")
	case <-ctx.Done():
		err = ctx.Err()
	}
	if err != nil {
		signs.drop(id)
		return fmt.Errorf("the sign-in didn't work: %w", err)
	}
	signs.mu.Lock()
	x.done = true
	signs.mu.Unlock()
	return nil
}

// cloudTestEnv leads the tests to a server of their own.
var cloudTestEnv []string

// readFar reads what rclone wrote about a cloud.
func readFar(file string) (map[string]string, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for l := range bytes.Lines(b) {
		k, v, ok := strings.Cut(string(l), "=")
		if k = strings.TrimSpace(k); ok && slices.Contains([]string{"token", "drive_id", "drive_type"}, k) {
			out[k] = strings.TrimSpace(v)
		}
	}
	if out["token"] == "" {
		return nil, errors.New("the cloud gave no access")
	}
	return out, nil
}

// renewed keeps what rclone got anew. Most clouds give the same right again, so this is rarely
// written onto the stick.
func (m *Manager) renewed(p Place, r *rclone, access map[string]string) error {
	if k := cloudKind(p.Cloud); k == nil || !k.SignIn {
		return nil
	}
	now, err := readFar(filepath.Join(r.dir, "rclone.conf"))
	if err != nil {
		return nil
	}
	right := func(t string) string {
		var x struct {
			R string `json:"refresh_token"`
		}
		json.Unmarshal([]byte(t), &x)
		return x.R
	}
	if n := right(now["token"]); n == "" || n == right(access["token"]) {
		return nil
	}
	v := m.access(p.ID)
	v["token"] = now["token"]
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return m.setSecret(p.ID, accessFile, string(b))
}

func joinCloud(base, dir string) string {
	if strings.HasSuffix(base, ":") {
		return base + dir
	}
	return base[:strings.Index(base, ":")+1] + path.Join(base[strings.Index(base, ":")+1:], dir)
}
