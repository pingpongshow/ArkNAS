package fsprobe

import (
	"bytes"
	"errors"
	"fmt"
	"io"
)

// ZFSLabel is what one pool device says about itself and its pool.
type ZFSLabel struct {
	Pool       string
	PoolGUID   uint64
	GUID       uint64 // this device
	TopGUID    uint64
	State      uint64
	Txg        uint64
	HostID     uint64
	Host       string // private
	VdevCount  uint64 // top-level groups in the pool
	Tree       Vdev   // the group this device belongs to
	Features   []string
	GoodLabels int
	Role       string // "", "spare" or "cache"
}

type Vdev struct {
	Type     string
	GUID     uint64
	Parity   uint64
	IsLog    bool
	Asize    uint64 // its size, and the size of the parts that it uses as a power of two
	Shift    uint64
	Children []Vdev
}

// Leaves lists every device in the group.
func (v Vdev) Leaves() []uint64 {
	if len(v.Children) == 0 {
		return []uint64{v.GUID}
	}
	var out []uint64
	for _, c := range v.Children {
		out = append(out, c.Leaves()...)
	}
	return out
}

const (
	labelSize = 256 << 10
	nvOffset  = 16 << 10
	nvSize    = 112 << 10
)

// readZFS reads all four labels and returns the newest good one. It returns nil
// when there is no label at all.
func readZFS(r io.ReaderAt, size int64) (*ZFSLabel, error) {
	end := size / labelSize * labelSize
	if end < 4*labelSize {
		return nil, nil
	}
	var best *ZFSLabel
	var lastErr error
	good := 0
	for _, o := range []int64{0, labelSize, end - 2*labelSize, end - labelSize} {
		b := make([]byte, nvSize)
		if _, err := r.ReadAt(b, o+nvOffset); err != nil {
			return nil, err
		}
		// XDR encoding marker, then version 0 and the unique-name flag.
		if b[0] != 1 || !bytes.Equal(b[4:12], []byte{0, 0, 0, 0, 0, 0, 0, 1}) {
			continue
		}
		nv, err := parseNV(b)
		if err != nil {
			lastErr = err
			continue
		}
		l := fromNV(nv)
		if l == nil {
			lastErr = errors.New("a ZFS label is incomplete")
			continue
		}
		good++
		if best == nil || l.Txg > best.Txg {
			best = l
		}
	}
	if best == nil {
		return nil, lastErr
	}
	best.GoodLabels = good
	return best, nil
}

type nvlist map[string]any

func (n nvlist) u(k string) uint64 { v, _ := n[k].(uint64); return v }
func (n nvlist) s(k string) string { v, _ := n[k].(string); return v }

func fromNV(n nvlist) *ZFSLabel {
	l := &ZFSLabel{Pool: n.s("name"), PoolGUID: n.u("pool_guid"), GUID: n.u("guid"), TopGUID: n.u("top_guid"),
		State: n.u("state"), Txg: n.u("txg"), HostID: n.u("hostid"), Host: n.s("hostname"), VdevCount: n.u("vdev_children")}
	if l.State == 3 { // spares and cache devices carry only a short label
		l.Role = "spare"
	} else if l.State == 4 {
		l.Role = "cache"
	} else if l.PoolGUID == 0 || l.GUID == 0 {
		return nil
	}
	if t, ok := n["vdev_tree"].(nvlist); ok {
		l.Tree = vdev(t)
	}
	if f, ok := n["features_for_read"].(nvlist); ok {
		for k := range f {
			l.Features = append(l.Features, k)
		}
	}
	return l
}

func vdev(n nvlist) Vdev {
	v := Vdev{Type: n.s("type"), GUID: n.u("guid"), Parity: n.u("nparity"), IsLog: n.u("is_log") != 0, Asize: n.u("asize"), Shift: n.u("metaslab_shift")}
	if c, ok := n["children"].([]nvlist); ok {
		for _, x := range c {
			v.Children = append(v.Children, vdev(x))
		}
	}
	return v
}

var errNV = errors.New("a ZFS label is damaged")

type nvReader struct {
	b     []byte
	depth int
}

func (r *nvReader) u32() (uint32, error) {
	if len(r.b) < 4 {
		return 0, errNV
	}
	v := be.Uint32(r.b)
	r.b = r.b[4:]
	return v, nil
}

func (r *nvReader) str() (string, error) {
	n, err := r.u32()
	if err != nil || int64(n) > int64(len(r.b)) {
		return "", errNV
	}
	pad := (int(n) + 3) &^ 3
	if pad > len(r.b) {
		return "", errNV
	}
	s := string(r.b[:n])
	r.b = r.b[pad:]
	return s, nil
}

func parseNV(b []byte) (nvlist, error) {
	r := &nvReader{b: b[4:]}
	return r.list()
}

// list decodes the XDR form of an nvlist: version, flags, then pairs. Each pair
// starts with its encoded size; a zero size ends the list.
func (r *nvReader) list() (nvlist, error) {
	if r.depth++; r.depth > 16 {
		return nil, errNV
	}
	defer func() { r.depth-- }()
	if len(r.b) < 8 {
		return nil, errNV
	}
	r.b = r.b[8:]
	out := nvlist{}
	for {
		start := len(r.b)
		size, err := r.u32()
		if err != nil {
			return nil, err
		}
		if _, err := r.u32(); err != nil {
			return nil, err
		}
		if size == 0 {
			return out, nil
		}
		if int64(size) > int64(start) || size < 20 {
			return nil, errNV
		}
		after := r.b[int(size)-8:]
		name, err := r.str()
		if err != nil {
			return nil, err
		}
		typ, err := r.u32()
		if err != nil {
			return nil, err
		}
		count, err := r.u32()
		if err != nil {
			return nil, err
		}
		switch typ {
		case 1: // a flag with no value
			out[name] = true
		case 8:
			if len(r.b) < 8 {
				return nil, errNV
			}
			out[name] = be.Uint64(r.b)
		case 9:
			s, err := r.str()
			if err != nil {
				return nil, err
			}
			out[name] = s
		case 19:
			l, err := r.list()
			if err != nil {
				return nil, fmt.Errorf("%w (%s)", err, name)
			}
			out[name] = l
		case 20:
			if count > 1024 {
				return nil, errNV
			}
			var ls []nvlist
			for i := uint32(0); i < count; i++ {
				l, err := r.list()
				if err != nil {
					return nil, err
				}
				ls = append(ls, l)
			}
			out[name] = ls
		}
		r.b = after
	}
}
