package recrypt

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
)

// Finish ends a change that only lacks its very last step. cryptsetup encrypts the last
// slot, writes that down, and then removes its notes from the header. After a cut in
// between, cryptsetup 2.7 can't go on: it looks for another slot, finds none, and fails.
// Every byte is encrypted then, so we remove the notes. The partition may be in use, but
// nothing else may be changing its header.
func Finish(d Device, size int64) error {
	b, at := header(d, 0)
	if b == nil {
		return nil
	}
	text, gone, err := settle(b[4096:], size)
	if err != nil || text == nil {
		return err
	}
	// The start of the filesystem was parked at the end, and isn't encrypted there. The
	// filesystem doesn't reach that far yet.
	for _, x := range gone {
		junk := make([]byte, x[1])
		rand.Read(junk)
		if _, err := d.WriteAt(junk, x[0]); err != nil {
			return err
		}
	}
	if err := d.Sync(); err != nil {
		return err
	}
	n := int64(len(b))
	binary.BigEndian.PutUint64(b[16:], binary.BigEndian.Uint64(b[16:])+1)
	clear(b[4096:])
	copy(b[4096:], text)
	// One of the two copies is valid at any moment. The one that was read is the last to go.
	for _, o := range []int64{n - at, at} {
		c := bytes.Clone(b)
		copy(c, "LUKS\xba\xbe")
		if o > 0 {
			copy(c, "SKUL\xba\xbe")
		}
		rand.Read(c[104 : 104+64]) // the salt, another one each time
		binary.BigEndian.PutUint64(c[256:], uint64(o))
		clear(c[448 : 448+64])
		sum := sha256.Sum256(c)
		copy(c[448:], sum[:])
		if _, err := d.WriteAt(c, o); err != nil {
			return err
		}
		if err := d.Sync(); err != nil {
			return err
		}
		back := make([]byte, n)
		if _, err := d.ReadAt(back, o); err != nil {
			return err
		}
		if !bytes.Equal(back, c) {
			return errors.New("what was written to the drive isn't what is read back")
		}
	}
	return nil
}

// settle removes cryptsetup's notes from a header's text. It returns none if there is more to
// do than that, and else also the places (offset and length) that hold the parked start.
func settle(text []byte, size int64) (out []byte, gone [][2]int64, err error) {
	if i := bytes.IndexByte(text, 0); i >= 0 {
		text = text[:i]
	}
	type object = map[string]json.RawMessage
	var all, segments, slots, digests, config, needs object
	for _, x := range []struct {
		from func() json.RawMessage
		to   *object
	}{{func() json.RawMessage { return text }, &all}, {func() json.RawMessage { return all["segments"] }, &segments}, {func() json.RawMessage { return all["keyslots"] }, &slots},
		{func() json.RawMessage { return all["digests"] }, &digests}, {func() json.RawMessage { return all["config"] }, &config}} {
		if json.Unmarshal(x.from(), x.to) != nil {
			return nil, nil, nil
		}
	}
	if json.Unmarshal(config["requirements"], &needs) != nil {
		return nil, nil, nil
	}
	var must []string
	json.Unmarshal(needs["mandatory"], &must)
	left := slices.DeleteFunc(slices.Clone(must), func(x string) bool { return strings.HasPrefix(x, "online-reencrypt") })
	if len(left) == len(must) {
		return nil, nil, nil
	}
	live := ""
	for id, raw := range segments {
		var x segment
		if err := json.Unmarshal(raw, &x); err != nil {
			return nil, nil, err
		}
		o, _ := strconv.ParseInt(x.Offset, 10, 64)
		switch {
		case len(x.Flags) == 0 && x.Type == "crypt" && o == Slot && x.Size == "dynamic" && live == "":
			live = id
		case slices.Contains(x.Flags, "backup-moved-segment"):
			n, err := strconv.ParseInt(x.Size, 10, 64)
			if err != nil || x.Type != "linear" || n != Slot || o != size-Slot {
				return nil, nil, nil
			}
			gone = append(gone, [2]int64{o, n})
			delete(segments, id)
		case slices.Contains(x.Flags, "backup-previous"), slices.Contains(x.Flags, "backup-final"):
			delete(segments, id)
		default: // a slot that isn't done
			return nil, nil, nil
		}
	}
	if live == "" {
		return nil, nil, nil
	}
	for id, raw := range slots {
		var x struct{ Type, Mode string }
		if json.Unmarshal(raw, &x) == nil && x.Type == "reencrypt" {
			if x.Mode != "encrypt" {
				return nil, nil, nil
			}
			delete(slots, id)
		}
	}
	if len(slots) == 0 {
		return nil, nil, nil
	}
	for id, raw := range digests {
		var x object
		var of, over []string
		if json.Unmarshal(raw, &x) != nil || json.Unmarshal(x["keyslots"], &of) != nil || json.Unmarshal(x["segments"], &over) != nil {
			return nil, nil, errors.New("the header's text isn't understood")
		}
		of = slices.DeleteFunc(of, func(k string) bool { return slots[k] == nil })
		over = slices.DeleteFunc(over, func(k string) bool { return segments[k] == nil })
		if len(of) == 0 && len(over) == 0 {
			delete(digests, id)
			continue
		}
		x["keyslots"], x["segments"] = plain(of), plain(over)
		digests[id] = plain(x)
	}
	if needs["mandatory"] = plain(left); len(left) == 0 {
		delete(needs, "mandatory")
	}
	if config["requirements"] = plain(needs); len(needs) == 0 {
		delete(config, "requirements")
	}
	all["segments"], all["keyslots"], all["digests"], all["config"] = plain(segments), plain(slots), plain(digests), plain(config)
	if out = plain(all); len(out) >= len(text)+1 {
		return nil, nil, errors.New("the header's text became longer")
	}
	return out, gone, nil
}

// plain is JSON without the replacements that are meant for web pages.
func plain(v any) []byte {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	e.Encode(v) // only maps and lists of text
	return bytes.TrimSpace(b.Bytes())
}
