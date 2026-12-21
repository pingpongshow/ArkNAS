package manage

import (
	"bytes"
	"cmp"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"arrayinspect/internal/access"
	"arrayinspect/internal/files"
	"arrayinspect/internal/rest"
)

// FileAt names a place. Name is what is made there, or a new name.
type FileAt struct {
	Path string `json:"path"`
	Name string `json:"name"`
}

// FileText is a small file with text in it, to be changed on the page.
type FileText struct {
	Path string    `json:"path"`
	Text string    `json:"text"`
	Time time.Time `json:"time,omitzero"` // when it was changed. If it has another one when it's written, somebody else changed it
}

// FilePut is what became of one that was sent.
type FilePut struct {
	Name string `json:"name"`
}

const textMost = 900 << 10

var pictureKinds = []string{"image/png", "image/jpeg", "image/gif", "image/webp", "image/bmp"}

func fileRoutes() []Route {
	// Whoever may do this can read and change everything on storage, also what isn't shared.
	right := Right{Group: "shares", Change: true, Person: true, Admin: true}
	r := func(method, p, says string, in, out any, do func(*Server, http.ResponseWriter, *http.Request, access.Who) (any, error)) Route {
		return Route{rest.Route{Method: method, Path: p, Says: says, In: in, Out: out}, right, do}
	}
	list := func(s *Server, q *http.Request, p string) (any, error) {
		v, err := s.Files.List(q.Context(), p)
		if err != nil {
			return nil, refuse(err)
		}
		return v, nil
	}
	return []Route{
		r("GET", "/files", "What is in a folder below /mnt, which is given as “path”.", nil, files.View{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			return list(s, q, q.URL.Query().Get("path"))
		}),
		r("POST", "/files/folder", "Makes a folder.", FileAt{}, files.View{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x FileAt
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			if err := s.Files.MakeFolder(q.Context(), x.Path, x.Name); err != nil {
				return nil, refuse(err)
			}
			return list(s, q, x.Path)
		}),
		r("POST", "/files/rename", "Gives a file or folder another name.", FileAt{}, files.View{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x FileAt
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			if err := s.Files.Rename(q.Context(), x.Path, x.Name); err != nil {
				return nil, refuse(err)
			}
			return list(s, q, path.Dir(x.Path))
		}),
		r("GET", "/files/content", "A file, or a ZIP archive if “path” is a folder or is given several times.", nil, nil, (*Server).content),
		r("GET", "/files/picture", "A picture, to be shown on the page. Other files are refused.", nil, nil, func(s *Server, w http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			f, err := s.Files.Open(q.Context(), q.URL.Query().Get("path"))
			if err != nil {
				return nil, refuse(err)
			}
			defer f.Close()
			b := make([]byte, 512)
			n, _ := io.ReadFull(f, b)
			k := http.DetectContentType(b[:n])
			if !slices.Contains(pictureKinds, k) || f.Size > 100<<20 {
				return nil, rest.Fail(http.StatusConflict, "refused", "this isn't a picture that can be shown here")
			}
			h := w.Header()
			h.Set("Content-Type", k)
			h.Set("X-Content-Type-Options", "nosniff")
			w.Write(b[:n])
			io.Copy(w, f)
			return nil, nil
		}),
		r("GET", "/files/text", "The text of a small file.", nil, FileText{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			p := q.URL.Query().Get("path")
			f, err := s.Files.Open(q.Context(), p)
			if err != nil {
				return nil, refuse(err)
			}
			defer f.Close()
			b, err := io.ReadAll(io.LimitReader(f, textMost+1))
			if err != nil {
				return nil, refuse(err)
			}
			if len(b) > textMost || !utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0 {
				return nil, rest.Fail(http.StatusConflict, "refused", "this isn't a small file with text. Download it instead")
			}
			return FileText{p, string(b), f.Time}, nil
		}),
		r("PUT", "/files/text", "Changes it.", FileText{}, FileText{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x FileText
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			clash := ""
			if !x.Time.IsZero() {
				f, err := s.Files.Open(q.Context(), x.Path)
				if err != nil {
					return nil, refuse(err)
				}
				f.Close()
				if !f.Time.Equal(x.Time) {
					return nil, rest.Fail(http.StatusConflict, "changed", "somebody else changed this file meanwhile. Copy your text, and open it again")
				}
				clash = "replace"
			}
			if _, err := s.Files.Put(q.Context(), x.Path, clash, strings.NewReader(x.Text)); err != nil {
				return nil, refuse(err)
			}
			f, err := s.Files.Open(q.Context(), x.Path)
			if err != nil {
				return nil, refuse(err)
			}
			defer f.Close()
			return FileText{x.Path, x.Text, f.Time}, nil
		}),
		r("POST", "/files/upload", "Stores the body of the request as the file “path”. “clash” says what happens if there is one: “replace”, “both” or nothing, which refuses it.", nil, FilePut{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			v := q.URL.Query()
			n, err := s.Files.Put(q.Context(), v.Get("path"), v.Get("clash"), q.Body)
			if errors.Is(err, files.ErrThere) {
				return nil, rest.Fail(http.StatusConflict, "there", "%v", err)
			} else if err != nil {
				return nil, refuse(err)
			}
			return FilePut{n}, nil
		}),
		r("GET", "/files/jobs", "Copying and other work in the background, the newest first.", nil, []files.Job{}, func(s *Server, _ http.ResponseWriter, _ *http.Request, _ access.Who) (any, error) {
			return s.Files.Jobs(), nil
		}),
		r("POST", "/files/jobs", "Begins such work: copy, move, remove, count, pack (as an archive: the end of the name says which kind), unpack (all of an archive, or only what was chosen in it), rights (other owners and rights), look (how many have other owners or rights than files in shares should), repair (those) or twins (files whose content is the same).", files.Order{}, files.Job{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x files.Order
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			j, err := s.Files.Start(x)
			if err != nil {
				return nil, refuse(err)
			}
			return j, nil
		}),
		r("POST", "/files/jobs/{id}/back", "Puts back what a move took away, as long as nothing else was changed here since. It begins one job for each folder that things came from.", nil, []files.Job{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			l, err := s.Files.Back(q.PathValue("id"))
			if err != nil {
				return nil, refuse(err)
			}
			return l, nil
		}),
		r("POST", "/files/jobs/{id}/stop", "Ends one. What was copied completely stays.", nil, []files.Job{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			if err := s.Files.Stop(q.PathValue("id")); err != nil {
				return nil, refuse(err)
			}
			return s.Files.Jobs(), nil
		}),
	}
}

// content sends files. The browser always stores them and never shows them, because a page in
// a share could else act as one of ours.
func (s *Server) content(w http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
	ps := q.URL.Query()["path"]
	if len(ps) == 0 {
		return nil, rest.Invalid("say which file")
	}
	name := path.Base(path.Clean("/" + ps[0]))
	h := w.Header()
	head := func(name string) {
		h.Set("Content-Type", "application/octet-stream")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Disposition", "attachment; filename*=UTF-8''"+strings.ReplaceAll(url.QueryEscape(name), "+", "%20"))
	}
	many := len(ps) > 1
	if !many {
		is, err := s.Files.Folder(ps[0])
		if err != nil {
			return nil, refuse(err)
		}
		many = is
	}
	if !many {
		f, err := s.Files.Open(q.Context(), ps[0])
		if err != nil {
			return nil, refuse(err)
		}
		defer f.Close()
		head(name)
		http.ServeContent(w, q, "", f.Time, f)
		return nil, nil
	}
	if len(ps) > 1 {
		name = cmp.Or(path.Base(path.Dir(path.Clean("/"+ps[0]))), "files")
	}
	c := &began{ResponseWriter: w, first: func() { head(name + ".zip") }}
	if err := s.Files.Zip(q.Context(), c, ps); err != nil {
		if !c.yes {
			return nil, refuse(err)
		}
		panic(http.ErrAbortHandler) // so that the browser sees that the rest is missing
	}
	return nil, nil
}

// began notes that something was written.
type began struct {
	http.ResponseWriter
	first func()
	yes   bool
}

func (b *began) Write(p []byte) (int, error) {
	if !b.yes {
		b.yes = true
		b.first()
	}
	return b.ResponseWriter.Write(p)
}
