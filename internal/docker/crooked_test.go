package docker

import "testing"

func TestCrooked(t *testing.T) {
	for in, want := range map[string]int{
		"services:\n  a:\n    image: x\n   ports: [1]\n":                                              4,
		"services:\n  a:\n    image: x\n    ports:\n    - 1\n    - 2\n  b:\n    image: y\n":           0,
		"services:\n  a:\n    command: |\n      one\n     two\n    image: x\n":                        0,
		"a:\n  - b: 1\n    c: 2\n  - b: 3\nd: 1\n":                                                    0,
		"a:\n  - b: 1\n   c: 2\n":                                                                     3,
		"services:\n\n  # a note\n  a:\n      image: x\n      labels:\n        x: y\n    ports: []\n": 8,
	} {
		if got := crooked(in); got != want {
			t.Errorf("%q: %d, not %d", in, got, want)
		}
	}
}
