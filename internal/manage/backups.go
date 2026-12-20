package manage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"arrayinspect/internal/access"
	"arrayinspect/internal/api"
	"arrayinspect/internal/backup"
	"arrayinspect/internal/guest"
	"arrayinspect/internal/mnt"
	"arrayinspect/internal/notify"
	"arrayinspect/internal/rest"
)

// BackupView is everything about backups, and the shares that have none.
type BackupView struct {
	backup.View
	Without []string `json:"without"` // shares that no job takes along
	Shares  int      `json:"shares"`
}

// BackupPaths are folders to be measured.
type BackupPaths struct {
	Paths []string `json:"paths"`
}

// BackupYes answers a job that asks.
type BackupYes struct {
	Yes bool `json:"yes"`
}

// BackupSent corrects what was sent through the internet this month.
type BackupSent struct {
	Bytes int64 `json:"sent_bytes"`
}

// BackupFinds is the result of a search.
type BackupFinds struct {
	Files []backup.Found `json:"files"`
	More  bool           `json:"more,omitempty"`
}

// BackupErase prepares a drive.
type BackupErase struct {
	Serial  string `json:"serial"`
	Model   string `json:"model"` // as somebody typed it, to agree that everything on it is erased
	Label   string `json:"label"`
	Encrypt bool   `json:"encrypt,omitempty"`
}

// BackupKey is the key of a drive that was encrypted elsewhere.
type BackupKey struct {
	Serial string `json:"serial"`
	Key    string `json:"key"`
}

// BackupOwn proves who asks.
type BackupOwn struct {
	Own string `json:"own_password"`
}

// BackupKeys are the keys of a destination, by what they open.
type BackupKeys struct {
	Keys map[string]string `json:"keys"`
}

// BackupServer is a destination on another server that is tried out.
type BackupServer struct {
	Place    backup.Place `json:"place"`
	Password string       `json:"password,omitempty"` // of the other server. It's used once, to let this one in, and kept nowhere
}

// BackupSeed names the drive for the first copy.
type BackupSeed struct {
	Serial string `json:"serial"`
}

// BackupSSHKey is the public key with which this server signs in elsewhere.
type BackupSSHKey struct {
	Key string `json:"key"`
}

// BackupMade has the number of what was made or changed.
type BackupMade struct {
	ID string `json:"id"`
}

func (s *Server) shareNames() []string {
	var x api.Shares
	if s.api == nil || s.api.Do("GET", "/shares", nil, &x) != nil {
		return nil
	}
	out := []string{}
	for _, y := range x.Shares {
		out = append(out, y.Name)
	}
	slices.Sort(out)
	return out
}

// BackupValues are what a cloud needs to be reached.
type BackupValues struct {
	Values map[string]string `json:"values"`
}

// BackupAddress is that of a page in the owner's browser.
type BackupAddress struct {
	Address string `json:"address"`
}

// BackupUnlock opens an encrypted copy.
type BackupUnlock struct {
	Key string `json:"key"`
}

func backupRoutes() []Route {
	r := func(method, path, about string, right Right, in, out any, do func(*Server, http.ResponseWriter, *http.Request, access.Who) (any, error)) Route {
		return Route{rest.Route{Method: method, Path: path, Says: about, In: in, Out: out}, right, do}
	}
	// What is in backups is what is in all shares, so only administrators see it.
	read, change := Right{Group: "backup", Admin: true}, Right{Group: "backup", Change: true, Admin: true}
	person := Right{Group: "backup", Change: true, Admin: true, Person: true}
	view := func(s *Server) (any, error) {
		v := BackupView{View: s.Backups.View(), Without: []string{}}
		names := s.shareNames()
		v.Shares = len(names)
		var dirs []string
		for _, n := range names {
			dirs = append(dirs, "/mnt/user/"+n)
		}
		for n, c := range s.Backups.Covers(dirs) {
			if len(c.Jobs) == 0 {
				v.Without = append(v.Without, strings.TrimPrefix(n, "/mnt/user/"))
			}
		}
		slices.Sort(v.Without)
		return v, nil
	}
	then := func(s *Server, err error) (any, error) {
		if err != nil {
			return nil, refuse(err)
		}
		return view(s)
	}
	act := func(path, about string, do func(*backup.Manager, string) error) Route {
		return r("POST", "/backup/jobs/{id}/"+path, about, change, nil, BackupView{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			return then(s, do(s.Backups, q.PathValue("id")))
		})
	}
	cloud := func(path, about string, out any, do func(*Server, context.Context, backup.CloudTry) (any, error)) Route {
		return r("POST", "/backup/clouds/"+path, about, person, backup.CloudTry{}, out, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x backup.CloudTry
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			v, err := do(s, q.Context(), x)
			if err != nil {
				return nil, refuse(err)
			}
			return v, nil
		})
	}
	out := []Route{
		r("GET", "/backup", "Backups: what is copied, where to, by which plan, and how the last runs went.", read, nil, BackupView{}, func(s *Server, _ http.ResponseWriter, _ *http.Request, _ access.Who) (any, error) {
			return view(s)
		}),
		r("PUT", "/backup/sets", "Makes a set of what is backed up, or changes one that has a number.", change, backup.Set{}, BackupMade{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x backup.Set
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			id, err := s.Backups.PutSet(x)
			return BackupMade{id}, refuse(err)
		}),
		r("PUT", "/backup/places", "Makes a destination, or changes one that has a number.", change, backup.Place{}, BackupMade{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x backup.Place
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			id, err := s.Backups.PutPlace(x)
			return BackupMade{id}, refuse(err)
		}),
		r("PUT", "/backup/jobs", "Makes a job, or changes one that has a number. It needs a set and a destination.", change, backup.Job{}, BackupMade{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x backup.Job
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			id, err := s.Backups.PutJob(x)
			return BackupMade{id}, refuse(err)
		}),
		r("PUT", "/backup/rules", "Changes what counts for all jobs.", change, backup.Rules{}, BackupView{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			x := s.Backups.Settings().Rules
			x.Leave, x.Internet.Hours, x.Internet.Free = nil, nil, nil // lists are given whole
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			return then(s, s.Backups.PutRules(x))
		}),
		r("POST", "/backup/jobs/{id}/answer", "Answers a job that asks whether many changes are right. With no it's switched off, and nothing is removed.", change, BackupYes{}, BackupView{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x BackupYes
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			return then(s, s.Backups.Answer(q.PathValue("id"), x.Yes))
		}),
		r("POST", "/backup/measure", "Finds out how large folders are. All that are part of a set, if none are given.", change, BackupPaths{}, BackupView{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x BackupPaths
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			if len(x.Paths) == 0 {
				for _, y := range s.Backups.Settings().Sets {
					x.Paths = append(x.Paths, y.Items...)
				}
			}
			for _, p := range x.Paths {
				if !strings.HasPrefix(p, "/mnt/") && !strings.HasPrefix(p, "arknas:") || filepath.Clean(p) != p {
					return nil, rest.Invalid("%q isn't a folder below /mnt", p)
				}
			}
			s.Backups.Measure(x.Paths...)
			return view(s)
		}),
		r("POST", "/backup/meter", "Corrects how much was sent through the internet this month.", change, BackupSent{}, BackupView{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x BackupSent
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			return then(s, s.Backups.Correct(x.Bytes))
		}),
		r("POST", "/backup/trial", "Doesn't propose any more to try bringing back a file.", change, nil, BackupView{}, func(s *Server, _ http.ResponseWriter, _ *http.Request, _ access.Who) (any, error) {
			s.Backups.NoTrial()
			return view(s)
		}),
		r("POST", "/backup/drives/prepare", "Erases a drive that is connected, and makes it ready for backups. If it's encrypted, the answer has its key.", person, BackupErase{}, backup.Prepared{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x BackupErase
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			v, err := s.Backups.Prepare(x.Serial, x.Model, x.Label, x.Encrypt)
			return v, refuse(err)
		}),
		r("POST", "/backup/drives/key", "Tries the key of an encrypted drive, and keeps it.", person, BackupKey{}, BackupView{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x BackupKey
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			return then(s, s.Backups.GiveKey(x.Serial, x.Key))
		}),
		r("POST", "/backup/places/{id}/key", "Shows the keys of an encrypted destination, so that they can be saved somewhere else. It needs one's own password.", person, BackupOwn{}, BackupKeys{}, func(s *Server, _ http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
			var x BackupOwn
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			if err := s.Keeper.Again(who, x.Own, client(q)); err != nil {
				return nil, err
			}
			k, err := s.Backups.Key(q.PathValue("id"))
			return BackupKeys{k}, refuse(err)
		}),
		r("GET", "/backup/server", "The public key with which this server signs in on other servers for backups.", read, nil, BackupSSHKey{}, func(s *Server, _ http.ResponseWriter, _ *http.Request, _ access.Who) (any, error) {
			k, err := s.Backups.SSHKey()
			return BackupSSHKey{k}, refuse(err)
		}),
		r("POST", "/backup/server", "Looks whether a destination on another server can be used. It says the key of that server, which has to be confirmed. With a password, this server's own key is added there once.", person, BackupServer{}, backup.ServerSeen{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x BackupServer
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			v, err := s.Backups.TestServer(q.Context(), x.Place, x.Password)
			return v, refuse(err)
		}),
		r("GET", "/backup/clouds", "The kinds of clouds, and what each needs to know.", read, nil, []backup.CloudKind{}, func(s *Server, _ http.ResponseWriter, _ *http.Request, _ access.Who) (any, error) {
			return backup.CloudKinds(), nil
		}),
		r("GET", "/backup/places/{id}/access", "How a cloud is reached. Of passwords and keys it only says that they're there.", Right{Group: "backup", Admin: true, Person: true}, nil, backup.CloudAccess{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			v, err := s.Backups.CloudAccess(q.PathValue("id"))
			return v, refuse(err)
		}),
		r("PUT", "/backup/places/{id}/secret", "Saves how a cloud is reached. What isn't given stays as it was, and an empty text removes it.", person, BackupValues{}, BackupView{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x BackupValues
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			return then(s, s.Backups.PutCloudAccess(q.PathValue("id"), x.Values))
		}),
		cloud("test", "Looks whether files can be written, read and deleted in a cloud.", backup.CloudSeen{}, func(s *Server, ctx context.Context, x backup.CloudTry) (any, error) {
			return s.Backups.TestCloud(ctx, x)
		}),
		cloud("folders", "The buckets in a cloud, or the folders in a folder there.", []string{}, func(s *Server, ctx context.Context, x backup.CloudTry) (any, error) {
			return s.Backups.CloudFolders(ctx, x)
		}),
		cloud("folder", "Makes a bucket or a folder in a cloud.", backup.CloudSeen{}, func(s *Server, ctx context.Context, x backup.CloudTry) (any, error) {
			if err := s.Backups.MakeCloudFolder(ctx, x); err != nil {
				return nil, err
			}
			return s.Backups.TestCloud(ctx, x)
		}),
		cloud("signin", "Begins to sign in to a cloud. The answer has the page on which the owner agrees.", backup.CloudSignIn{}, func(s *Server, ctx context.Context, x backup.CloudTry) (any, error) {
			return s.Backups.SignInCloud(ctx, x)
		}),
		r("POST", "/backup/clouds/signin/{id}", "Ends it with the address of the last page, which can't be opened.", person, BackupAddress{}, nil, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x BackupAddress
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			return nil, refuse(s.Backups.SignedInCloud(q.Context(), q.PathValue("id"), x.Address))
		}),
		r("POST", "/backup/sendable", "Says for each folder why it can't go to a pool by snapshots, or nothing if it can.", read, BackupPaths{}, map[string]string{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x BackupPaths
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			v, err := s.Backups.Sendable(q.Context(), x.Paths)
			return v, refuse(err)
		}),
		r("POST", "/backup/jobs/{id}/unlock", "Opens an encrypted copy on a pool until the next restart, with the password of the original.", person, BackupUnlock{}, nil, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x BackupUnlock
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			return nil, refuse(s.Backups.UnlockCopy(q.Context(), q.PathValue("id"), []byte(x.Key)))
		}),
		r("POST", "/backup/jobs/{id}/first", "Writes the first version of a job for another server onto a drive here, so that it can be carried there.", change, BackupSeed{}, BackupView{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x BackupSeed
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			return then(s, s.Backups.Seed(q.Context(), q.PathValue("id"), x.Serial))
		}),
		act("start", "Runs a job as soon as it can.", (*backup.Manager).Start),
		act("stop", "Ends what a job does. The next run goes on from there.", (*backup.Manager).Stop),
		act("prove", "Reads the newest version completely and compares it with its checksums.", (*backup.Manager).Prove),
		r("GET", "/backup/jobs/{id}/versions", "The versions of a job that can be reached now.", read, nil, backup.Versions{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			v, err := s.Backups.Versions(q.Context(), q.PathValue("id"))
			return v, refuse(err)
		}),
		r("GET", "/backup/jobs/{id}/files", "What is in a folder of a “version”, which is given as “path”. With several drives “drive” says on which one.", read, nil, backup.Items{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			x := q.URL.Query()
			v, err := s.Backups.Browse(q.Context(), q.PathValue("id"), x.Get("version"), x.Get("drive"), x.Get("path"))
			return v, refuse(err)
		}),
		r("GET", "/backup/jobs/{id}/find", "Looks for files in all versions by a part of their name, which is given as “text”.", read, nil, BackupFinds{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			l, more, err := s.Backups.Find(q.Context(), q.PathValue("id"), q.URL.Query().Get("text"))
			return BackupFinds{l, more}, refuse(err)
		}),
		r("GET", "/backup/jobs/{id}/file", "Sends one file of a version.", Right{Group: "backup", Admin: true, Person: true}, nil, nil, func(s *Server, w http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			x := q.URL.Query()
			return nil, refuse(s.Backups.Fetch(q.Context(), q.PathValue("id"), x.Get("version"), x.Get("drive"), x.Get("path"), func(name string, t time.Time, r io.ReadSeeker) error {
				h := w.Header()
				h.Set("Content-Type", "application/octet-stream")
				h.Set("X-Content-Type-Options", "nosniff")
				h.Set("Content-Disposition", "attachment; filename*=UTF-8''"+strings.ReplaceAll(url.QueryEscape(name), "+", "%20"))
				http.ServeContent(w, q, "", t, r)
				return nil
			}))
		}),
		r("POST", "/backup/jobs/{id}/restore", "Brings back files of a version: into a folder, or to their old place. Files that are different there stay, if “replace” isn't given.", change, backup.Wish{}, BackupView{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x backup.Wish
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			return then(s, s.Backups.Restore(q.Context(), q.PathValue("id"), x))
		}),
		// Who may see shares may know whether they're backed up.
		r("GET", "/backup/shares", "Which shares are backed up, by which jobs, and when that was complete last.", Right{Group: "shares"}, nil, map[string]backup.Cover{}, func(s *Server, _ http.ResponseWriter, _ *http.Request, who access.Who) (any, error) {
			var dirs []string
			for _, n := range s.shareNames() {
				dirs = append(dirs, "/mnt/user/"+n)
			}
			out := map[string]backup.Cover{}
			for p, c := range s.Backups.Covers(dirs) {
				out[strings.TrimPrefix(p, "/mnt/user/")] = c
			}
			return out, nil
		}),
	}
	for _, k := range []string{"sets", "places", "jobs"} {
		out = append(out, r("DELETE", "/backup/"+k+"/{id}", map[string]string{"sets": "Removes a set that no job needs.", "places": "Removes a destination that no job needs. What was copied stays there.", "jobs": "Removes a job. What it copied stays at its destination."}[k], change, nil, BackupView{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			return then(s, s.Backups.Drop(k, q.PathValue("id")))
		}))
	}
	return out
}

// BackedUp tells the owner about a backup that went wrong or needs an answer.
func (s *Server) BackedUp(e backup.Event) {
	if !e.Bad { // nothing is wrong: only the log has it
		log.Print(e.Title)
		return
	}
	s.Notices.Once(notify.Fact{Key: e.Key, Level: notify.Warning, Title: e.Title, Text: capital(e.Text), Do: e.Do, Page: "/backup"})
}

// BackupHost is what the backup needs of the rest of the server.
type BackupHost struct {
	S     *Server
	Place func(path string) string
	ZFS   func(ctx context.Context, program string, a ...string) (string, error)

	mu   sync.Mutex
	mine map[string]bool // snapshots that are in use
}

func (h *BackupHost) Ready(path string) string { return h.Place(path) }

func (h *BackupHost) Checking() bool {
	var a api.Array
	return h.S.api.Do("GET", "/array", nil, &a) == nil && a.Work != nil && a.Work.What == "parity check" && !a.Work.Paused
}

// versioning are the filesystems that can have versions.
var versioning = []string{"xfs", "ext4", "ext3", "btrfs"}

func (h *BackupHost) Plugged() ([]backup.Plugged, error) {
	var g guest.View
	if err := h.S.api.Do("GET", "/guests", nil, &g); err != nil {
		return nil, err
	}
	out := []backup.Plugged{}
	for _, d := range g.Drives {
		if d.Serial == "" || slices.ContainsFunc(out, func(x backup.Plugged) bool { return x.Serial == d.Serial }) {
			continue // it couldn't be told from another one
		}
		x := backup.Plugged{Serial: d.Serial, Model: d.Model, Bytes: d.Bytes, Why: "it has no filesystem that can keep versions (xfs, ext4 or btrfs)"}
		if p := part(d); p != nil {
			x.Why, x.Label, x.At, x.Free = "", p.Label, p.At, p.Bytes-int64(p.Used)
			x.Locked, x.Ours, x.Risk = p.Locked, p.Ours, p.Risk
			if p.At == "" {
				x.Free = 0
			}
		}
		out = append(out, x)
	}
	return out, nil
}

// part is the one of a drive that is used for backups.
func part(d guest.Drive) *guest.Part {
	for i := range d.Parts {
		if p := &d.Parts[i]; slices.Contains(versioning, p.FS) && p.Why == "" && p.Only == "" || p.Locked && p.Ours {
			return p
		}
	}
	return nil
}

func (h *BackupHost) find(serial string) (*guest.Part, error) {
	var g guest.View
	if err := h.S.api.Do("GET", "/guests", nil, &g); err != nil {
		return nil, err
	}
	for _, d := range g.Drives {
		if d.Serial == serial {
			if p := part(d); p != nil {
				return p, nil
			}
			return nil, errors.New("it has no filesystem that can keep versions (xfs, ext4 or btrfs)")
		}
	}
	return nil, errors.New("it isn't connected")
}

func (h *BackupHost) Open(serial, key string) (string, bool, error) {
	p, err := h.find(serial)
	if err != nil {
		return "", false, err
	}
	if p.At != "" && p.Write {
		return p.At, false, nil
	}
	at := "/guests/drives/" + url.PathEscape(p.ID)
	if p.At != "" {
		if err := h.S.api.Do("POST", at+"/close", nil, nil); err != nil {
			return "", false, err
		}
	}
	// Whoever made it a destination has read what it means if something on it's changed.
	if err := h.S.api.Do("POST", at+"/open", map[string]any{"write": true, "sure": true, "key": key}, nil); err != nil {
		return "", false, err
	}
	if p, err = h.find(serial); err != nil {
		return "", false, err
	}
	if p.At == "" || !p.Write {
		return "", false, errors.New("it can't be opened for writing")
	}
	return p.At, true, nil
}

func (h *BackupHost) Close(serial string) error {
	p, err := h.find(serial)
	if err != nil || p.At == "" {
		return err
	}
	return h.S.api.Do("POST", "/guests/drives/"+url.PathEscape(p.ID)+"/close", nil, nil)
}

func (h *BackupHost) Prepare(serial, model, label, key string) error {
	return h.S.api.Do("POST", "/guests/prepare", map[string]any{"serial": serial, "model": model, "label": label, "key": key}, nil)
}

const frozen = "arknas-backup-"

// Freeze makes a snapshot if the whole folder is on ZFS. A share that is also on array disks
// can't be frozen as a whole, so it's copied as it is.
func (h *BackupHost) Freeze(ctx context.Context, p, id string) (from string, within map[string]string, done func(), err error) {
	if r, ok := strings.CutPrefix(p, "/mnt/user/"); ok {
		name, rest, _ := strings.Cut(r, "/")
		var on []string
		es, err := os.ReadDir("/mnt")
		if err != nil {
			return "", nil, nil, err
		}
		for _, e := range es {
			if n := e.Name(); !slices.Contains([]string{"user", "user0", "disks", "remotes", "addons"}, n) {
				if _, err := os.Lstat(filepath.Join("/mnt", n, name)); err == nil {
					on = append(on, filepath.Join("/mnt", n, name, rest))
				}
			}
		}
		if len(on) != 1 {
			return "", nil, nil, nil
		}
		p = on[0]
	}
	all := mnt.Types()
	top, set := "", ""
	var below []string
	for at, x := range all {
		if (p == at || strings.HasPrefix(p, at+"/")) && len(at) > len(top) {
			top, set = at, ""
			if x[0] == "zfs" {
				set = x[1]
			}
		}
		if strings.HasPrefix(at, p+"/") && !strings.Contains(at, "/.zfs/") {
			below = append(below, at)
		}
	}
	if set == "" {
		return "", nil, nil, nil
	}
	a := []string{"snapshot"}
	for _, b := range below {
		if x := all[b]; x[0] != "zfs" || !strings.HasPrefix(x[1], set+"/") {
			return "", nil, nil, nil // something else is open in it
		}
		a = []string{"snapshot", "-r"}
	}
	name := frozen + id
	h.mu.Lock()
	if h.mine == nil {
		h.mine = map[string]bool{}
	}
	h.mine[name] = true
	h.mu.Unlock()
	h.sweep(ctx, set)
	if _, err := h.ZFS(ctx, "zfs", append(a, set+"@"+name)...); err != nil && !strings.Contains(err.Error(), "dataset already exists") {
		return "", nil, nil, err
	}
	done = func() {
		ctx, stop := context.WithTimeout(context.Background(), time.Minute)
		defer stop()
		h.mu.Lock()
		delete(h.mine, name)
		h.mu.Unlock()
		if _, err := h.ZFS(ctx, "zfs", "destroy", "-r", set+"@"+name); err != nil {
			h.S.Backups.Log(fmt.Sprintf("backup: the snapshot of %s can't be removed yet: %v", set, err))
		}
	}
	rel, _ := filepath.Rel(top, p)
	from = filepath.Join(top, ".zfs/snapshot", name, rel)
	if _, err := os.Stat(from); err != nil {
		done()
		return "", nil, nil, err
	}
	for _, b := range below {
		r, _ := filepath.Rel(p, b)
		if within == nil {
			within = map[string]string{}
		}
		within[r] = filepath.Join(b, ".zfs/snapshot", name)
	}
	return from, within, done, nil
}

// sweep removes snapshots that a backup left when the server was cut off.
func (h *BackupHost) sweep(ctx context.Context, set string) {
	out, err := h.ZFS(ctx, "zfs", "list", "-H", "-d", "1", "-t", "snapshot", "-o", "name", set)
	if err != nil {
		return
	}
	for _, n := range strings.Fields(out) {
		_, s, _ := strings.Cut(n, "@")
		h.mu.Lock()
		old := strings.HasPrefix(s, frozen) && !h.mine[s]
		h.mu.Unlock()
		if old {
			h.ZFS(ctx, "zfs", "destroy", "-r", n)
		}
	}
}

// Own puts the server's settings into a folder, or backs up the containers first.
func (h *BackupHost) Own(ctx context.Context, item, dir string, step func(backup.Step)) (string, []string, error) {
	switch item {
	case backup.OwnSettings:
		_, b, without, made, err := h.S.Steady()
		if err != nil {
			return "", nil, err
		}
		var notes []string
		if len(without) > 0 {
			notes = append(notes, "the firmware of these machines isn't in the settings, as they are running: "+strings.Join(without, ", "))
		}
		// Its time is when the settings were last different, so an unchanged file isn't copied again.
		f := filepath.Join(dir, "settings.arknas")
		return dir, notes, errors.Join(os.WriteFile(f, b, 0o600), os.Chtimes(f, made, made))
	case backup.OwnContainers:
		if h.S.Saves.Settings().To == "" {
			return "", nil, errors.New("the backup of containers has no folder yet. Choose one on its page, under Docker")
		}
		err := h.S.Saves.Make(ctx, false, func(text string, done, total int64) { step(backup.Step{What: text, Bytes: done}) })
		if err != nil {
			return "", nil, fmt.Errorf("the containers couldn't be backed up: %w", err)
		}
		v := h.S.Saves.Look(ctx)
		if len(v.Backups) == 0 {
			return "", nil, errors.New("the backup of containers isn't there")
		}
		n := v.Backups[0]
		return filepath.Join(h.S.Saves.Settings().To, n.ID), n.Notes, nil
	}
	return "", nil, errors.New("this isn't something that can be backed up")
}
