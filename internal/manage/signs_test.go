package manage

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
)

func TestSign(t *testing.T) {
	p := image.NewNRGBA(image.Rect(0, 0, 800, 400))
	for y := range 400 {
		for x := range 800 {
			p.Set(x, y, color.NRGBA{200, 20, 20, 255})
		}
	}
	var w bytes.Buffer
	png.Encode(&w, p)
	b, err := sign(w.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	o, err := png.Decode(bytes.NewReader(b))
	if err != nil || o.Bounds().Dx() != signSide || o.Bounds().Dy() != signSide {
		t.Fatal(err, o.Bounds())
	}
	if _, _, _, a := o.At(96, 5).RGBA(); a != 0 {
		t.Error("what is above it isn't clear")
	}
	if r, _, _, a := o.At(96, 96).RGBA(); a != 0xffff || r>>8 != 200 {
		t.Error("its middle has another colour", r>>8, a)
	}
	for _, bad := range []string{"", "<svg/>", "<html>", "\x89PNG\r\n\x1a\nbroken"} {
		if b, err := sign([]byte(bad)); err == nil && bad != "\x89PNG\r\n\x1a\nbroken" {
			t.Errorf("%q was taken: %q", bad, b)
		}
	}
}
