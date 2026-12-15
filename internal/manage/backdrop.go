package manage

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"

	"arrayinspect/internal/rest"
)

const (
	backFile = 12 << 20
	backSide = 2560
	backKept = 450 << 10 // all settings together have to fit on the stick
)

// backdrop is the file with the picture behind the home page.
type backdrop string

func (s *Server) backdrop() backdrop {
	return backdrop(filepath.Join(s.Config, "home-background.jpg"))
}

func (f backdrop) stamp() string {
	x, err := os.Stat(string(f))
	if err != nil {
		return ""
	}
	h := sha256.Sum256([]byte(fmt.Sprint(x.ModTime().UnixNano(), x.Size())))
	return fmt.Sprintf("%x", h[:6])
}

func (f backdrop) set(b []byte, persist func() error) error {
	at := string(f)
	if b == nil {
		if err := os.Remove(at); err != nil && !os.IsNotExist(err) {
			return err
		}
		return persist()
	}
	old, had := os.ReadFile(at)
	if err := errors.Join(os.WriteFile(at+".new", b, 0o600), os.Rename(at+".new", at)); err != nil {
		return err
	}
	err := persist()
	if err != nil { // it wouldn't be there after a restart
		if had == nil {
			return errors.Join(err, os.WriteFile(at, old, 0o600))
		}
		return errors.Join(err, os.Remove(at))
	}
	return nil
}

// backed draws a picture anew, not larger than screens are, so that nothing else that was in
// the file, such as the place where it was taken, gets any further.
func backed(b []byte) ([]byte, error) {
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
	for side, q := backSide, 84; ; {
		var w bytes.Buffer
		if err := jpeg.Encode(&w, smaller(p, side), &jpeg.Options{Quality: q}); err != nil {
			return nil, err
		}
		if w.Len() <= backKept || side < 600 {
			return w.Bytes(), nil
		}
		if q > 60 {
			q -= 12
		} else {
			side, q = side*3/4, 72
		}
	}
}

// smaller draws a picture whose longer side is at most that long. What shines through is black.
func smaller(p image.Image, side int) image.Image {
	r := p.Bounds()
	w, h := r.Dx(), r.Dy()
	if long := max(w, h); long > side {
		w, h = max(1, w*side/long), max(1, h*side/long)
	}
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		ay, by := y*r.Dy()/h, max(y*r.Dy()/h+1, (y+1)*r.Dy()/h)
		for x := range w {
			ax, bx := x*r.Dx()/w, max(x*r.Dx()/w+1, (x+1)*r.Dx()/w)
			sx, sy := max(1, (bx-ax)/4), max(1, (by-ay)/4)
			var rr, gg, bb, n uint32
			for v := ay; v < by; v += sy {
				for u := ax; u < bx; u += sx {
					r, g, b, _ := p.At(r.Min.X+u, r.Min.Y+v).RGBA()
					rr, gg, bb, n = rr+r>>8, gg+g>>8, bb+b>>8, n+1
				}
			}
			out.SetRGBA(x, y, color.RGBA{uint8(rr / n), uint8(gg / n), uint8(bb / n), 255})
		}
	}
	return out
}
