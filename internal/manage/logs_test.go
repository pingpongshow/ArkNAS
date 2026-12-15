package manage

import (
	"strings"
	"testing"

	"arrayinspect/internal/api"
	"arrayinspect/internal/notify"
)

func TestVeil(t *testing.T) {
	v := NewVeil([]string{"tower", "Films", "anna", "cache", "paperless", "Maker_X100_SER12345", "SER12345", "Win 11 (test)", ""})
	// What must be gone, and what must stay.
	for _, c := range []struct{ in, gone, stays string }{
		{"share Films is at /mnt/user/Films/Holiday 2024/beach.mkv", "Films|Holiday|beach", "share"},
		{"/mnt/disk1 isn't mounted on /dev/sdb1 at 12:30:05", "", "/mnt/disk1|/dev/sdb1|12:30:05"},
		{"/mnt/cache/appdata/x can't be read", "cache|appdata", "can't be read"},
		{"ANNA signed in from 192.168.1.20 and fe80::1c2d:3e4f:5a6b, fd00::", "ANNA|192.168|fe80|fd00", "signed in from"},
		{"anna anna anna,tower", "anna|tower", ""},
		{"card 52:54:00:aa:00:01 is plugged in", "52:54", "is plugged in"},
		{"Get \"https://registry.example.org/v2/secret\": no such host", "registry|example|secret", "no such host"},
		{"mail to joe@example.org failed", "joe|example", "failed"},
		{"drive Maker_X100_SER12345 (SER12345) is hot: 55 °C", "SER12345|Maker", "is hot: 55 °C"},
		{"pool 0a1b2c3d-1111-2222-3333-444455556666 and 5f3c9a7be1d04f22", "0a1b|5f3c", "pool"},
		{"machine Win 11 (test) paperless-redis ended with 137", "Win 11|paperless", "ended with 137"},
		{"file 'my diary' and tax2023.pdf", "diary|tax", "file"},
		{"token eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9abcdef", "eyJ", "token"},
		{"/usr/lib/arknas/runc said no, /etc/arknas/network.toml", "", "/usr/lib/arknas/runc|/etc/arknas/network.toml"},
	} {
		got := v.Hide(c.in)
		for _, s := range strings.Split(c.gone, "|") {
			if s != "" && strings.Contains(strings.ToLower(got), strings.ToLower(s)) {
				t.Errorf("%q is still in %q", s, got)
			}
		}
		for _, s := range strings.Split(c.stays, "|") {
			if !strings.Contains(got, s) {
				t.Errorf("%q is gone from %q", s, got)
			}
		}
	}
	if v.Hide("Films") != v.Hide("films") || v.Hide("Films") == v.Hide("anna") {
		t.Error("a name has no number of its own")
	}
}

func TestLine(t *testing.T) {
	l, ok := line([]byte(`{"__REALTIME_TIMESTAMP":"1700000000000000","MESSAGE":[104,105,27,91,51,49,109,33],"PRIORITY":"3","_COMM":"x"}`))
	if !ok || l.Text != "hi!" || l.Level != 3 || l.From != "x" || l.Time.Unix() != 1700000000 {
		t.Errorf("%+v", l)
	}
	if _, ok := line([]byte("no")); ok {
		t.Error("nonsense is a line")
	}
}

func TestStorageFacts(t *testing.T) {
	var got []notify.Fact
	add := func(k string, l notify.Level, title, text, do, page string) {
		got = append(got, notify.Fact{Key: k, Level: l, Title: title, Text: text, Do: do, Page: page})
	}
	storageFacts(api.Array{Alerts: []api.Alert{{What: "hot", Drive: "M_1", Name: "disk 1", Level: "urgent", Text: "far too hot", Do: "cool it"}, {What: "x", Level: "bad", Text: "strange"}}, Notices: []api.Notice{{Text: "strange"}, {Slot: "disk 2", Text: "is missing"}}}, add)
	if len(got) != 3 || got[0].Title != "Disk 1: far too hot" || got[0].Level != notify.Urgent || got[1].Level != notify.Warning || got[2].Title != "Disk 2: is missing" {
		t.Errorf("%+v", got)
	}
}
