package manage

import (
	"testing"
	"time"

	"arrayinspect/internal/about"
	"arrayinspect/internal/api"
	"arrayinspect/internal/array"
	"arrayinspect/internal/docker"
	"arrayinspect/internal/gear"
	"arrayinspect/internal/notify"
	"arrayinspect/internal/share"
	"arrayinspect/internal/vm"
)

func TestProblems(t *testing.T) {
	now := time.Now()
	well := answers{ways: 1, jobs: 1, gate: true, array: &api.Array{Slots: []api.Slot{{Disk: "p", Parity: true}, {Disk: "a"}, {Disk: "b"}}, Schedule: array.Schedule{Every: "month"}, LastRun: &api.Check{Ended: now}}, pools: []api.Pool{{Name: "cache", Known: true, State: "open", Drives: make([]api.PoolDrive, 2)}}, about: &about.Info{IOMMU: true}, kept: true}
	if l := problems(well, now); len(l) != 0 {
		t.Errorf("a server in order has %+v", l)
	}
	sh := func(name, on, security string) share.Seen {
		x := share.Usual(name)
		x.Place.Primary, x.SMB.Export, x.SMB.Security = on, "yes", security
		return share.Seen{Share: x}
	}
	for want, change := range map[string]func(a *answers){
		"storage:x":       func(a *answers) { a.facts = []notify.Fact{{Key: "storage:x", Level: notify.Urgent}} },
		"array:parity":    func(a *answers) { a.array.Slots = a.array.Slots[1:] },
		"array:check":     func(a *answers) { a.array.Schedule.Every = "off" },
		"array:check old": func(a *answers) { a.array.LastRun = &api.Check{Ended: now.AddDate(-1, 0, 0)} },
		"array:unclean":   func(a *answers) { a.array.Unclean = true },
		"pool:alone one": func(a *answers) {
			a.pools = append(a.pools, api.Pool{Name: "one", Known: true, State: "open", Drives: make([]api.PoolDrive, 1)})
			a.shares = []share.Seen{sh("Films", "pool:one", "private")}
		},
		"share:twice films": func(a *answers) {
			a.shares = []share.Seen{sh("Films", "array", "private"), sh("films", "array", "private")}
		},
		"share:pool Films": func(a *answers) { a.shares = []share.Seen{sh("Films", "pool:gone", "private")} },
		"share:open Films": func(a *answers) { a.shares = []share.Seen{sh("Films", "array", "public")} },
		"share:appdata":    func(a *answers) { a.shares = []share.Seen{sh("appdata", "array", "private")} },
		"docker:folder web": func(a *answers) {
			a.apps = []docker.Seen{{Name: "web", State: "running", Folders: []docker.FolderSeen{{Outside: "/mnt/user/a"}, {Outside: "/mnt/cache/a"}, {Outside: "/mnt/disk1/a"}, {Outside: "/mnt/old/a"}}}}
		},
		"hardware:iommu": func(a *answers) { a.about = &about.Info{} },
		"hardware:memory": func(a *answers) {
			a.about = &about.Info{IOMMU: true, Memory: about.Memory{Modules: []about.Module{{Speed: 2133, Rated: 3600}}}}
		},
		"hardware:slot x": func(a *answers) {
			a.devices = []gear.Device{{Device: vm.Device{ID: "x"}, Link: &gear.Link{Width: 1, MostWidth: 4, Slow: "seat"}}}
		},
		"hardware:cable eth0": func(a *answers) { a.nets = []gear.Net{{Name: "eth0", Mbit: 100, Slow: "cable"}} },
		"hardware:driver y":   func(a *answers) { a.without = []vm.Device{{ID: "y"}} },
		"hardware:fault ahci": func(a *answers) { a.faults = []DriverFault{{Driver: "ahci"}} },
		"backup:none":         func(a *answers) { a.jobs = 0 },
		"backup:failed":       func(a *answers) { a.failed = []string{"All"} },
		"backup:old":          func(a *answers) { a.stale = 40 },
		"server:ways":         func(a *answers) { a.ways = 0 },
		"server:ssh":          func(a *answers) { a.ssh = true },
		"server:room":         func(a *answers) { a.full = 90 },
		"server:gateway":      func(a *answers) { a.gate = false },
	} {
		a, arr := well, *well.array
		a.array = &arr
		change(&a)
		l := problems(a, now)
		if len(l) != 1 || l[0].Key != want || l[0].Level == "" || want != "storage:x" && (l[0].Title == "" || l[0].Page == "") {
			t.Errorf("%s: %+v", want, l)
		}
	}
	// What doesn't answer is no problem of its own.
	if l := problems(answers{ways: 1, jobs: 1, gate: true, shares: []share.Seen{sh("Films", "pool:cache", "private")}}, now); len(l) != 0 {
		t.Errorf("%+v", l)
	}
	l := problems(answers{facts: []notify.Fact{{Key: "a", Level: notify.Note}, {Key: "b", Level: notify.Urgent}}}, now)
	if l[0].Key != "b" || l[0].Level != "bad" || l[len(l)-1].Level != "tip" {
		t.Errorf("%+v", l)
	}
	if n := news([]Finding{{Key: "storage:x"}, {Key: "backup:none"}, {Key: "server:ssh"}, {Key: "docker:folder a"}, {Key: "docker:app x"}}, []string{"server:ssh"}); len(n) != 2 || n[0].Key != "backup:none" {
		t.Errorf("%+v", n)
	}
	if !gateway("Iface\tDestination\tGateway\tFlags\tRefCnt\tUse\tMetric\tMask\neth0\t00000000\t0101A8C0\t0003\t0\t0\t0\t00000000\t0\t0\t0\n") || gateway("Iface\neth0\t0001A8C0\t00000000\t0001\t0\t0\t0\t00FFFFFF\t0\t0\t0\n") {
		t.Error("gateway")
	}
}
