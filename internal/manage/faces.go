package manage

import (
	"bytes"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"

	"arrayinspect/internal/access"
	"arrayinspect/internal/rest"
	"arrayinspect/internal/users"
)

// Faces are the pictures of people. Each is drawn anew as a small one, so that nothing else
// that was in a file gets into a browser or onto the stick. A picture belongs to a person's
// number, which nobody else ever gets.
type Faces struct {
	Dir     string
	Persist func() error
}

const (
	faceSide  = 256
	faceFile  = 6 << 20  // what may be sent
	facePixel = 40 << 20 // what may be drawn, so that a small file can't fill the memory
	faceKept  = 40 << 10 // all settings together have to fit on the stick
)

func (f Faces) file(number int) string { return filepath.Join(f.Dir, fmt.Sprintf("%d.jpg", number)) }

// Stamp changes with the picture. It's empty if there is none.
func (f Faces) Stamp(number int) string {
	b, err := os.ReadFile(f.file(number))
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%08x", crc32.ChecksumIEEE(b))
}

// face makes the picture that is kept.
func face(b []byte) ([]byte, error) {
	bad := rest.Invalid("this can't be used as a picture. Take a PNG, JPEG or GIF file")
	c, _, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil || c.Width < 1 || c.Height < 1 {
		return nil, bad
	}
	if c.Width > 20000 || c.Height > 20000 || c.Width*c.Height > facePixel {
		return nil, rest.Invalid("this picture is too large. Take one with fewer than 40 million points")
	}
	p, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, bad
	}
	// The middle of it, as a square.
	r := p.Bounds()
	side := min(r.Dx(), r.Dy())
	x0, y0 := r.Min.X+(r.Dx()-side)/2, r.Min.Y+(r.Dy()-side)/2
	out := image.NewRGBA(image.Rect(0, 0, faceSide, faceSide))
	draw.Draw(out, out.Bounds(), image.White, image.Point{}, draw.Src)
	for y := range faceSide {
		for x := range faceSide {
			ax, ay := x0+x*side/faceSide, y0+y*side/faceSide
			bx, by := max(ax+1, x0+(x+1)*side/faceSide), max(ay+1, y0+(y+1)*side/faceSide)
			// The mean of some points is enough, and a large picture doesn't take long.
			sx, sy := max(1, (bx-ax)/8), max(1, (by-ay)/8)
			var rr, gg, bb, n uint64
			for v := ay; v < by; v += sy {
				for u := ax; u < bx; u += sx {
					r, g, b, a := p.At(u, v).RGBA()
					w := 0xffff - a // what shines through is white
					rr, gg, bb, n = rr+uint64(r+w), gg+uint64(g+w), bb+uint64(b+w), n+1
				}
			}
			out.SetRGBA(x, y, color.RGBA{uint8(rr / n >> 8), uint8(gg / n >> 8), uint8(bb / n >> 8), 255})
		}
	}
	for q := 88; ; q -= 12 {
		var w bytes.Buffer
		if err := jpeg.Encode(&w, out, &jpeg.Options{Quality: q}); err != nil {
			return nil, err
		}
		if w.Len() <= faceKept || q < 30 {
			return w.Bytes(), nil
		}
	}
}

// Set keeps a picture, or removes it if there is none in b.
func (f Faces) Set(number int, b []byte) error {
	at := f.file(number)
	old, had := os.ReadFile(at)
	if b == nil {
		if os.IsNotExist(had) {
			return nil
		}
		if err := os.Remove(at); err != nil {
			return err
		}
	} else {
		p, err := face(b)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(f.Dir, 0o700); err != nil {
			return err
		}
		if err := errors.Join(os.WriteFile(at+".new", p, 0o600), os.Rename(at+".new", at)); err != nil {
			return err
		}
	}
	err := f.Persist()
	if err != nil { // it wouldn't be there after a restart
		if had == nil {
			err = errors.Join(err, os.WriteFile(at, old, 0o600))
		} else {
			err = errors.Join(err, os.Remove(at))
		}
	}
	return err
}

// Only removes the pictures of people who are gone.
func (f Faces) Only(people []users.User) {
	fs, _ := filepath.Glob(filepath.Join(f.Dir, "*.jpg"))
	gone := false
	for _, x := range fs {
		if !slices.ContainsFunc(people, func(u users.User) bool { return f.file(u.Number) == x }) {
			gone = os.Remove(x) == nil || gone
		}
	}
	if gone {
		f.Persist()
	}
}

func (s *Server) faces() Faces { return Faces{filepath.Join(s.Config, "pictures"), s.Persist} }

// UserMore is what the pages show of a person besides their settings.
type UserMore struct {
	Name    string `json:"name"`
	Picture string `json:"picture,omitempty"` // changes with it. Empty if there is none
	Second  bool   `json:"second"`            // signing in needs a code too
}

func faceRoutes() []Route {
	r := func(method, path, says string, right Right, out any, do func(*Server, http.ResponseWriter, *http.Request, access.Who) (any, error)) Route {
		return Route{rest.Route{Method: method, Path: path, Says: says, Out: out}, right, do}
	}
	return []Route{
		r("GET", "/users/more", "Who has a picture, and who needs a code to sign in.", Right{Group: "users"}, []UserMore{}, (*Server).usersMore),
		r("GET", "/users/{name}/picture", "Somebody's picture, for everybody who is signed in.", Own, nil, (*Server).seeFace),
		r("PUT", "/users/{name}/picture", "Gives a person a picture: a PNG, JPEG or GIF file of at most 6 MB as it is. A small copy is kept. People may change their own.", Own, []UserMore{}, (*Server).setFace),
		r("DELETE", "/users/{name}/picture", "Removes it.", Own, []UserMore{}, (*Server).setFace),
	}
}

func (s *Server) usersMore(http.ResponseWriter, *http.Request, access.Who) (any, error) {
	m, err := s.Keeper.People()
	if err != nil {
		return nil, err
	}
	out, f := []UserMore{}, s.faces()
	for _, u := range m.List() {
		out = append(out, UserMore{u.Name, f.Stamp(u.Number), s.Keeper.Second(u.Number)})
	}
	return out, nil
}

func (s *Server) someone(name string) (users.User, error) {
	m, err := s.Keeper.People()
	if err != nil {
		return users.User{}, err
	}
	u, _, ok := m.Person(name)
	if !ok {
		return u, rest.Fail(http.StatusNotFound, "unknown", "there is no user %s", name)
	}
	return u, nil
}

func (s *Server) seeFace(w http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
	u, err := s.someone(q.PathValue("name"))
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(s.faces().file(u.Number))
	if err != nil {
		return nil, rest.Fail(http.StatusNotFound, "unknown", "there is no picture")
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Write(b)
	return nil, nil
}

func (s *Server) setFace(_ http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
	if !who.Local && q.PathValue("name") != who.Name && who.Role != users.Admin {
		return nil, rest.Fail(http.StatusForbidden, "forbidden", "only an administrator may change other people's pictures")
	}
	u, err := s.someone(q.PathValue("name"))
	if err != nil {
		return nil, err
	}
	var b []byte
	if q.Method == "PUT" {
		if b, err = io.ReadAll(q.Body); err != nil {
			return nil, rest.Invalid("this picture is too large. It may have at most 6 MB")
		}
	}
	if err := s.faces().Set(u.Number, b); err != nil {
		return nil, err
	}
	if who.Local || who.May("users", false) {
		return s.usersMore(nil, nil, who)
	}
	return []UserMore{{u.Name, s.faces().Stamp(u.Number), s.Keeper.Second(u.Number)}}, nil
}

// takeFaces takes over pictures from a copy of Unraid's settings, for people who are here
// and have none. It returns their names.
func (s *Server) takeFaces(dir string, do bool) (names []string, err error) {
	m, e := s.Keeper.People()
	if e != nil {
		return nil, e
	}
	fs, _ := filepath.Glob(filepath.Join(dir, "plugins", "dynamix", "users", "*.png"))
	for _, at := range fs {
		n := filepath.Base(at[:len(at)-len(".png")])
		u, _, ok := m.Person(n)
		if !ok && do || ok && s.faces().Stamp(u.Number) != "" {
			continue
		}
		b, e := os.ReadFile(at)
		if e == nil && len(b) <= faceFile {
			if do {
				e = s.faces().Set(u.Number, b)
			} else {
				_, _, e = image.DecodeConfig(bytes.NewReader(b))
			}
			if e == nil {
				names = append(names, n)
			}
		}
	}
	return names, nil
}
