package vm

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

const imported = `<domain type='kvm' xmlns:qemu='http://libvirt.org/schemas/domain/qemu/1.0'>
  <name>Windows 11</name>
  <uuid>11111111-2222-3333-4444-555555555555</uuid>
  <description>For &lt;games&gt; &amp; work</description>
  <metadata><vmtemplate xmlns="unraid" name="Windows 11" icon="windows11.png" os="windowstpm"/></metadata>
  <memory unit='KiB'>8388608</memory>
  <currentMemory unit='KiB'>8388608</currentMemory>
  <memoryBacking><nosharepages/></memoryBacking>
  <vcpu placement='static'>4</vcpu>
  <cputune>
    <vcpupin vcpu='0' cpuset='4'/><vcpupin vcpu='1' cpuset='12'/><vcpupin vcpu='2' cpuset='5'/><vcpupin vcpu='3' cpuset='13'/>
  </cputune>
  <os>
    <type arch='x86_64' machine='pc-i440fx-10.2'>hvm</type>
    <loader readonly='yes' type='pflash'>/usr/share/qemu/ovmf-x64/OVMF_CODE-pure-efi-tpm.fd</loader>
    <nvram>/etc/libvirt/qemu/nvram/11111111-2222-3333-4444-555555555555_VARS-pure-efi-tpm.fd</nvram>
  </os>
  <cpu mode='host-passthrough' check='none' migratable='on'><topology sockets='1' dies='1' cores='2' threads='2'/><cache mode='passthrough'/></cpu>
  <clock offset='localtime'><timer name='hypervclock' present='yes'/></clock>
  <devices>
    <emulator>/usr/local/sbin/qemu</emulator>
    <disk type='file' device='disk'>
      <driver name='qemu' type='raw' cache='writeback'/>
      <source file='/mnt/user/domains/Windows 11/vdisk1.img'/>
      <target dev='hdc' bus='virtio'/>
      <serial>vdisk1</serial>
      <boot order='1'/>
      <address type='pci' domain='0x0000' bus='0x00' slot='0x04' function='0x0'/>
    </disk>
    <disk type='file' device='cdrom'>
      <driver name='qemu' type='raw'/><source file='/mnt/user/isos/virtio.iso'/><target dev='hdb' bus='ide'/><readonly/>
    </disk>
    <controller type='usb' index='0' model='ich9-ehci1'/>
    <filesystem type='mount' accessmode='passthrough'><driver type='virtiofs' queue='1024'/><source dir='/mnt/user/Films'/><target dir='films'/></filesystem>
    <interface type='bridge'>
      <mac address='52:54:00:AA:bb:cc'/><source bridge='br0'/><model type='virtio-net'/>
    </interface>
    <graphics type='vnc' port='-1' autoport='yes' websocket='-1' listen='0.0.0.0' keymap='de'><listen type='address' address='0.0.0.0'/></graphics>
    <video><model type='qxl' ram='65536'/></video>
    <tpm model='tpm-tis'><backend type='emulator' version='2.0' persistent_state='yes'/></tpm>
    <hostdev mode='subsystem' type='pci' managed='yes'><driver name='vfio'/><source><address domain='0x0000' bus='0x01' slot='0x00' function='0x1'/></source></hostdev>
    <hostdev mode='subsystem' type='usb' managed='no'><source startupPolicy='optional'><vendor id='0x046d'/><product id='0xc52b'/></source></hostdev>
  </devices>
  <qemu:commandline><qemu:arg value='-cpu'/></qemu:commandline>
</domain>`

func TestRead(t *testing.T) {
	m, err := Read(imported)
	if err != nil {
		t.Fatal(err)
	}
	want := Machine{Name: "Windows 11", ID: "11111111-2222-3333-4444-555555555555", Comment: "For <games> & work", OS: "windows", Memory: 8192, CPUs: 4, Threads: 2, Keys: "de", Own: []string{"-cpu"}, Pinned: "4-5,12-13", Chipset: "pc-i440fx-10.2", Firmware: "uefi", TPM: true,
		Disks:   []Disk{{File: "/mnt/user/domains/Windows 11/vdisk1.img", Kind: "disk", Bus: "virtio", Format: "raw", Target: "hdc", Boot: 1, Serial: "vdisk1", Cache: "writeback"}, {File: "/mnt/user/isos/virtio.iso", Kind: "disc", Bus: "ide", Format: "raw", Target: "hdb"}},
		Links:   []Link{{MAC: "52:54:00:aa:bb:cc", To: "br0", Model: "virtio-net"}},
		Folders: []Folder{{"/mnt/user/Films", "films", true}}, Screen: "vnc", Video: "qxl", PCI: []string{"0000:01:00.1"}, USB: []string{"046d:c52b"}}
	if !reflect.DeepEqual(m, want) {
		t.Errorf("%+v\n%+v", m, want)
	}
	if err := m.Valid(); err != nil {
		t.Error(err)
	}
	for _, bad := range []string{"", "<domain>", "<domain></x>", "<!DOCTYPE x><domain/>", "<domain/><domain/>", "<network/>"} {
		if _, err := Read(bad); err == nil {
			t.Errorf("%q is accepted", bad)
		}
	}
}

// lines are those of b that aren't in a, and the other way round.
func lines(a, b string) (out []string) {
	x, y := strings.Split(a, "\n"), strings.Split(b, "\n")
	for _, l := range x {
		if !slices.Contains(y, l) {
			out = append(out, "-"+strings.TrimSpace(l))
		}
	}
	for _, l := range y {
		if !slices.Contains(x, l) {
			out = append(out, "+"+strings.TrimSpace(l))
		}
	}
	return out
}

// Only what somebody changes is changed.
func TestWrite(t *testing.T) {
	n, _ := parse(imported)
	plain := n.String()
	if o, err := parse(plain); err != nil || o.String() != plain {
		t.Fatal("it changes when it's written and read again", err)
	}
	change := func(f func(*Machine)) []string {
		t.Helper()
		n, _ := parse(imported)
		m, _ := read(n)
		f(&m)
		if err := m.Valid(); err != nil {
			t.Fatal(err)
		}
		n, err := write(n, m, "/mnt/cache/.arknas-vms")
		if err != nil {
			t.Fatal(err)
		}
		got, _ := read(n)
		for i := range m.Disks { // these are given by us
			if m.Disks[i].Target == "" && m.Disks[i].Cache == "" && m.Disks[i].Kind == "disk" {
				m.Disks[i].Cache = "none"
			}
			m.Disks[i].Target, m.Disks[i].New = got.Disks[i].Target, 0
		}
		for i := range m.Links {
			m.Links[i].MAC = got.Links[i].MAC
		}
		if m.Emulated && m.Model == "" {
			m.Model = "qemu64"
		}
		if m.Screen == "none" {
			m.Keys = ""
		}
		if m.Own == nil { // nothing was said about them
			m.Own = got.Own
		} else if len(m.Own) == 0 {
			m.Own = nil
		}
		if !reflect.DeepEqual(got, m) {
			t.Errorf("%+v\n%+v", got, m)
		}
		return slices.DeleteFunc(lines(plain, n.String()), func(l string) bool { return strings.Contains(l, "arknas:machine") })
	}
	for _, c := range []struct {
		do   func(*Machine)
		want []string
	}{
		{func(*Machine) {}, nil},
		{func(m *Machine) { m.Start, m.Order = true, 3 }, nil},
		{func(m *Machine) { m.Memory = 4096 }, []string{`-<memory unit="KiB">8388608</memory>`, `-<currentMemory unit="KiB">8388608</currentMemory>`, `+<memory unit="MiB">4096</memory>`, `+<currentMemory unit="MiB">4096</currentMemory>`}},
		{func(m *Machine) { m.Disks[1].File = "" }, []string{`-<source file="/mnt/user/isos/virtio.iso"/>`}},
		{func(m *Machine) { m.Links[0].To = "virbr0" }, []string{`-<source bridge="br0"/>`, `+<source bridge="virbr0"/>`}},
		{func(m *Machine) { m.USB = []string{} }, []string{`-<hostdev mode="subsystem" type="usb" managed="no">`, `-<source startupPolicy="optional">`, `-<vendor id="0x046d"/>`, `-<product id="0xc52b"/>`}},
		{func(m *Machine) { m.TPM = false }, []string{`-<tpm model="tpm-tis">`, `-<backend type="emulator" version="2.0" persistent_state="yes"/>`, `-</tpm>`}},
		{func(m *Machine) { m.Pinned = "" }, []string{`-<cputune>`, `-<vcpupin vcpu="0" cpuset="4"/>`, `-<vcpupin vcpu="1" cpuset="12"/>`, `-<vcpupin vcpu="2" cpuset="5"/>`, `-<vcpupin vcpu="3" cpuset="13"/>`, `-</cputune>`}},
		{func(m *Machine) { m.Least = 4096 }, []string{`-<memory unit="KiB">8388608</memory>`, `-<currentMemory unit="KiB">8388608</currentMemory>`, `+<memory unit="MiB">8192</memory>`, `+<currentMemory unit="MiB">4096</currentMemory>`}},
		{func(m *Machine) { m.Disks[0].Cache, m.Disks[0].Trim = "none", true }, []string{`-<driver name="qemu" type="raw" cache="writeback"/>`, `+<driver name="qemu" type="raw" cache="none" discard="unmap"/>`}},
		{func(m *Machine) { m.Links[0].Boot = 2 }, []string{`+<boot order="2"/>`}},
		{func(m *Machine) { m.Links[0].Boot, m.Disks[0].Boot = 1, 2 }, []string{`+<boot order="2"/>`}},
		{func(m *Machine) { m.Keys = "fr" }, []string{`-<graphics type="vnc" port="-1" autoport="yes" websocket="-1" listen="0.0.0.0" keymap="de">`, `+<graphics type="vnc" port="-1" autoport="yes" websocket="-1" listen="0.0.0.0" keymap="fr">`}},
		{func(m *Machine) { m.Paste = true }, []string{`+<channel type="qemu-vdagent">`, `+<clipboard copypaste="yes"/>`, `+<target type="virtio" name="com.redhat.spice.0"/>`, `+</channel>`}},
		{func(m *Machine) { m.Own = []string{"-cpu", "host,a=b"} }, []string{`+<qemu:arg value="host,a=b"/>`}},
		{func(m *Machine) { m.Own = []string{} }, []string{`-<qemu:commandline>`, `-<qemu:arg value="-cpu"/>`, `-</qemu:commandline>`}},
		{func(m *Machine) { m.Own = nil }, nil},
		{func(m *Machine) { m.USBMust = []string{"046d:c52b"} }, []string{`-<source startupPolicy="optional">`, `+<source startupPolicy="mandatory">`}},
		{func(m *Machine) { m.ROMs = map[string]string{"0000:01:00.1": "/mnt/user/isos/card.rom"} }, []string{`+<rom file="/mnt/user/isos/card.rom"/>`}},
		{func(m *Machine) { m.Size = "1920x1080"; m.Video = "vga" }, []string{`-<model type="qxl" ram="65536"/>`, `+<model type="vga">`, `+<resolution x="1920" y="1080"/>`, `+</model>`}},
		{func(m *Machine) { m.Threads = 1 }, []string{`-<topology sockets="1" dies="1" cores="2" threads="2"/>`, `+<topology sockets="1" dies="1" cores="4" threads="1"/>`}},
	} {
		if got := change(c.do); !slices.Equal(got, c.want) {
			t.Errorf("%q\n%q", got, c.want)
		}
	}
	change(func(m *Machine) {
		m.Disks = append(m.Disks, Disk{File: "/mnt/cache/x.qcow2", Kind: "disk", Bus: "virtio", Format: "qcow2", New: 10}, Disk{File: "/dev/disk/by-id/ata-X", Kind: "disk", Bus: "scsi", Format: "raw"})
		m.Links, m.PCI = append(m.Links, Link{To: "direct:eth0", Model: "virtio"}), append(m.PCI, "0000:02:00.0")
		m.Folders, m.Screen, m.Video, m.Sound, m.CPUs, m.Pinned, m.Emulated = []Folder{{"/mnt/user/a", "a", false}}, "none", "none", true, 6, "2-4", true
	})
	change(func(m *Machine) { m.Disks, m.Links, m.Folders, m.PCI = []Disk{}, []Link{}, []Folder{}, []string{} })
	change(func(m *Machine) {
		m.Video = "virtio3d"
		m.Disks[1] = Disk{File: "/mnt/cache/y.img", Kind: "disk", Bus: "sata", Format: "raw", SSD: true, Boot: 3}
		m.Links = append(m.Links, Link{To: "br0", Model: "e1000e", Boot: 1}, Link{To: "br0", Model: "e1000e"})
		m.Disks[0].Boot = 2
	})
	change(func(m *Machine) { m.Firmware, m.Name, m.Comment = "bios", "Other", "" })
	// The other kind of hardware would leave the system without its disks.
	m, _ := read(n)
	m.Chipset = "pc-q35-11.1"
	if _, err := write(n, m, ""); err == nil {
		t.Error("the hardware was replaced")
	}
	if u := uses(n); !slices.Equal(u, []string{"/mnt/user/domains/Windows 11/vdisk1.img", "/mnt/user/isos/virtio.iso", "/mnt/user/Films"}) {
		t.Error(u)
	}
	if r := risks(n); len(r) != 4 { // its program, its device, its open screen, and options for QEMU
		t.Error(r)
	}
}

func TestNew(t *testing.T) {
	for _, s := range Systems {
		m := New(s.Key)
		if m.System != s.Key || m.OS != s.OS {
			t.Error(s.Key, m.System, m.OS)
		}
		m.Name = "new"
		m.Disks[0].File = "/mnt/user/domains/new/disk1.img"
		if err := m.Valid(); err != nil {
			t.Fatal(err)
		}
		n, err := write(nil, m, "/mnt/cache/.arknas-vms")
		if err != nil {
			t.Fatal(err)
		}
		got, err := Read(n.String())
		if err != nil || got.ID == "" || got.Links[0].MAC == "" {
			t.Fatal(err, got)
		}
		m.Threads = 1
		m.ID, m.Links[0].MAC, m.Disks[0].New = got.ID, got.Links[0].MAC, 0
		for i := range m.Disks {
			m.Disks[i].Target = got.Disks[i].Target
		}
		if !reflect.DeepEqual(got, m) {
			t.Errorf("%+v\n%+v", got, m)
		}
	}
}

func TestValid(t *testing.T) {
	for i, f := range []func(*Machine){
		func(m *Machine) { m.Name = "../x" }, func(m *Machine) { m.Memory = 1 }, func(m *Machine) { m.CPUs = 0 }, func(m *Machine) { m.Pinned = "3-1" },
		func(m *Machine) { m.Disks[0].File = "/etc/shadow" }, func(m *Machine) { m.Disks[0].File = "/mnt/../etc/shadow" }, func(m *Machine) { m.Disks[0].File = "/dev/sda" },
		func(m *Machine) { m.Disks[1].File = m.Disks[0].File }, func(m *Machine) { m.PCI = []string{"1:0.0"} }, func(m *Machine) { m.Links[0].To = "a b" },
		func(m *Machine) { m.Folders = []Folder{{"/etc", "x", true}} }, func(m *Machine) { m.Chipset = "pc-i440fx-10.2"; m.Firmware = "secure" },
	} {
		m := New("linux")
		m.Name, m.Disks[0].File = "x", "/mnt/cache/x.img"
		if f(&m); m.Valid() == nil {
			t.Error(i, "is accepted")
		}
	}
}

func TestJudge(t *testing.T) {
	desc := func(top, dev string) string {
		return `<domain type="kvm"><name>x</name><memory>1048576</memory>` + top + `<devices>` + dev + `</devices></domain>`
	}
	for _, c := range []struct{ top, dev string }{
		{"", `<emulator>/mnt/user/x/run</emulator>`},
		{"", `<filesystem type="mount"><source dir="/home"/><target dir="x"/></filesystem>`},
		{"", `<filesystem type="mount"><source dir="/mnt/cache"/><target dir="x"/></filesystem>`},
		{"", `<disk type="file" device="disk"><source file="/etc/shadow"/><target dev="vda"/></disk>`},
		{"", `<disk type="network" device="disk"><source protocol="nbd"/><target dev="vda"/></disk>`},
		{"", `<graphics type="vnc" port="-1" listen="0.0.0.0"/>`},
		{"", `<graphics type="vnc" port="-1"><listen type="address" address="0.0.0.0"/></graphics>`},
		{"", `<interface type="bridge"><source bridge="br0"/><script path="/mnt/user/x"/></interface>`},
		{"", `<serial type="file"><source path="/etc/cron.d/x"/></serial>`},
		{"", `<channel type="unix"><source path="/run/docker.sock"/></channel>`},
		{`<q:commandline xmlns:q="http://libvirt.org/schemas/domain/qemu/1.0"/>`, ""},
		{`<commandline xmlns="http://libvirt.org/schemas/domain/qemu/1.0"/>`, ""},
		{`<seclabel type="none"/>`, ""},
	} {
		if r, err := Judge(desc(c.top, c.dev)); err != nil || len(r) != 1 {
			t.Error(c, r, err)
		}
	}
	for _, d := range []string{`<disk type="file"><source file="/etc/arknas/users.toml"/></disk>`, `<filesystem><source dir="/"/></filesystem>`, `<filesystem><source dir="/mnt/cache/.arknas-docker"/></filesystem>`} {
		if _, err := Judge(desc("", d)); err == nil {
			t.Error(d)
		}
	}
	if r, err := Judge(desc("", `<emulator>/usr/local/sbin/qemu</emulator><graphics type="vnc" port="-1" websocket="-1" listen="0.0.0.0"><listen type="address" address="0.0.0.0"/></graphics><channel type="unix"><target type="virtio" name="org.qemu.guest_agent.0"/></channel>`)); err != nil || len(r) != 0 {
		t.Error(r, err)
	}
}

func TestPlain(t *testing.T) {
	n, err := parse(`<domain><devices><channel type='spicevmc'><target type='virtio' name='com.redhat.spice.0'/></channel><channel type='unix'/><graphics type='spice' autoport='yes'/><audio id='1' type='spice'/><redirdev bus='usb' type='spicevmc'/>
<video><model type='qxl' ram='65536'/><address type='pci' slot='0x02'/></video></devices></domain>`)
	if err != nil {
		t.Fatal(err)
	}
	plain(n)
	s := n.String()
	if strings.Contains(s, "spice") || strings.Contains(s, "qxl") || strings.Contains(s, "65536") || !strings.Contains(s, "vnc") || !strings.Contains(s, "vga") || !strings.Contains(s, "unix") || !strings.Contains(s, "0x02") {
		t.Error(s)
	}
	plain(&node{name: "domain"})
}
