package vm

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"
	"unicode/utf16"
)

// empty is a formatted file of a firmware's settings without any.
func empty(size int) []byte {
	b := bytes.Repeat([]byte{0xff}, size)
	copy(b, make([]byte, 72+storeHead))
	copy(b[40:], "_FVH")
	binary.LittleEndian.PutUint16(b[48:], 72)
	binary.LittleEndian.PutUint32(b[72+16:], uint32(size/2-72))
	b[72+20], b[72+21] = 0x5a, 0xfe
	return b
}

func variable(state byte, name, data string) []byte {
	var n []byte
	for _, c := range append(utf16.Encode([]rune(name)), 0) {
		n = binary.LittleEndian.AppendUint16(n, c)
	}
	b := make([]byte, varHead)
	binary.LittleEndian.PutUint16(b, begins)
	b[2] = state
	binary.LittleEndian.PutUint32(b[36:], uint32(len(n)))
	binary.LittleEndian.PutUint32(b[40:], uint32(len(data)))
	b = append(append(b, n...), data...)
	for len(b)%4 != 0 {
		b = append(b, 0xff)
	}
	return b
}

func fill(b []byte, vs ...[]byte) []byte {
	at := 72 + storeHead
	for _, v := range vs {
		at += copy(b[at:], v)
	}
	return b
}

func TestConvert(t *testing.T) {
	old := fill(empty(128<<10), variable(added, "BootOrder", "01"), variable(0x3c, "Gone", "xx"), variable(0x3e, "Twice", "old"), variable(added, "Twice", "new"), variable(added, "Lang", "eng"), variable(added, "Empty", ""))
	out, err := convert(old, fill(empty(528<<10), variable(added, "Lang", "own")))
	if err != nil || len(out) != 528<<10 {
		t.Fatal(err, len(out))
	}
	got := map[string]string{}
	from, to, _ := store(out)
	if _, err := each(out, from, to, func(v []byte) {
		n := varHead + int(binary.LittleEndian.Uint32(v[36:]))
		got[strings.ReplaceAll(string(v[varHead:n]), "\x00", "")] += string(v[n:])
	}); err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 || got["BootOrder"] != "01" || got["Twice"] != "new" || got["Lang"] != "own" {
		t.Error(got)
	}
	if same, err := convert(out, empty(528<<10)); err != nil || !bytes.Equal(same, out) {
		t.Error(err)
	}
	for _, b := range [][]byte{nil, make([]byte, 128<<10), old[:200], fill(empty(128<<10), variable(added, strings.Repeat("x", 40000), "")[:70])} {
		if _, err := convert(b, empty(528<<10)); err == nil {
			t.Error("it took something else")
		}
	}
}

func TestClosest(t *testing.T) {
	have := (&toy{}).Hardware()
	for was, want := range map[string]string{"pc-q35-9.2": "pc-q35-9.2", "pc-q35-3.1": "pc-q35-5.2", "pc-i440fx-2.11": "pc-i440fx-5.2", "pc-q35-12.0": "pc-q35-11.1", "q35": "q35", "odd": "odd"} {
		if got := closest(was, have); got != want {
			t.Error(was, got)
		}
	}
}

func TestAdopt(t *testing.T) {
	m, d := start(t)
	o := Old{Text: strings.Replace(imported, "pc-i440fx-10.2", "pc-i440fx-4.2", 1), Vars: fill(empty(128<<10), variable(added, "BootOrder", "01")), TPM: []byte("chip"), Start: true}
	x, notes, dangers, err := m.Preview(o)
	all := strings.Join(notes, "\n")
	if err != nil || !strings.Contains(all, "pc-i440fx-5.2") || !strings.Contains(all, "0000:01:00.1") || len(dangers) == 0 || x.Name != "Windows 11" {
		t.Fatal(err, notes, dangers)
	}
	x, err = m.Adopt(o)
	if err != nil {
		t.Fatal(err)
	}
	text, _ := m.Text(x.ID)
	for _, w := range []string{"/usr/share/OVMF/OVMF_CODE_4M.fd", Home("cache") + "/nvram/" + x.ID + "_VARS.fd", "pc-i440fx-5.2", "persistent_state", "52:54:00:aa:bb:cc"} {
		if !strings.Contains(strings.ToLower(text), strings.ToLower(w)) {
			t.Errorf("%s is missing in\n%s", w, text)
		}
	}
	if !x.Start || strings.Contains(text, "ovmf-x64") || strings.Contains(text, "/usr/local/sbin") {
		t.Error(x.Start, text)
	}
	if len(d.notes) != 2 || !strings.HasSuffix(d.notes[0], "_VARS.fd 540672") || !strings.HasSuffix(d.notes[1], "/tpm/"+x.ID+"/tpm2/tpm2-00.permall 4") {
		t.Error(d.notes)
	}
	if _, err := m.Adopt(o); err == nil {
		t.Error("it's here twice")
	}
}
