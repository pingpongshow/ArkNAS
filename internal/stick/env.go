package stick

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// The boot menu (GRUB) keeps its state in a 1,024-byte file it can write itself.
const (
	EnvPath = "boot/grub/grubenv"
	EnvSize = 1024
	envHead = "# GRUB Environment Block\n"
)

// ParseEnv reads a boot state block.
func ParseEnv(b []byte) (map[string]string, error) {
	if len(b) != EnvSize || !strings.HasPrefix(string(b), envHead) {
		return nil, errors.New("the boot state is damaged")
	}
	m := map[string]string{}
	for _, l := range strings.Split(string(b[len(envHead):]), "\n") {
		if strings.HasPrefix(l, "#") {
			continue // a note or padding
		}
		if k, v, ok := strings.Cut(l, "="); ok {
			m[k] = v
		}
	}
	return m, nil
}

// FormatEnv writes a boot state block. All values must fit in the first 512
// bytes: a drive writes those in one go, so a power cut leaves the old state or
// the new one, never a mixture.
func FormatEnv(m map[string]string) ([]byte, error) {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	s := envHead
	for _, k := range keys {
		if strings.ContainsAny(k+m[k], "\n\\#=") {
			return nil, fmt.Errorf("%s: not allowed in the boot state", k)
		}
		s += k + "=" + m[k] + "\n"
	}
	if len(s) > 512 {
		return nil, errors.New("the boot state is too long")
	}
	return []byte(s + strings.Repeat("#", EnvSize-len(s))), nil
}

// Boot is which of the two system copies starts next.
//
//	Good  the copy known to work
//	Next  a new copy on trial, or empty
//	Tries how many more times the trial copy may start before it is given up
//	Bad   the copy that last failed its trial, or empty
type Boot struct {
	Good, Next, Bad string
	Tries           int
}

func Other(slot string) string {
	if slot == "a" {
		return "b"
	}
	return "a"
}

func validSlot(s string) bool { return s == "a" || s == "b" }

// BootFrom reads the state, treating anything unreadable as "start copy a".
func BootFrom(m map[string]string) Boot {
	b := Boot{Good: m["good"], Next: m["next"], Bad: m["bad"]}
	b.Tries, _ = strconv.Atoi(m["tries"])
	if !validSlot(b.Good) {
		b.Good = "a"
	}
	if !validSlot(b.Next) || b.Next == b.Good || b.Tries < 0 || b.Tries > 3 {
		b.Next, b.Tries = "", 0
	}
	if !validSlot(b.Bad) {
		b.Bad = ""
	}
	return b
}

func (b Boot) Env() map[string]string {
	return map[string]string{"good": b.Good, "next": b.Next, "bad": b.Bad, "tries": strconv.Itoa(b.Tries)}
}

// Trial starts the other copy next, up to three times.
func (b Boot) Trial(slot string) (Boot, error) {
	if !validSlot(slot) || slot == b.Good {
		return b, errors.New("only the spare copy can be put on trial")
	}
	return Boot{Good: b.Good, Next: slot, Tries: 3}, nil
}

// Confirm makes the running copy the known good one.
func (b Boot) Confirm(running string) Boot {
	if b.Next == running {
		return Boot{Good: running}
	}
	return b
}
