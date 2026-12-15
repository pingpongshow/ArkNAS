package manage

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestSMBClients(t *testing.T) {
	got := smbClients([]byte(`{"sessions":{
		"1":{"server_id":{"pid":"10"},"username":"anna","remote_machine":"192.0.2.9","session_dialect":"SMB3_11","encryption":{"degree":"full"}},
		"2":{"server_id":{"pid":"11"},"username":"anna","remote_machine":"192.0.2.9","session_dialect":"SMB3_11","encryption":{"degree":"full"}},
		"3":{"server_id":{"pid":"12"},"username":"shared","remote_machine":"192.0.2.10","session_dialect":"SMB2_10","encryption":{"degree":"none"}}},
		"tcons":{"1":{"service":"Films","server_id":{"pid":"10"},"connected_at":"2026-12-01T10:00:05.123456+01:00"},"2":{"service":"IPC$","server_id":{"pid":"11"},"connected_at":"2026-12-01T09:00:00.1+0000"},"3":{"service":"Backup","server_id":{"pid":"11"}}},
		"open_files":{"a":{"service_path":"/mnt/user/Films","filename":"one.mkv","opens":{"x":{"server_id":{"pid":"10"},"access_mask":{"hex":"0x1"}}}}}}`))
	want := []Client{
		{Who: "anna", From: "192.0.2.9", Shares: []string{"Backup", "Films"}, Files: 1, Version: "SMB 3.1.1", Encrypted: true, Since: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)},
		{Who: "shared", From: "192.0.2.10", Shares: []string{}, Version: "SMB 2.1"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%+v", got)
	}
	if got := smbClients(nil); got == nil || len(got) != 0 {
		t.Error(got)
	}
}

func TestNFSClients(t *testing.T) {
	d := t.TempDir()
	put := func(f, s string) {
		f = filepath.Join(d, f)
		os.MkdirAll(filepath.Dir(f), 0o755)
		if err := os.WriteFile(f, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put("fs/nfsd/clients/4/info", "clientid: 0x1\naddress: \"192.0.2.11:784\"\nstatus: confirmed\nname: \"Linux NFSv4.2 desk\"\nminor version: 2\n")
	put("fs/nfsd/clients/4/states", "- 0x1: { type: open, access: r-, superblock: \"00:41:9\", filename: \"My\\040files/a\", owner: \"x\" }\n- 0x2: { type: deleg, access: r, superblock: \"00:41:9\", filename: \"Films/b\" }\n")
	// 192.0.2.11 and 192.0.2.12 are connected to port 2049. Another one only to port 443.
	head := "  sl  local_address rem_address   st\n"
	put("net/tcp", head+"   0: 050200C0:0801 0B0200C0:0310 01 0\n   1: 050200C0:0801 0C0200C0:0311 01 0\n   2: 050200C0:01BB 0D0200C0:0312 01 0\n   3: 00000000:0801 00000000:0000 0A 0\n")
	put("net/tcp6", head+"   0: 00000000000000000000000000000000:0801 0000000000000000FFFF00000C0200C0:0312 01 0\n   1: B80D0120000000000000000005000000:0801 B80D0120000000000000000009000000:0312 01 0\n")
	put("rmtab", "192.0.2.12:/mnt/user/Films:0x00000001\n192.0.2.12:/mnt/user/Music:0x00000002\n")
	got := nfsClients(d, filepath.Join(d, "rmtab"))
	want := []Client{
		{From: "192.0.2.11", Shares: []string{"Films", "My files"}, Files: 1, Version: "NFS 4.2"},
		{From: "192.0.2.12", Shares: []string{"Films", "Music"}, Version: "NFS 3"},
		{From: "2001:db8::9", Shares: []string{}, Version: "NFS 3"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%+v", got)
	}
	if n := lacking("# pool packets-arrived sockets-enqueued threads-woken threads-timedout\n0 40000 20000 15000 0\n"); n != 25 {
		t.Error(n)
	}
	if lacking("0 10 10 1 0\n") != 0 || lacking("") != 0 {
		t.Error("too little to tell")
	}
}
