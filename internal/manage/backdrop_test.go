package manage

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"
)

func TestBacked(t *testing.T) {
	p := image.NewRGBA(image.Rect(0, 0, 3200, 1600)) // noise is the hardest to keep small
	for i := range p.Pix {
		p.Pix[i] = byte(rand.Uint32())
		if i%4 == 3 {
			p.Pix[i] = 255
		}
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, p, nil); err != nil {
		t.Fatal(err)
	}
	out, err := backed(b.Bytes())
	if err != nil || len(out) > backKept {
		t.Fatal(err, len(out))
	}
	c, kind, err := image.DecodeConfig(bytes.NewReader(out))
	if err != nil || kind != "jpeg" || c.Width > backSide || c.Width < 2*c.Height-2 || c.Width > 2*c.Height+2 {
		t.Error(err, kind, c)
	}
	small := image.NewRGBA(image.Rect(0, 0, 20, 10))
	small.SetRGBA(0, 0, color.RGBA{255, 0, 0, 255})
	b.Reset()
	png.Encode(&b, small)
	if out, err = backed(b.Bytes()); err != nil {
		t.Fatal(err)
	}
	if c, _, _ = image.DecodeConfig(bytes.NewReader(out)); c.Width != 20 || c.Height != 10 {
		t.Error("it isn't made larger", c)
	}
	for _, x := range []string{"", "no picture", "<svg xmlns='http://www.w3.org/2000/svg'/>"} {
		if _, err := backed([]byte(x)); err == nil {
			t.Error(x)
		}
	}
}

func TestBackdrop(t *testing.T) {
	f, fine := backdrop(filepath.Join(t.TempDir(), "x.jpg")), func() error { return nil }
	if f.stamp() != "" {
		t.Error("there is none")
	}
	if err := f.set([]byte("one"), fine); err != nil || f.stamp() == "" {
		t.Fatal(err)
	}
	if err := f.set([]byte("two"), func() error { return errors.New("the stick is full") }); err == nil {
		t.Error("it can't be kept")
	}
	if b, _ := os.ReadFile(string(f)); string(b) != "one" {
		t.Errorf("%s", b)
	}
	if err := f.set(nil, fine); err != nil || f.stamp() != "" {
		t.Error(err)
	}
	if err := f.set(nil, fine); err != nil {
		t.Error(err)
	}
}
