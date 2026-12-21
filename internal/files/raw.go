package files

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/jpeg"
	"io"
	"slices"
	"strings"
)

// Photos as cameras save them, before they're developed. Each one has a JPEG picture in it that
// the camera made, and that one is shown.
var rawEnds = " .cr2 .cr3 .nef .nrw .arw .srf .sr2 .dng .orf .rw2 .raf .pef .srw .x3f .3fr .iiq .erf .kdc .mrw "

// IsRaw says whether a name is that of such a photo.
func IsRaw(name string) bool {
	i := strings.LastIndexByte(name, '.')
	return i > 0 && strings.Contains(rawEnds, " "+strings.ToLower(name[i:])+" ")
}

const rawPreviewMost = 40 << 20

type span struct{ at, n int64 }

// rawPreview finds the largest JPEG picture in a photo from a camera, and how the camera was held.
func rawPreview(f io.ReaderAt, size int64) ([]byte, int) {
	head := make([]byte, 128)
	if n, _ := f.ReadAt(head, 0); n < 16 {
		return nil, 0
	}
	var spans []span
	way := 0
	switch {
	case bytes.HasPrefix(head, []byte("FUJIFILMCCD-RAW")) && len(head) >= 92:
		spans = append(spans, span{int64(binary.BigEndian.Uint32(head[84:])), int64(binary.BigEndian.Uint32(head[88:]))})
	case head[0] == 'I' && head[1] == 'I' || head[0] == 'M' && head[1] == 'M':
		spans, way = tiffSpans(f, size, head)
	}
	slices.SortFunc(spans, func(a, b span) int { return int(b.n - a.n) })
	for _, s := range spans {
		if s.n < 100 || s.n > rawPreviewMost || s.at <= 0 || s.at+s.n > size {
			continue
		}
		b := make([]byte, s.n)
		if _, err := f.ReadAt(b, s.at); err != nil || b[0] != 0xff || b[1] != 0xd8 {
			continue
		}
		if c, err := jpeg.DecodeConfig(bytes.NewReader(b)); err == nil && c.Width > 0 && c.Height > 0 && c.Width <= smallDots/c.Height {
			return b, way
		}
	}
	// Others, such as CR3, keep it in boxes. It's looked for in the beginning.
	b := make([]byte, min(size, 16<<20))
	n, _ := f.ReadAt(b, 0)
	b = b[:n]
	var best []byte
	bestDots := 0
	for i := 0; i+3 < len(b); i++ {
		j := bytes.Index(b[i:], []byte{0xff, 0xd8, 0xff})
		if j < 0 {
			break
		}
		i += j
		c, err := jpeg.DecodeConfig(bytes.NewReader(b[i:]))
		if err == nil && c.Width*c.Height > bestDots && c.Width <= smallDots/max(1, c.Height) {
			best, bestDots = b[i:], c.Width*c.Height
		}
	}
	return best, 0
}

// tiffSpans reads the folders of a TIFF file: where its JPEG pictures are, and how it was held.
func tiffSpans(f io.ReaderAt, size int64, head []byte) ([]span, int) {
	var o binary.ByteOrder = binary.LittleEndian
	if head[0] == 'M' {
		o = binary.BigEndian
	}
	var spans []span
	way := 0
	seen := map[int64]bool{}
	queue := []int64{int64(o.Uint32(head[4:]))}
	value := func(typ uint16, b []byte) int64 {
		if typ == 3 {
			return int64(o.Uint16(b))
		}
		return int64(o.Uint32(b))
	}
	for k := 0; len(queue) > 0 && k < 64; k++ {
		at := queue[0]
		queue = queue[1:]
		if at < 8 || at >= size || seen[at] {
			continue
		}
		seen[at] = true
		c := make([]byte, 2)
		if _, err := f.ReadAt(c, at); err != nil {
			continue
		}
		count := int(o.Uint16(c))
		if count == 0 || count > 1000 {
			continue
		}
		e := make([]byte, 12*count+4)
		if n, _ := f.ReadAt(e, at+2); n < 12*count {
			continue
		}
		var jpegAt, jpegN, strip, strips, compression int64
		for i := range count {
			x := e[12*i : 12*i+12]
			tag, typ, n := o.Uint16(x), o.Uint16(x[2:]), o.Uint32(x[4:])
			v := value(typ, x[8:])
			switch tag {
			case 0x103:
				compression = v
			case 0x111:
				if n == 1 {
					strip = v
				}
			case 0x117:
				if n == 1 {
					strips = v
				}
			case 0x112:
				if k == 0 && v >= 1 && v <= 8 {
					way = int(v)
				}
			case 0x201:
				jpegAt = v
			case 0x202:
				jpegN = v
			case 0x2e: // Panasonic keeps it so
				spans = append(spans, span{int64(o.Uint32(x[8:])), int64(n)})
			case 0x14a, 0x8769: // more folders
				if n == 1 {
					queue = append(queue, v)
				} else if n < 16 {
					b := make([]byte, 4*n)
					if _, err := f.ReadAt(b, int64(o.Uint32(x[8:]))); err == nil {
						for j := range n {
							queue = append(queue, int64(o.Uint32(b[4*j:])))
						}
					}
				}
			}
		}
		if jpegAt > 0 && jpegN > 0 {
			spans = append(spans, span{jpegAt, jpegN})
		}
		if strip > 0 && strips > 0 && (compression == 6 || compression == 7) {
			spans = append(spans, span{strip, strips})
		}
		if next := int64(o.Uint32(e[12*count:])); next > 0 {
			queue = append(queue, next)
		}
	}
	return spans, way
}

// decodeAny reads the kinds of pictures that the image package knows of.
func decodeAny(r io.Reader) (image.Image, error) {
	p, _, err := image.Decode(r)
	return p, err
}
