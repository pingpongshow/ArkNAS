package vm

import (
	"bytes"
	"encoding/binary"
	"errors"
)

// The firmware (UEFI) of a machine keeps its settings in a file: from which disk it starts,
// and what its system noted there. Unraid's usual firmware has a smaller file than ours, so
// the settings have to be moved to one of our size. The format is that of EDK II: a volume
// header, a header of the store, and then one variable after another.

const (
	storeHead = 28
	varHead   = 60
	begins    = 0x55aa
	added     = 0x3f // and 0x3e while a newer one is being written
)

var errVars = errors.New("the file with the firmware's settings has an unknown format")

// store finds the variables in a file.
func store(b []byte) (from, to int, err error) {
	if len(b) < 72 || string(b[40:44]) != "_FVH" {
		return 0, 0, errVars
	}
	h := int(binary.LittleEndian.Uint16(b[48:]))
	if h+storeHead > len(b) || b[h+20] != 0x5a || b[h+21] != 0xfe { // formatted, and healthy
		return 0, 0, errVars
	}
	size := int(binary.LittleEndian.Uint32(b[h+16:]))
	if size < storeHead || h+size > len(b) {
		return 0, 0, errVars
	}
	return h + storeHead, h + size, nil
}

func pad(n int) int { return (n + 3) &^ 3 }

// each calls f for every variable that counts, and returns where the free room begins.
func each(b []byte, from, to int, f func(v []byte)) (int, error) {
	at := pad(from)
	for at+varHead <= to && binary.LittleEndian.Uint16(b[at:]) == begins {
		name, data := binary.LittleEndian.Uint32(b[at+36:]), binary.LittleEndian.Uint32(b[at+40:])
		if name > 1<<16 || data > 1<<20 || at+varHead+int(name+data) > to {
			return 0, errVars
		}
		n := varHead + int(name+data)
		if s := b[at+2]; s == added || s == added-1 {
			f(b[at : at+n])
		}
		at = pad(at + n)
	}
	if at < to && b[at] != 0xff {
		return 0, errVars
	}
	return at, nil
}

// key is what makes a variable different from others: whose it is, and its name.
func key(v []byte) string {
	n := binary.LittleEndian.Uint32(v[36:])
	return string(v[44 : varHead+int(n)])
}

// convert puts the settings of one file into an empty one, which may have another size.
func convert(old, empty []byte) ([]byte, error) {
	if len(old) == len(empty) {
		if _, _, err := store(old); err != nil {
			return nil, err
		}
		return old, nil
	}
	a, z, err := store(old)
	if err != nil {
		return nil, err
	}
	out := bytes.Clone(empty)
	from, to, err := store(out)
	if err != nil {
		return nil, err
	}
	have := map[string]bool{}
	at, err := each(out, from, to, func(v []byte) { have[key(v)] = true })
	if err != nil {
		return nil, err
	}
	last := map[string][]byte{} // if the power failed while one was written, there are two
	var order []string
	if _, err := each(old, a, z, func(v []byte) {
		k := key(v)
		if last[k] == nil {
			order = append(order, k)
		}
		if last[k] == nil || v[2] == added {
			last[k] = v
		}
	}); err != nil {
		return nil, err
	}
	for _, k := range order {
		if have[k] {
			continue
		}
		v := bytes.Clone(last[k])
		v[2] = added
		if at+len(v) > to {
			return nil, errors.New("the firmware's settings don't fit")
		}
		copy(out[at:], v)
		at = pad(at + len(v))
	}
	return out, nil
}
