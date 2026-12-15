package manage

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"testing"

	"arrayinspect/internal/users"
)

func TestFaces(t *testing.T) {
	saves := 0
	var bad error
	f := Faces{t.TempDir() + "/pictures", func() error { saves++; return bad }}
	p := image.NewNRGBA(image.Rect(0, 0, 900, 600))
	for y := range 600 {
		for x := range 900 {
			if x >= 150 && x < 750 { // the middle is red, and the rest can be seen through
				p.SetNRGBA(x, y, color.NRGBA{200, 10, 10, 255})
			}
		}
	}
	var b bytes.Buffer
	png.Encode(&b, p)
	b.WriteString("<script>something else</script>")
	if err := f.Set(1000, b.Bytes()); err != nil || saves != 1 {
		t.Fatal(err, saves)
	}
	got, _ := os.ReadFile(f.file(1000))
	q, err := jpeg.Decode(bytes.NewReader(got))
	if err != nil || q.Bounds().Dx() != faceSide || q.Bounds().Dy() != faceSide || len(got) > faceKept || bytes.Contains(got, []byte("script")) {
		t.Fatal(err, len(got))
	}
	for _, x := range []int{2, 128, 253} {
		if r, g, _, _ := q.At(x, 128).RGBA(); r>>8 < 180 || g>>8 > 40 {
			t.Errorf("at %d: %d %d", x, r>>8, g>>8)
		}
	}
	first := f.Stamp(1000)
	for _, x := range []string{"", "<svg xmlns='http://www.w3.org/2000/svg'/>", "GIF89a"} {
		if f.Set(1000, []byte(x)) == nil {
			t.Errorf("%q was taken", x)
		}
	}
	// A small file that says it's huge.
	huge := append([]byte{}, b.Bytes()...)
	copy(huge[16:24], []byte{0, 0, 0x4e, 0x20, 0, 0, 0x4e, 0x20})
	if f.Set(1000, huge) == nil {
		t.Error("a huge one was taken")
	}
	bad = errors.New("no stick")
	if f.Set(1000, nil) == nil || f.Stamp(1000) != first || f.Set(1001, b.Bytes()) == nil || f.Stamp(1001) != "" {
		t.Error("it changed without a stick")
	}
	bad = nil
	f.Set(1002, b.Bytes())
	f.Only([]users.User{{Name: "anna", Number: 1000}})
	if f.Stamp(1000) != first || f.Stamp(1002) != "" {
		t.Error("the wrong one was removed")
	}
	if err := f.Set(1000, nil); err != nil || f.Stamp(1000) != "" {
		t.Error(err)
	}
}
