package guest

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"arrayinspect/internal/luks"
	"arrayinspect/internal/share"
)

type toy struct {
	ds    []Drive
	open  map[string]string // folder: device
	write map[string]bool
	fail  error
	busy  bool
	left  []string
}

func (h *toy) Scan() ([]Drive, error) { return slices.Clone(h.ds), nil }
func (h *toy) Open(_ string, p Part, dir string, write bool) error {
	if h.fail != nil {
		return h.fail
	}
	h.open[dir], h.write[dir] = p.Device, write
	return nil
}
func (h *toy) Prepare(drive, label string, key luks.Secret) error {
	h.left = append(h.left, "prepare "+drive+" "+label)
	return nil
}
func (h *toy) Close(dir string, now bool) error {
	if h.busy && !now {
		return refuse("busy")
	}
	delete(h.open, dir)
	return nil
}
func (h *toy) Here() map[string]string {
	out := map[string]string{}
	for k, v := range h.open {
		out[k] = v
	}
	return out
}
func (h *toy) Plugged(dir string) bool {
	return slices.ContainsFunc(h.ds, func(d Drive) bool {
		return slices.ContainsFunc(d.Parts, func(p Part) bool { return p.Device == h.open[dir] })
	})
}
func (h *toy) Writable(dir string) bool  { return h.write[dir] }
func (h *toy) Wrote(dir string) bool     { return h.write[dir] }
func (h *toy) Room(string) uint64        { return 1 }
func (h *toy) Leaving(dir string) func() { h.left = append(h.left, dir); return func() {} }

func part(dev string, v ...string) Part {
	m := map[string]string{}
	for i := 0; i < len(v); i += 2 {
		m[v[i]] = v[i+1]
	}
	p, _ := judge(m, true)
	p.Device = dev
	return p
}

func start(t *testing.T) (*Manager, *toy, *time.Time) {
	now := time.Unix(1_800_000_000, 0)
	h := &toy{open: map[string]string{}, write: map[string]bool{}}
	m := &Manager{File: filepath.Join(t.TempDir(), "guests.toml"), Mnt: "/mnt", Host: h, Persist: func() error { return nil }, Log: func(string) {}, Now: func() time.Time { return now }, Taken: func() []string { return []string{"Films"} }}
	if err := m.Load(); err != nil {
		t.Fatal(err)
	}
	return m, h, &now
}

func TestDrives(t *testing.T) {
	m, h, _ := start(t)
	usb := Drive{Device: "sdx", Model: "Example Disk", Parts: []Part{part("sdx1", "TYPE", "exfat", "UUID", "1234-5678", "LABEL", "My Passport")}}
	old := Drive{Device: "sdy", Model: "Old", Parts: []Part{part("sdy1", "TYPE", "xfs", "UUID", "aaaa")}}
	mac := Drive{Device: "sdz", Parts: []Part{part("sdz1", "TYPE", "hfsplus", "UUID", "mac", "LABEL", "My Passport")}}
	h.ds = []Drive{usb, old, mac}
	if n := m.Tick(); len(n) != 0 || len(h.open) != 0 {
		t.Error("something was opened by itself", n)
	}
	v, _ := m.View()
	if a, b, c := v.Drives[0].Parts[0].Known.Name, v.Drives[1].Parts[0].Known.Name, v.Drives[2].Parts[0].Known.Name; a != "My_Passport" || b != "Old" || c != "My_Passport-2" {
		t.Error(a, b, c)
	}
	var no *Refused
	if err := m.Open("aaaa", true, false, nil); !errors.As(err, &no) || !strings.Contains(err.Error(), "parity") {
		t.Error("the risk isn't told", err)
	}
	if err := m.Open("mac", true, true, nil); !errors.As(err, &no) {
		t.Error("a Mac's drive can be changed", err)
	}
	if err := errors.Join(m.Open("1234-5678", true, false, nil), m.Open("aaaa", false, false, nil)); err != nil || !h.write["/mnt/disks/My_Passport"] || h.write["/mnt/disks/Old"] {
		t.Error(err, h.open)
	}
	if err := m.Open("1234-5678", false, false, nil); err == nil {
		t.Error("it was opened twice in different ways")
	}
	if w := m.Standing("My_Passport"); w != "" {
		t.Error(w)
	}
	k := Known{Name: "Photos", Auto: true, Write: true, SMB: share.SMB{Export: "yes", Security: "public", MaxSize: "0", Names: "auto"}}
	if err := m.SetDrive("1234-5678", k); err == nil {
		t.Error("renamed while open")
	}
	h.busy = true
	if err := m.Close("1234-5678"); err == nil {
		t.Error("closed while it's used")
	}
	h.busy = false
	if err := m.Close("1234-5678"); err != nil || h.open["/mnt/disks/My_Passport"] != "" || !slices.Contains(h.left, "/mnt/disks/My_Passport") {
		t.Error(err, h)
	}
	k.Name = "films"
	if err := m.SetDrive("1234-5678", k); err == nil {
		t.Error("two shares with one name")
	}
	k.Name = "Photos"
	if err := m.SetDrive("1234-5678", k); err != nil {
		t.Fatal(err)
	}
	// It was closed by somebody, so it stays closed until it's plugged in again.
	if m.Tick(); len(h.open) != 1 {
		t.Error(h.open)
	}
	h.ds = []Drive{old}
	m.Tick()
	h.ds = []Drive{usb, old}
	if m.Tick(); !h.write["/mnt/disks/Photos"] {
		t.Error("it isn't opened when it's plugged in", h.open)
	}
	if s, w := m.Served(); len(s) != 1 || s[0].Name != "Photos" || w["Photos"] != "/mnt/disks/Photos" {
		t.Error(s, w)
	}
	// It's pulled out.
	h.ds = []Drive{old}
	if w := m.Standing("Photos"); w == "" {
		t.Error("programs may still use it")
	}
	n := m.Tick()
	v, _ = m.View()
	if len(n) != 1 || len(v.Problems) != 1 || !strings.Contains(v.Problems[0], "unplugged while") || h.open["/mnt/disks/Photos"] != "" {
		t.Error(n, v.Problems, h.open)
	}
	h.ds = []Drive{usb, old}
	m.Tick()
	if v, _ = m.View(); len(v.Problems) != 0 || h.open["/mnt/disks/Photos"] == "" {
		t.Error("it's back", v.Problems, h.open)
	}
	// Another run of the daemon goes on with that.
	o := &Manager{File: m.File, Mnt: "/mnt", Host: h, Persist: m.Persist}
	o.Load()
	delete(h.open, "/mnt/disks/Photos")
	o.Boot(false)
	if o.Tick(); h.open["/mnt/disks/Photos"] != "" {
		t.Error("what somebody has closed was opened after a crash")
	}
	// Two copies of one drive.
	h.ds = []Drive{usb, usb}
	if err := m.Open("1234-5678", false, false, nil); !errors.As(err, &no) {
		t.Error(err)
	}
	h.busy = true
	if err := m.End(); err != nil || len(h.open) != 0 {
		t.Error(err, h.open)
	}
}
func TestJudge(t *testing.T) {
	for _, x := range []struct {
		v             []string
		ok, opens, rw bool
	}{
		{[]string{"TYPE", "ntfs", "UUID", "1"}, true, true, true},
		{[]string{"TYPE", "vfat", "UUID", "1", "LABEL", "UNRAID"}, true, true, false},
		{[]string{"TYPE", "crypto_LUKS", "UUID", "1"}, true, false, true},
		{[]string{"TYPE", "xfs"}, true, false, true},
		{[]string{"TYPE", "apfs", "UUID", "1"}, true, false, true},
		{[]string{"TYPE", "swap", "UUID", "1"}, false, true, true},
		{[]string{}, false, true, true},
	} {
		p := part("a", x.v...)
		if (p.FS != "") != x.ok || (p.Why == "") != x.opens || (p.Only == "") != x.rw {
			t.Errorf("%v: %+v", x.v, p)
		}
	}
	if n := tidy(" ../a b/..\x00ü. "); validName(n) != nil {
		t.Error(n)
	}
}
