package manage

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestOpened(t *testing.T) {
	got := smbOpen([]byte(`{"sessions":{"1":{"server_id":{"pid":"70"},"username":"anna","remote_machine":"192.0.2.9"},"2":{"server_id":{"pid":"71"},"username":"ben","remote_machine":"192.0.2.10"}},
		"open_files":{"a":{"service_path":"/mnt/user/Films","filename":"b/one.mkv","opens":{"70/1":{"server_id":{"pid":"70"},"access_mask":{"hex":"0x00120089"}},"70/2":{"server_id":{"pid":"70"},"access_mask":{"hex":"0x00120089"}}}},
		"b":{"service_path":"/mnt/user/Films","filename":"b","opens":{"71/1":{"server_id":{"pid":"71"},"access_mask":{"hex":"0x00100080"}}}},
		"c":{"service_path":"/mnt/user/Films","filename":".","opens":{"71/2":{"server_id":{"pid":"71"},"access_mask":{"hex":"0x00100081"}}}}}}`))
	if want := []Opened{{"anna", "192.0.2.9", 1, []string{"Films/b/one.mkv"}}}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v", got)
	}
	if got := smbOpen([]byte("not json")); got != nil {
		t.Errorf("got %+v", got)
	}
	d := t.TempDir()
	os.MkdirAll(filepath.Join(d, "5"), 0o755)
	os.WriteFile(filepath.Join(d, "5", "info"), []byte("clientid: 0x1\naddress: \"192.0.2.11:822\"\n"), 0o600)
	os.WriteFile(filepath.Join(d, "5", "states"), []byte("- 0x1: { type: open, access: rw, deny: --, superblock: \"00:2a:7\", filename: \"Films/two.mkv\", owner: \"x\" }\n- 0x2: { type: lock, superblock: \"00:2a:7\" }\n"), 0o600)
	if got, want := nfsOpen(d), []Opened{{"NFS", "192.0.2.11", 1, []string{"Films/two.mkv"}}}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v", got)
	}
}
