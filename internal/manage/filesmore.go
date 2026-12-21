package manage

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"arrayinspect/internal/access"
	"arrayinspect/internal/files"
	"arrayinspect/internal/rest"
)

// FilesUse is somebody who uses files right now, or will need them.
type FilesUse struct {
	Kind string `json:"kind"` // "container", "machine" or "backup"
	Name string `json:"name"`
	Path string `json:"path"`
}

// FilesAsk asks what something would mean, before it's done.
type FilesAsk struct {
	From []string `json:"from"`
	To   string   `json:"to,omitempty"` // a folder, if they go somewhere
}

// FilesBefore is what people should know first.
type FilesBefore struct {
	Size  files.Size    `json:"size"`
	Uses  []FilesUse    `json:"uses"`
	Twice []files.Twice `json:"twice"`                // what is there already
	More  int           `json:"more,omitempty"`       // so many others aren't in the list
	Late  bool          `json:"late,omitempty"`       // it took too long, so there can be others
	Free  uint64        `json:"free_bytes,omitempty"` // where they would go
}

// FilesDetail is one thing, with everything about it.
type FilesDetail struct {
	files.Detail
	Uses []FilesUse `json:"uses"`
}

// sameView gives a path in the view of all shares, so that the same files on a disk are known too.
func sameView(p string) string {
	p = path.Clean(p)
	w := strings.Split(p, "/")
	if len(w) < 4 || w[1] != "mnt" || w[2] == "disks" || strings.Contains(p, "/.zfs/") || strings.Contains(p, "/.snapshots/") {
		return p
	}
	w[2] = "user"
	return strings.Join(w, "/")
}

func within(p, in string) bool {
	return p == in || strings.HasPrefix(p, strings.TrimSuffix(in, "/")+"/")
}

// touches says whether work on a path is about what somebody uses: that itself, or a folder
// around it. Parts of it count only if they're somebody's own data, and no shared files.
func touches(p, used string, own bool) bool {
	p, used = sameView(p), sameView(used)
	return strings.HasPrefix(used, "/mnt/") && (within(used, p) || within(p, used) && (own || strings.HasPrefix(used, "/mnt/user/appdata/") || strings.HasPrefix(used, "/mnt/user/domains/") || strings.HasPrefix(used, "/mnt/user/system/")))
}

func (s *Server) filesUses(ctx context.Context, paths []string) []FilesUse {
	out := []FilesUse{}
	add := func(kind, name, used string, own bool) {
		if len(out) < 20 && slices.ContainsFunc(paths, func(p string) bool { return touches(p, used, own) }) && !slices.ContainsFunc(out, func(u FilesUse) bool { return u.Kind == kind && u.Name == name }) {
			out = append(out, FilesUse{kind, name, used})
		}
	}
	if s.Docker != nil {
		if v, err := s.Docker.Look(ctx, ""); err == nil {
			for _, x := range v.Apps {
				if x.State == "running" || x.State == "paused" || x.State == "restarting" {
					for _, f := range x.Folders {
						add("container", x.Name, f.Outside, false)
					}
				}
			}
		}
	}
	if s.VMs != nil {
		if v, err := s.VMs.Look(); err == nil {
			for _, x := range v.Machines {
				if x.State != "stopped" && x.State != "waiting" {
					for _, d := range x.Disks {
						add("machine", x.Name, d.File, true)
					}
				}
			}
		}
	}
	if s.Backups != nil {
		for _, p := range s.Backups.View().Places {
			if p.Kind == "folder" {
				add("backup", p.Name, p.Path, true)
			}
		}
	}
	return out
}

// showable are the kinds of files that browsers can play or show. The kind comes from the name and
// never from the file, so that nothing can act as one of our pages.
var showable = map[string]string{".mp4": "video/mp4", ".m4v": "video/mp4", ".mov": "video/mp4", ".webm": "video/webm", ".mkv": "video/x-matroska", ".mp3": "audio/mpeg", ".m4a": "audio/mp4", ".m4b": "audio/mp4", ".aac": "audio/aac", ".flac": "audio/flac", ".ogg": "audio/ogg", ".opus": "audio/ogg", ".wav": "audio/wav", ".pdf": "application/pdf"}

func (s *Server) showFile(w http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
	p := q.URL.Query().Get("path")
	kind := showable[strings.ToLower(path.Ext(p))]
	if kind == "" {
		return nil, rest.Fail(http.StatusConflict, "refused", "browsers can't show this. Download it instead")
	}
	f, err := s.Files.Open(q.Context(), p)
	if err != nil {
		return nil, refuse(err)
	}
	defer f.Close()
	if kind == "application/pdf" {
		b := make([]byte, 5)
		if _, err := io.ReadFull(f, b); err != nil || string(b) != "%PDF-" {
			return nil, rest.Fail(http.StatusConflict, "refused", "this isn't a PDF file")
		}
		f.Seek(0, io.SeekStart)
	}
	h := w.Header()
	h.Set("Content-Type", kind)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Disposition", "inline; filename*=UTF-8''"+strings.ReplaceAll(url.QueryEscape(path.Base(p)), "+", "%20"))
	http.ServeContent(w, q, "", f.Time, f)
	return nil, nil
}

// versions are the former states, with the time of the snapshot where it's known.
func (s *Server) versions(ctx context.Context, p string) ([]files.Version, error) {
	vs, err := s.Files.Versions(ctx, p)
	if err != nil || s.ZFS == nil || !slices.ContainsFunc(vs, func(v files.Version) bool { return !v.Btrfs }) {
		return vs, err
	}
	sets, err := s.ZFS.Look(ctx)
	if err != nil {
		return vs, nil // without the times
	}
	made := map[string]time.Time{}
	for _, d := range sets {
		if d.Where == "" || !slices.ContainsFunc(vs, func(v files.Version) bool { return v.At == d.Where }) {
			continue
		}
		if l, err := s.ZFS.Snapshots(ctx, d.Name); err == nil {
			for _, x := range l {
				if _, n, ok := strings.Cut(x.Name, "@"); ok {
					made[d.Where+"@"+n] = x.Made
				}
			}
		}
	}
	for i := range vs {
		if !vs[i].Btrfs {
			vs[i].Made = made[vs[i].At+"@"+vs[i].Snapshot]
		}
	}
	slices.SortStableFunc(vs, func(a, b files.Version) int {
		if a.Made.IsZero() || b.Made.IsZero() {
			return 0
		}
		return b.Made.Compare(a.Made)
	})
	return vs, nil
}

func moreFileRoutes() []Route {
	right := Right{Group: "shares", Change: true, Person: true, Admin: true}
	r := func(method, p, says string, in, out any, do func(*Server, http.ResponseWriter, *http.Request, access.Who) (any, error)) Route {
		return Route{rest.Route{Method: method, Path: p, Says: says, In: in, Out: out}, right, do}
	}
	at := func(q *http.Request) string { return q.URL.Query().Get("path") }
	return []Route{
		r("GET", "/files/detail", "One file or folder, with the disks that have a part of it and who uses it.", nil, FilesDetail{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			d, err := s.Files.Detail(q.Context(), at(q))
			if err != nil {
				return nil, refuse(err)
			}
			return FilesDetail{d, s.filesUses(q.Context(), []string{d.Path})}, nil
		}),
		r("GET", "/files/versions", "How a file or folder was in the snapshots of its pool, the newest first.", nil, []files.Version{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			v, err := s.versions(q.Context(), at(q))
			if err != nil {
				return nil, refuse(err)
			}
			return v, nil
		}),
		r("GET", "/files/names", "The owners and groups that files can be given.", nil, files.Names{}, func(s *Server, _ http.ResponseWriter, _ *http.Request, _ access.Who) (any, error) {
			return s.Files.Names(), nil
		}),
		r("GET", "/files/small", "A small picture of a picture, as JPEG, also of photos from cameras before they're developed. With side=1600 it's larger, to be looked at. It's made when somebody asks for it, and only kept in memory.", nil, nil, func(s *Server, w http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			side, _ := strconv.Atoi(q.URL.Query().Get("side"))
			b, err := s.Files.Small(q.Context(), at(q), side)
			if err != nil {
				return nil, refuse(err)
			}
			h := w.Header()
			h.Set("Content-Type", "image/jpeg")
			h.Set("X-Content-Type-Options", "nosniff")
			h.Set("Cache-Control", "private, max-age=300")
			w.Write(b)
			return nil, nil
		}),
		r("GET", "/files/inside", "What an archive holds, without unpacking it: ZIP, 7z, RAR, tar and others.", nil, files.Inside{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			v, err := s.Files.Look(q.Context(), at(q))
			if err != nil {
				return nil, refuse(err)
			}
			return v, nil
		}),
		r("GET", "/files/show", "A film, music or a PDF file, to be shown by the browser. Other files are refused.", nil, nil, (*Server).showFile),
		r("POST", "/files/before", "What should be known before files are removed, moved or changed: how much it is, who uses it, and what is already there where they would go. It changes nothing.", FilesAsk{}, FilesBefore{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x FilesAsk
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			v := FilesBefore{Uses: s.filesUses(q.Context(), x.From), Twice: []files.Twice{}}
			var err error
			if x.To != "" {
				if v.Twice, v.More, v.Late, err = s.Files.Twices(q.Context(), x.From, x.To, 8*time.Second); err != nil {
					return nil, refuse(err)
				}
				v.Free = s.Files.Free(q.Context(), x.To)
			}
			if v.Size, err = s.Files.Size(q.Context(), x.From, 12*time.Second); err != nil {
				return nil, refuse(err)
			}
			return v, nil
		}),
		r("POST", "/files/find", "Begins to search below a folder. It ends by itself when nobody asks for the results any more.", files.Query{}, files.Hits{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x files.Query
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			h, err := s.Files.Find(x)
			if err != nil {
				return nil, refuse(err)
			}
			return h, nil
		}),
		r("GET", "/files/find/{id}", "What was found so far, beginning with the number “from”.", nil, files.Hits{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			from, _ := strconv.Atoi(q.URL.Query().Get("from"))
			h, err := s.Files.Hits(q.PathValue("id"), from)
			if err != nil {
				return nil, refuse(err)
			}
			return h, nil
		}),
		r("POST", "/files/find/{id}/stop", "Ends a search. What was found stays.", nil, files.Hits{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			s.Files.StopFind(q.PathValue("id"))
			h, err := s.Files.Hits(q.PathValue("id"), 0)
			if err != nil {
				return nil, refuse(err)
			}
			return h, nil
		}),
	}
}
