package docker

import (
	"bytes"
	"strings"
	"testing"
)

func frame(kind byte, s string) []byte {
	n := len(s)
	return append([]byte{kind, 0, 0, 0, byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)}, s...)
}

func TestPlainMarks(t *testing.T) {
	var in []byte
	for _, f := range []struct {
		k byte
		s string
	}{{1, "t1 out\n"}, {2, "t2 err one\nt3 err "}, {2, "two\n"}, {1, "t4 out\n"}, {2, "t5 a\nt6 b\n"}} {
		in = append(in, frame(f.k, f.s)...)
	}
	for _, mark := range []bool{false, true} {
		var out strings.Builder
		if err := plain(&out, bytes.NewReader(in), mark); err != nil {
			t.Fatal(err)
		}
		want := "t1 out\nt2 err one\nt3 err two\nt4 out\nt5 a\nt6 b\n"
		if mark {
			want = "t1 out\n\x1et2 err one\n\x1et3 err two\nt4 out\n\x1et5 a\n\x1et6 b\n"
		}
		if out.String() != want {
			t.Errorf("mark %v: %q", mark, out.String())
		}
	}
}
