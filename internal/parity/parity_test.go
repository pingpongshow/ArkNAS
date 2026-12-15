package parity

import (
	"bytes"
	"math/rand"
	"testing"
)

const blk = 4096

// build makes data disks of the given sizes (in blocks) plus both parities.
func build(sizes ...int) (data [][]byte, p, q []byte) {
	r := rand.New(rand.NewSource(7))
	big := 0
	for _, s := range sizes {
		d := make([]byte, s*blk)
		r.Read(d)
		data = append(data, d)
		big = max(big, len(d))
	}
	pad := make([][]byte, len(data))
	for i, d := range data {
		pad[i] = append(append([]byte(nil), d...), make([]byte, big-len(d))...)
	}
	p, q = Compute(pad, big)
	return
}

func cols(data [][]byte) (c []Column) {
	for i, d := range data {
		c = append(c, Column{Name: "disk", Index: i, Bytes: int64(len(d)), R: bytes.NewReader(d)})
	}
	return
}

func run(t *testing.T, data [][]byte, p, q []byte) (Result, Verdict) {
	t.Helper()
	pc := &Column{Name: "p", Bytes: int64(len(p)), R: bytes.NewReader(p)}
	qc := &Column{Name: "q", Bytes: int64(len(q)), R: bytes.NewReader(q)}
	r, err := Check(cols(data), pc, qc, 400, blk, nil)
	if err != nil {
		t.Fatal(err)
	}
	v, _ := r.Judge()
	return r, v
}

func TestGood(t *testing.T) {
	d, p, q := build(900, 500, 300)
	if r, v := run(t, d, p, q); v != Proven {
		t.Fatalf("%+v", r)
	}
}

// Known values: Q of a single byte at index z is g^z times the byte.
func TestKnownQ(t *testing.T) {
	_, q := Compute([][]byte{nil, nil, nil, nil, nil, nil, nil, nil, {1}}, 1)
	if q[0] != 0x1d { // 2^8 in this field
		t.Fatalf("q = %#x", q[0])
	}
}

func TestOneSectorOffset(t *testing.T) {
	d, p, q := build(900, 500, 300)
	d[1] = append(d[1][512:], make([]byte, 512)...)
	if r, v := run(t, d, p, q); v != Wrong {
		t.Fatalf("%+v", r)
	}
}

func TestSwappedOrder(t *testing.T) {
	d, p, q := build(900, 500, 300)
	d[0], d[1] = d[1], d[0]
	r, v := run(t, d, p, q)
	if v != Wrong || r.PBad != 0 || r.QBad == 0 {
		t.Fatalf("%+v", r)
	}
}

// A disk that really is larger than recorded must be caught at its end.
func TestWrongSize(t *testing.T) {
	d, p, q := build(900, 500, 300)
	d[2] = d[2][:len(d[2])-blk]
	if r, v := run(t, d, p, q); v == Proven {
		t.Fatalf("%+v", r)
	}
}

func TestStaleParity(t *testing.T) {
	d, p, q := build(900, 500, 300)
	p[0] ^= 1
	if r, v := run(t, d, p, q); v != Stale {
		t.Fatalf("%+v", r)
	}
}

func TestEmptyProvesLittle(t *testing.T) {
	d := [][]byte{make([]byte, 900*blk), make([]byte, 500*blk)}
	if r, v := run(t, d, make([]byte, 900*blk), make([]byte, 900*blk)); v != TooFew {
		t.Fatalf("%+v", r)
	}
}
