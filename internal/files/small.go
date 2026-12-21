package files

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"sync"

	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"
)

// Small pictures are only made when somebody looks at them, and only kept in memory.
const (
	smallSide = 320
	largeSide = 1600
	smallRoom = 24 << 20
	smallDots = 60 << 20 // larger pictures would need too much memory
)

type thumbs struct {
	mu    sync.Mutex
	one   sync.Mutex // only one is made at a time
	have  map[string][]byte
	order []string // the one that was used last is at the end
	bytes int
}

func (t *thumbs) get(key string) []byte {
	t.mu.Lock()
	defer t.mu.Unlock()
	b := t.have[key]
	if b != nil {
		t.drop(key)
		t.order = append(t.order, key)
	}
	return b
}

func (t *thumbs) drop(key string) {
	for i, k := range t.order {
		if k == key {
			t.order = append(t.order[:i], t.order[i+1:]...)
			return
		}
	}
}

func (t *thumbs) put(key string, b []byte) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.have == nil {
		t.have = map[string][]byte{}
	}
	if t.have[key] != nil {
		return
	}
	t.have[key], t.order, t.bytes = b, append(t.order, key), t.bytes+len(b)
	for t.bytes > smallRoom {
		old := t.order[0]
		t.bytes -= len(t.have[old])
		delete(t.have, old)
		t.order = t.order[1:]
	}
}

// Small gives a small picture of a picture, as JPEG. Its longer side has so many dots: 320, or
// 1600 for one to look at, of the kinds that browsers don't show themselves.
func (m *Manager) Small(ctx context.Context, p string, side int) ([]byte, error) {
	if side != smallSide && side != largeSide {
		side = smallSide
	}
	f, err := m.Open(ctx, p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	key := fmt.Sprintf("%s %d %d %d", p, f.Size, f.Time.UnixNano(), side)
	if b := m.small.get(key); b != nil {
		return b, nil
	}
	m.small.one.Lock()
	defer m.small.one.Unlock()
	if ctx.Err() != nil { // the page went on meanwhile
		return nil, context.Cause(ctx)
	}
	var b []byte
	if IsRaw(p) {
		inner, way := rawPreview(f.File, f.Size)
		if inner == nil {
			return nil, errPicture
		}
		b, err = shrink(bytes.NewReader(inner), way, side)
	} else {
		b, err = shrink(f, 0, side)
	}
	if err != nil {
		return nil, err
	}
	m.small.put(key, b)
	return b, nil
}

var errPicture = errors.New("a small picture of this can't be made")

// shrink makes it smaller. “way” is how the camera was held, if the picture doesn't say it.
func shrink(f io.ReadSeeker, way, side int) ([]byte, error) {
	head := make([]byte, 64<<10)
	n, _ := io.ReadFull(f, head)
	head = head[:n]
	c, kind, err := image.DecodeConfig(bytes.NewReader(head))
	if err != nil { // a long description of the camera can be before it
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return nil, err
		}
		if c, kind, err = image.DecodeConfig(bufio.NewReader(f)); err != nil {
			return nil, errPicture
		}
	}
	if c.Width < 1 || c.Height < 1 || c.Width > smallDots/c.Height || kind != "jpeg" && c.Width > smallDots/3/c.Height {
		return nil, errPicture
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	var from image.Image
	switch r := bufio.NewReaderSize(f, 256<<10); kind {
	case "jpeg":
		from, err = jpeg.Decode(r)
	case "png":
		from, err = png.Decode(r)
	case "gif":
		from, err = gif.Decode(r)
	case "webp", "bmp", "tiff":
		from, err = decodeAny(r)
	default:
		err = errPicture
	}
	if err != nil {
		return nil, errPicture
	}
	var out bytes.Buffer
	if w := turn(head); w > 1 || way == 0 {
		way = w
	}
	err = jpeg.Encode(&out, turned(scaled(from, side), way), &jpeg.Options{Quality: 78})
	return out.Bytes(), err
}

// scaled makes it fit into a square. Each dot is the middle of a few from the same place.
func scaled(from image.Image, side int) *image.RGBA {
	b := from.Bounds()
	w, h := b.Dx(), b.Dy()
	if w > side || h > side {
		if w >= h {
			w, h = side, max(1, h*side/w)
		} else {
			w, h = max(1, w*side/h), side
		}
	}
	to := image.NewRGBA(image.Rect(0, 0, w, h))
	const n = 4
	for y := range h {
		for x := range w {
			var r, g, bl uint32
			for i := range n * n {
				px := b.Min.X + ((2*(x*n+i%n)+1)*b.Dx())/(2*n*w)
				py := b.Min.Y + ((2*(y*n+i/n)+1)*b.Dy())/(2*n*h)
				cr, cg, cb, ca := from.At(px, py).RGBA()
				light := 0xffff - ca // what can be seen through becomes light
				r, g, bl = r+(cr+light)>>8, g+(cg+light)>>8, bl+(cb+light)>>8
			}
			to.SetRGBA(x, y, color.RGBA{uint8(r / (n * n)), uint8(g / (n * n)), uint8(bl / (n * n)), 255})
		}
	}
	return to
}

// turn is how the camera was held, as a JPEG file says it: 1 is upright.
func turn(b []byte) int {
	if len(b) < 4 || b[0] != 0xff || b[1] != 0xd8 {
		return 1
	}
	for i := 2; i+4 < len(b) && b[i] == 0xff; {
		n := int(binary.BigEndian.Uint16(b[i+2:]))
		if b[i+1] != 0xe1 {
			if b[i+1] == 0xda || n < 2 {
				return 1
			}
			i += 2 + n
			continue
		}
		x := b[i+4 : min(len(b), i+2+n)]
		if !bytes.HasPrefix(x, []byte("Exif\x00\x00")) || len(x) < 14 {
			i += 2 + n
			continue
		}
		x = x[6:]
		var o binary.ByteOrder = binary.BigEndian
		if x[0] == 'I' {
			o = binary.LittleEndian
		}
		at := int(o.Uint32(x[4:]))
		if at < 8 || at+2 > len(x) {
			return 1
		}
		for k := range int(o.Uint16(x[at:])) {
			e := at + 2 + 12*k
			if e+12 > len(x) {
				return 1
			}
			if o.Uint16(x[e:]) == 0x112 {
				if v := int(o.Uint16(x[e+8:])); v >= 1 && v <= 8 {
					return v
				}
			}
		}
		return 1
	}
	return 1
}

func turned(p *image.RGBA, way int) *image.RGBA {
	if way < 2 {
		return p
	}
	w, h := p.Rect.Dx(), p.Rect.Dy()
	nw, nh := w, h
	if way > 4 {
		nw, nh = h, w
	}
	to := image.NewRGBA(image.Rect(0, 0, nw, nh))
	for y := range h {
		for x := range w {
			nx, ny := x, y
			switch way {
			case 2:
				nx = w - 1 - x
			case 3:
				nx, ny = w-1-x, h-1-y
			case 4:
				ny = h - 1 - y
			case 5:
				nx, ny = y, x
			case 6:
				nx, ny = h-1-y, x
			case 7:
				nx, ny = h-1-y, w-1-x
			case 8:
				nx, ny = y, w-1-x
			}
			to.SetRGBA(nx, ny, p.RGBAAt(x, y))
		}
	}
	return to
}
