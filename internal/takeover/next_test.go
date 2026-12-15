package takeover

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"arrayinspect/internal/spare"
)

// board is a computer's list of start drives.
type board struct {
	names map[string]string
	order string
	next  string
	deaf  bool
	log   []string
}

func (b *board) run(a ...string) (string, error) {
	s := strings.Join(a, " ")
	b.log = append(b.log, s)
	switch {
	case s == "":
		out := "BootCurrent: 0001\nBootOrder: " + b.order + "\n"
		if b.next != "" {
			out = "BootNext: " + b.next + "\n" + out
		}
		for _, n := range []string{"0000", "0001", "0002", "000A"} {
			if b.names[n] != "" {
				out += fmt.Sprintf("Boot%s* %s\tHD(1,MBR,0x1)\n", n, b.names[n])
			}
		}
		return out, nil
	case strings.Contains(s, "-B"):
		delete(b.names, a[2])
	case strings.Contains(s, "-C"):
		if b.deaf {
			return "", nil
		}
		b.names["000A"] = a[slices.Index(a, "-L")+1]
	case strings.Contains(s, "-n"):
		b.next = strings.ToLower(a[2])
	default:
		return "", errors.New("unknown")
	}
	return "", nil
}

func TestStartNext(t *testing.T) {
	b := &board{names: map[string]string{"0000": "Windows Boot Manager", "0001": "ArkNAS", "0002": nextLabel}, order: "0000,0001"}
	if err := startNext(b.run, spare.Entries, "sdb", "1"); err != nil {
		t.Fatal(err)
	}
	if strings.ToUpper(b.next) != "000A" || b.order != "0000,0001" || b.names["0002"] != "" || b.names["0000"] == "" || b.names["0001"] == "" {
		t.Errorf("%+v", b)
	}
	if !slices.ContainsFunc(b.log, func(s string) bool {
		return strings.Contains(s, "-d /dev/sdb -p 1 ") && strings.HasSuffix(s, `\EFI\BOOT\BOOTX64.EFI`)
	}) {
		t.Error(b.log)
	}
	b = &board{names: map[string]string{"0001": "ArkNAS"}, order: "0001", deaf: true}
	if err := startNext(b.run, spare.Entries, "sdb", "1"); err == nil || b.next != "" {
		t.Error("a computer that keeps nothing", err)
	}
}

func TestSigned(t *testing.T) {
	b := make([]byte, 512)
	if signed(b) || signed(nil) {
		t.Error("an empty one")
	}
	b[510], b[511] = 0x55, 0xaa
	if signed(b) {
		t.Error("without a number")
	}
	b[441] = 7
	if !signed(b) {
		t.Error("with a number")
	}
}
