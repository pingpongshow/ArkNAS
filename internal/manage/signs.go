package manage

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"arrayinspect/internal/access"
	"arrayinspect/internal/appstore"
	"arrayinspect/internal/docker"
	"arrayinspect/internal/rest"
)

// The pictures of containers. One that somebody chose comes first, then the one that the
// description names, such as that of a template, and then the one that came with our list.

var pictures = []string{"image/png", "image/jpeg", "image/gif", "image/webp", "image/x-icon", "image/vnd.microsoft.icon"}

const (
	signSide = 192
	signFile = 4 << 20
	signKept = 100 << 10 // all settings together have to fit on the stick
)

// Sign says which picture a container gets instead of the usual one. One of both is there.
type Sign struct {
	Address string `json:"address,omitempty"` // where the server loads it from, once
	Program string `json:"program,omitempty"` // the picture of a program in the list
}

func signRoutes(read, change Right) []Route {
	r := func(method, path, says string, right Right, in any, do func(*Server, http.ResponseWriter, *http.Request, access.Who) (any, error)) Route {
		return Route{rest.Route{Method: method, Path: path, Says: says, In: in}, right, do}
	}
	set := func(s *Server, q *http.Request, b []byte) (any, error) {
		return nil, refuse(s.Docker.SetPicture(q.PathValue("name"), b))
	}
	return []Route{
		r("GET", "/docker/apps/{name}/icon", "Its picture.", read, nil, (*Server).icon),
		r("GET", "/docker/store/{id}/logo", "The picture of a program in the lists.", read, nil, func(s *Server, w http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			return show(w, q, appstore.Logo(q.PathValue("id")))
		}),
		r("PUT", "/docker/apps/{name}/icon", "Gives a container another picture. The request is the file itself: PNG, JPEG or GIF. It's kept as a small one.", change, nil, func(s *Server, w http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			b, err := io.ReadAll(http.MaxBytesReader(w, q.Body, signFile))
			if err != nil {
				return nil, rest.Invalid("this picture is too large. It can have up to 4 MB")
			}
			if b, err = sign(b); err != nil {
				return nil, err
			}
			return set(s, q, b)
		}),
		r("POST", "/docker/apps/{name}/icon", "Gives a container a picture from an address, or that of a program in the list.", change, Sign{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x Sign
			err := rest.Read(q, &x)
			if err != nil {
				return nil, err
			}
			b := appstore.Logo(x.Program)
			switch {
			case x.Address != "":
				if !strings.HasPrefix(x.Address, "https://") && !strings.HasPrefix(x.Address, "http://") {
					return nil, rest.Invalid("the address has to begin with https://")
				}
				var why string
				if b, why = s.picture(q.Context(), x.Address, s.Docker.Picture(q.PathValue("name")).Ports); len(b) == 0 {
					return nil, refuse(errors.New(why))
				}
			case b == nil:
				return nil, rest.Invalid("there is no such program in the list")
			}
			if b, err = sign(b); err != nil {
				return nil, err
			}
			return set(s, q, b)
		}),
		r("GET", "/docker/apps/{name}/icon/why", "Why its picture can't be loaded from the address that its description names, if it can't.", read, nil, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			_, why := s.signFrom(q.Context(), s.Docker.Picture(q.PathValue("name")))
			return IconWhy{why}, nil
		}),
		r("DELETE", "/docker/apps/{name}/icon", "Goes back to the usual picture.", change, nil, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			return set(s, q, nil)
		}),
	}
}

// sign makes the picture that is kept: whole, in the middle of a square, and drawn anew, so
// that nothing else that was in the file gets any further.
func sign(b []byte) ([]byte, error) {
	bad := rest.Invalid("this can't be used as a picture. Take a PNG, JPEG or GIF file")
	c, _, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil || c.Width < 1 || c.Height < 1 {
		if slices.Contains(pictures, http.DetectContentType(b)) && len(b) <= signKept { // of a kind that browsers know, but we don't
			return b, nil
		}
		return nil, bad
	}
	if c.Width > 20000 || c.Height > 20000 || c.Width*c.Height > facePixel {
		return nil, rest.Invalid("this picture is too large. Take one with fewer than 40 million points")
	}
	p, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, bad
	}
	r := p.Bounds()
	long := max(r.Dx(), r.Dy())
	side := min(signSide, long)
	for {
		out := image.NewNRGBA(image.Rect(0, 0, side, side))
		ox, oy := (long-r.Dx())/2, (long-r.Dy())/2
		for y := range side {
			for x := range side {
				ax, ay := x*long/side, y*long/side
				bx, by := max(ax+1, (x+1)*long/side), max(ay+1, (y+1)*long/side)
				sx, sy := max(1, (bx-ax)/8), max(1, (by-ay)/8)
				var rr, gg, bb, aa, n uint64
				for v := ay; v < by; v += sy {
					for u := ax; u < bx; u += sx {
						n++
						if at := image.Pt(r.Min.X+u-ox, r.Min.Y+v-oy); at.In(r) {
							r, g, b, a := p.At(at.X, at.Y).RGBA()
							rr, gg, bb, aa = rr+uint64(r), gg+uint64(g), bb+uint64(b), aa+uint64(a)
						}
					}
				}
				out.Set(x, y, color.RGBA64{uint16(rr / n), uint16(gg / n), uint16(bb / n), uint16(aa / n)})
			}
		}
		var w bytes.Buffer
		if err := (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(&w, out); err != nil {
			return nil, err
		}
		if w.Len() <= signKept || side <= 64 {
			return w.Bytes(), nil
		}
		side = side * 2 / 3
	}
}

// icon shows a container's picture. It comes from here, so other servers don't learn who
// looks at our pages.
func (s *Server) icon(w http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
	name := q.PathValue("name")
	// Those of the home page are for whoever may see it.
	if q.Pattern == "GET "+rest.Base+"/home/icon/{name}" && !s.onHome(q, name) {
		return nil, rest.Fail(http.StatusNotFound, "unknown", "there is no picture")
	}
	return show(w, q, s.signOf(q.Context(), s.Docker.Picture(name)))
}

// IconWhy says why the picture that a container's description names isn't used.
type IconWhy struct {
	Why string `json:"why,omitempty"`
}

func (s *Server) signOf(ctx context.Context, p docker.Picture) []byte {
	if p.Own != "" {
		if b, err := os.ReadFile(p.Own); err == nil {
			return b
		}
	}
	if b, _ := s.signFrom(ctx, p); len(b) > 0 {
		return b
	}
	return p.Shipped
}

// signFrom loads the first picture of the addresses that can be loaded, or says why none can.
func (s *Server) signFrom(ctx context.Context, p docker.Picture) (b []byte, why string) {
	for _, at := range p.Places {
		var w string
		if b, w = s.picture(ctx, at, p.Ports); len(b) > 0 {
			return b, ""
		}
		why = cmp.Or(why, w)
	}
	return nil, why
}

// show sends it. Browsers ask each time whether it's still the same, as somebody can change it.
func show(w http.ResponseWriter, q *http.Request, b []byte) (any, error) {
	if len(b) == 0 {
		return nil, rest.Fail(http.StatusNotFound, "unknown", "there is no picture")
	}
	w.Header().Set("Content-Type", http.DetectContentType(b))
	w.Header().Set("Cache-Control", "private, no-cache")
	w.Header().Set("ETag", fmt.Sprintf(`"%x"`, sha256.Sum256(b)))
	http.ServeContent(w, q, "", time.Time{}, bytes.NewReader(b))
	return nil, nil
}

// picture loads one, or takes the copy of it. If the other server doesn't answer, it's asked
// again the next time, but not if it has no picture there. ports are those of the container
// itself on this server, where it may have its own picture.
func (s *Server) picture(ctx context.Context, at string, ports []int) ([]byte, string) {
	dir := filepath.Join(s.Docker.Run, "icons")
	f := filepath.Join(dir, fmt.Sprintf("%x", sha256.Sum256([]byte(at))))
	if b, err := os.ReadFile(f); err == nil {
		if len(b) == 0 {
			w, _ := os.ReadFile(f + ".why")
			return nil, cmp.Or(string(w), "there is no picture at "+at)
		}
		return b, ""
	}
	ctx, end := context.WithTimeout(ctx, 10*time.Second)
	defer end()
	r, err := http.NewRequestWithContext(ctx, "GET", at, nil)
	if err != nil {
		return nil, at + " isn't an address"
	}
	a, err := s.pictureClient(ports).Do(r)
	if errors.Is(err, errHome) {
		return nil, "the server only loads pictures from the internet, or from the container's own port on this server. For one from elsewhere at home, save it and upload it"
	}
	if err != nil {
		return nil, at + " can't be reached now"
	}
	defer a.Body.Close()
	b, err := io.ReadAll(io.LimitReader(a.Body, 2<<20))
	if err != nil || a.StatusCode >= 500 || a.StatusCode == http.StatusTooManyRequests {
		return nil, at + " can't be reached now"
	}
	why := ""
	switch kind := http.DetectContentType(b); {
	case a.StatusCode != http.StatusOK:
		b, why = nil, "there is no picture at "+at
	case drawing(b, a.Header.Get("Content-Type")):
		b, why = nil, "the picture is a drawing (SVG), which the server doesn't convert. Save it and upload it here: it's turned into a PNG then"
	case !slices.Contains(pictures, kind):
		b, why = nil, "there is no picture at "+at
	}
	os.MkdirAll(dir, 0o700)
	if why != "" {
		os.WriteFile(f+".why", []byte(why), 0o600)
	}
	if os.WriteFile(f+".new", b, 0o600) == nil {
		os.Rename(f+".new", f)
	}
	return b, why
}

// drawing says whether a file is an SVG drawing.
func drawing(b []byte, kind string) bool {
	return strings.Contains(kind, "svg") || bytes.Contains(b[:min(len(b), 1024)], []byte("<svg"))
}
