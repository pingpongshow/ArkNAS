package backup

import (
	"strings"
	"testing"
)

const pluginConfig = `{"version":1,"settings":{"notify":"all","zfsSnapshots":false,"staleDays":30,"excludes":["*.tmp","[bad"],
"internet":{"enabled":true,"budgetGB":2,"resetDay":31,"windows":[{"from":"23:00","to":"07:00"},{"from":"x","to":"1"}],"freeWindows":true,"bwlimitMBps":1.5}},
"sets":[{"id":"s1","name":"Essentials","items":["/mnt/user/Photos","/mnt/user/Work/","/boot"],"excludes":["Cache/"]},{"id":"s2","name":"Odd","items":["/etc"]}],
"destinations":[{"id":"d1","name":"Blue","type":"usb","serial":"AAA","capacity":2000000000000},
{"id":"d2","name":"Set","type":"usbset","drives":[{"serial":"B1","capacity":1000000000000},{"serial":"B2","name":"Two","capacity":1}]},
{"id":"d3","name":"Far","type":"remote","host":"far.example","user":"root","port":22,"path":"/mnt/user/backups","metered":true,"compress":true},
{"id":"d4","name":"Cloud","type":"rclone","remote":"b2:x"}],
"jobs":[{"id":"j1","name":"Essentials → Blue","setId":"s1","destId":"d1","enabled":true,"schedule":{"preset":"weekly","time":"02:30","dow":"3"},"onConnect":true,"keep":14,"priority":5},
{"id":"j2","name":"B","setId":"s1","destId":"d2","schedule":{"preset":"monthly","time":"00:05","dom":9},"keep":0},
{"id":"j3","name":"C","setId":"s1","destId":"d4","schedule":{"preset":"daily","time":"01:00"}},
{"id":"j4","name":"D","setId":"s1","destId":"d3","schedule":{"preset":"custom","cron":"nonsense"}},
{"id":"j5","name":"E","setId":"s2","destId":"d1","schedule":{}}]}`

func TestPlugin(t *testing.T) {
	o, err := Read([]byte(pluginConfig), []byte(`{"assignments":{"d2":{"Photos":"B1","Work#files":"B2","../x":"B2"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(o.Sets) != 1 || len(o.Places) != 3 || len(o.Jobs) != 3 {
		t.Fatalf("%d sets, %d places, %d jobs: %v", len(o.Sets), len(o.Places), len(o.Jobs), o.Notes)
	}
	if s := strings.Join(o.Sets[0].Items, " "); s != "/mnt/user/Photos /mnt/user/Work arknas:settings" {
		t.Error(s)
	}
	j := o.Jobs[0]
	if j.When != "30 2 * * 3" || j.Dir() != "Essentials-Blue-j1" || !j.Plug || j.Keep.Last != 14 || !j.Taken {
		t.Errorf("%+v", j)
	}
	if o.Jobs[1].When != "5 0 9 * *" || o.Jobs[1].Keep.Last != 1 || o.Jobs[2].When != "" {
		t.Errorf("%+v", o.Jobs)
	}
	i := o.Rules.Internet
	if i.Budget != 2e9 || i.Day != 28 || i.Speed != 1500000 || len(i.Hours) != 1 || i.Hours[0] != (Hours{1380, 420}) || len(i.Free) != 1 {
		t.Errorf("%+v", i)
	}
	if o.Rules.Freeze || !o.Rules.Parity || o.Rules.Stale != 30 || o.Rules.Tell != "all" || len(o.Rules.Leave) != 1 {
		t.Errorf("%+v", o.Rules)
	}
	if w := o.where["d2"]; len(w) != 2 || w["j2:Photos"] != "B1" || w["j2:Work#files"] != "B2" {
		t.Error(w)
	}
	if o.Places[0].base() != "unraid-backup" || o.Places[2].Known != "" {
		t.Errorf("%+v", o.Places)
	}

	dir := t.TempDir()
	m := &Manager{File: dir + "/a", State: dir + "/b", Persist: func() error { return nil }, Log: func(string) {}}
	if err := m.Load(); err != nil {
		t.Fatal(err)
	}
	if m.Look(o); o.Here {
		t.Error("it isn't here yet")
	}
	for range 2 { // a second time changes nothing
		if err := m.Take(o); err != nil {
			t.Fatal(err)
		}
	}
	s := m.Settings()
	if len(s.Jobs) != 3 || s.Jobs[0].On || s.Rules.Tell != "all" || m.st.Where["d2"]["j2:Photos"] != "B1" {
		t.Errorf("%+v", s)
	}
	if m.Look(o); !o.Here {
		t.Error("it's here now")
	}
	if _, err := Read([]byte("{}"), nil); err == nil {
		t.Error("nothing was taken for something")
	}
	// A job without a set or a destination is refused, whatever a page sends.
	for _, j := range []Job{{Name: "x", On: true}, {Name: "x", Set: "s1"}, {Name: "x", Place: "d1"}, {Name: "", Set: "s1", Place: "d1"}} {
		if _, err := m.PutJob(j); err == nil {
			t.Errorf("%+v was accepted", j)
		}
	}
	id, err := m.PutJob(Job{Name: "New one", Set: "s1", Place: "d1"})
	if err != nil || id == "" || m.Settings().Jobs[3].ID != id {
		t.Errorf("%q %v", id, err)
	}
}
