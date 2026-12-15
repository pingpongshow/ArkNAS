package logview

import (
	"strings"
	"testing"
	"time"
)

var zero = time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)

func at(sec int, from string, level, pid int, text string) Line {
	return Line{Time: zero.Add(time.Duration(sec) * time.Second), Level: level, From: from, Text: text, PID: pid}
}

func TestConnection(t *testing.T) {
	es := Fold([]Line{
		at(0, "sshd", 6, 100, "Server listening on 0.0.0.0 port 22."),
		at(5, "sshd-session", 6, 200, "Connection from 192.0.2.7 port 50000 on 192.0.2.1 port 22 rdomain \"\""),
		at(5, "kernel", 6, 0, "eth0: link is up"),
		at(6, "sshd-session", 6, 200, "Accepted publickey for root from 192.0.2.7 port 50000 ssh2: ED25519 SHA256:x"),
		at(6, "sshd-session", 6, 200, "pam_unix(sshd:session): session opened for user root(uid=0) by root(uid=0)"),
		at(6, "systemd-logind", 6, 90, "New session 12 of user root."),
		at(6, "systemd", 6, 1, "Created slice user-0.slice - User Slice of UID 0."),
		at(6, "systemd", 6, 1, "Started session-12.scope - Session 12 of User root."),
		at(9, "sshd-session", 6, 201, "Received disconnect from 192.0.2.7 port 50000:11: disconnected by user"),
		at(9, "sshd-session", 6, 201, "Disconnected from user root 192.0.2.7 port 50000"),
		at(9, "sshd-session", 6, 200, "pam_unix(sshd:session): session closed for user root"),
		at(9, "systemd", 6, 1, "session-12.scope: Deactivated successfully."),
		at(9, "systemd-logind", 6, 90, "Session 12 logged out. Waiting for processes to exit."),
		at(9, "systemd-logind", 6, 90, "Removed session 12."),
		at(99, "systemd-logind", 6, 90, "Removed session 4."),
	})
	if len(es) != 4 {
		t.Fatalf("%d entries: %+v", len(es), es)
	}
	e := es[1]
	if s := e.Sign; s == nil || !s.Good || s.User != "root" || s.From != "192.0.2.7" || s.How != "key" || s.Off.Sub(e.Time) != 4*time.Second || len(e.Lines) != 12 || e.Kind != "sign" {
		t.Errorf("%+v %+v", e, e.Sign)
	}
	if es[0].Sign != nil || es[0].Lines != nil {
		t.Errorf("the beginning of the service isn't a connection: %+v", es[0])
	}
}

func TestRefused(t *testing.T) {
	ls := []Line{}
	for i := range 3 {
		ls = append(ls, at(i*10, "sshd-session", 6, 300+i, "Invalid user admin from 192.0.2.9 port 4000"+string(rune('1'+i))),
			at(i*10+1, "sshd-session", 6, 300+i, "Connection closed by invalid user admin 192.0.2.9 port 4000"+string(rune('1'+i))+" [preauth]"))
	}
	ls = append(ls, at(40, "sshd-session", 6, 400, "Failed password for root from 192.0.2.9 port 41000 ssh2"), at(41, "sshd-session", 6, 400, "Accepted password for root from 192.0.2.9 port 41000 ssh2"))
	es := Fold(ls)
	if len(es) != 2 || es[0].Count != 3 || es[0].Sign.Good || es[0].Sign.User != "admin" || es[0].Sign.Why == "" || len(es[0].Lines) != 6 || !es[0].First.Equal(zero) {
		t.Fatalf("%+v", es)
	}
	if s := es[1].Sign; !s.Good || s.How != "password" || s.Why != "" || !s.Off.IsZero() {
		t.Errorf("%+v", s)
	}
}

func TestRepeatsAndServices(t *testing.T) {
	var ls []Line
	for i := range 214 {
		ls = append(ls, at(i, "smbd", 4, 5, "no route"))
		if i == 100 {
			ls = append(ls, at(i, "smbd", 4, 5, "another thing"))
		}
	}
	ls = append(ls, at(300, "systemd", 6, 1, "Starting x.service - The thing..."), at(301, "systemd", 6, 1, "x.service: Deactivated successfully."), at(301, "systemd", 6, 1, "Finished x.service - The thing."),
		at(302, "systemd", 4, 1, "x.service: Failed with result 'exit-code'."), at(9000, "smbd", 4, 5, "no route"))
	es := Fold(ls)
	if len(es) != 5 {
		t.Fatalf("%d: %+v", len(es), es)
	}
	if es[0].Text != "another thing" || es[1].Count != 214 || len(es[1].Lines) != 20 || !es[1].First.Equal(zero) {
		t.Errorf("%+v", es[:2])
	}
	if es[2].Text != "Finished x.service - The thing." || len(es[2].Lines) != 3 || es[3].Kind != "warning" || es[4].Count != 0 {
		t.Errorf("%+v", es[2:])
	}
}

func TestKind(t *testing.T) {
	for _, c := range []struct {
		from, text string
		level      int
		want       string
	}{
		{"kernel", "ata3: SATA link up", 6, "storage"}, {"kernel", "usb 1-1: new device", 6, "system"}, {"arknas-storage", "x", 6, "storage"}, {"arknas-manager", "x", 6, "system"},
		{"kernel", "I/O error, dev sdb", 3, "error"}, {"dockerd", "x", 6, "rest"}, {"dockerd", "x", 4, "warning"}, {"sudo", "x", 5, "sign"},
	} {
		if got := Kind(Line{From: c.from, Text: c.text, Level: c.level}); got != c.want {
			t.Errorf("%v is %s", c, got)
		}
	}
	if l := Plain(Line{Level: 4, Text: "** WARNING: connection is not using a post-quantum key exchange algorithm."}); l.Level != 6 {
		t.Error("a harmless line is a warning")
	}
}

func TestFiles(t *testing.T) {
	ls := Stamped("2026-12-13T10:00:00.123Z \x1b[31mERROR\x1b[0m it broke\n2026-12-13T10:00:01Z all is well, no error\n  more of it\n2026-12-13T10:00:02Z \n", "app")
	if len(ls) != 2 || ls[0].Level != 3 || ls[0].Text != "ERROR it broke" || ls[1].Level != 6 && ls[1].Level != 3 || !strings.HasSuffix(ls[1].Text, "more of it") {
		t.Errorf("%+v", ls)
	}
	ls = Machine("2026-12-13 10:00:00.123+0000: starting up libvirt version: 11\nLC_ALL=C \\\n-name x\n2026-12-13T10:00:05.5Z qemu-system-x86_64: warning: something\n", "desktop")
	if len(ls) != 2 || strings.Count(ls[0].Text, "\n") != 2 || ls[1].Level != 4 || ls[1].Time.Second() != 5 {
		t.Errorf("%+v", ls)
	}
	if BootID("abc") == nil || BootID(strings.Repeat("a1", 16)) != nil {
		t.Error("the number of a run isn't checked")
	}
}
