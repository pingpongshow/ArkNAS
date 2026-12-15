package vm

import (
	"cmp"
	"slices"
)

// System is one that people put into a machine. Each has starting values that suit it.
type System struct {
	Key   string `json:"key"`
	Name  string `json:"name"`
	Group string `json:"group"` // "windows", "linux" or "other"
	OS    string `json:"os"`
	Says  string `json:"description"`
	From  string `json:"from,omitempty"`  // the page of its makers with the disc
	Ready bool   `json:"ready,omitempty"` // it comes as a finished disk and not as a disc to install from
	Old   string `json:"warning,omitempty"`
}

const oldWarn = "Its makers repair nothing in it any more, so it's unsafe in a network. Give it no network card, or only the server's own network."

// Systems are those that can be chosen. A machine keeps the key of its one.
var Systems = []System{
	{Key: "windows11", Name: "Windows 11", Group: "windows", OS: "windows", Says: "Gets Secure Boot and the security chip, which it asks for.", From: "https://www.microsoft.com/software-download/windows11"},
	{Key: "windows10", Name: "Windows 10", Group: "windows", OS: "windows", Says: "Also the versions with long support (LTSC).", From: "https://www.microsoft.com/software-download/windows10"},
	{Key: "windowsserver", Name: "Windows Server", Group: "windows", OS: "windows", Says: "The versions from 2016 to 2025.", From: "https://www.microsoft.com/evalcenter/"},
	{Key: "windows8", Name: "Windows 8", Group: "windows", OS: "windows", Says: "Also 8.1, Server 2012 and 2012 R2.", Old: oldWarn},
	{Key: "windows7", Name: "Windows 7", Group: "windows", OS: "windows", Says: "Also Vista, Server 2008 and 2008 R2. It gets a BIOS, and USB sockets that it knows.", Old: oldWarn},
	{Key: "windowsxp", Name: "Windows XP", Group: "windows", OS: "windows", Says: "Also 2000 and Server 2003. It gets older hardware all over: i440fx, IDE disks and a card of type RTL8139.", Old: oldWarn},
	{Key: "ubuntu", Name: "Ubuntu", Group: "linux", OS: "linux", Says: "Desktop and Server, also Kubuntu, Xubuntu and Linux Mint.", From: "https://ubuntu.com/download"},
	{Key: "debian", Name: "Debian", Group: "linux", OS: "linux", Says: "The small disc for installing over the network is enough.", From: "https://www.debian.org/distrib/"},
	{Key: "fedora", Name: "Fedora", Group: "linux", OS: "linux", Says: "Workstation, Server and the others.", From: "https://fedoraproject.org/"},
	{Key: "arch", Name: "Arch Linux", Group: "linux", OS: "linux", Says: "Also EndeavourOS, CachyOS and Manjaro.", From: "https://archlinux.org/download/"},
	{Key: "opensuse", Name: "openSUSE", Group: "linux", OS: "linux", Says: "Leap and Tumbleweed, also SUSE Enterprise.", From: "https://get.opensuse.org/"},
	{Key: "redhat", Name: "Red Hat and its kin", Group: "linux", OS: "linux", Says: "Red Hat Enterprise, AlmaLinux, Rocky Linux, CentOS Stream and Oracle Linux.", From: "https://almalinux.org/get-almalinux/"},
	{Key: "linux", Name: "Another Linux", Group: "linux", OS: "linux", Says: "Values that suit every Linux of the last ten years."},
	{Key: "homeassistant", Name: "Home Assistant", Group: "other", OS: "linux", Says: "Comes as a finished disk: take the file for KVM, which ends in .qcow2.xz.", From: "https://www.home-assistant.io/installation/alternative", Ready: true},
	{Key: "freebsd", Name: "FreeBSD", Group: "other", OS: "other", Says: "Also OPNsense, pfSense and GhostBSD.", From: "https://www.freebsd.org/where/"},
	{Key: "other", Name: "Something else", Group: "other", OS: "other", Says: "Plain hardware that nearly every system knows."},
}

// New is a usual machine for a system, for a form that is still empty. Linux, windows and
// other are also understood.
func New(key string) Machine {
	if key == "windows" {
		key = "windows11"
	}
	i := slices.IndexFunc(Systems, func(s System) bool { return s.Key == cmp.Or(key, "linux") })
	if i < 0 {
		i = len(Systems) - 1
	}
	s := Systems[i]
	m := Machine{OS: s.OS, System: s.Key, Memory: 4096, CPUs: 2, Chipset: "q35", Firmware: "uefi", Screen: "vnc", Video: "virtio",
		Disks: []Disk{{Kind: "disk", Bus: "virtio", Format: "raw", Boot: 1, New: 40, Cache: "none", Trim: true}, {Kind: "disc", Bus: "sata", Format: "raw", Boot: 2}},
		Links: []Link{{To: nat, Model: "virtio"}}, Folders: []Folder{}, PCI: []string{}, USB: []string{}}
	plug := func(bus, card, video string) { m.Disks[0].Bus, m.Links[0].Model, m.Video = bus, card, video }
	disk := &m.Disks[0]
	switch s.Key {
	case "windows11": // it has drivers for these, and wants the rest
		m.Firmware, m.TPM, m.Memory, m.CPUs, disk.New, disk.SSD = "secure", true, 8192, 4, 80, true
		plug("sata", "e1000e", "vga")
	case "windows10", "windowsserver":
		m.Memory, m.CPUs, disk.New, disk.SSD = 8192, 4, 80, true
		plug("sata", "e1000e", "vga")
	case "windows8":
		disk.New, disk.SSD = 60, true
		plug("sata", "e1000e", "vga")
	case "windows7":
		m.Firmware, disk.New, disk.SSD = "bios", 60, true
		plug("sata", "e1000", "vga")
	case "windowsxp":
		m.Firmware, m.Chipset, m.Memory, m.CPUs, m.Emulated, m.Model = "bios", "pc", 2048, 1, true, "qemu64"
		disk.New, disk.Trim, m.Disks[1].Bus = 30, false, "ide"
		plug("ide", "rtl8139", "vga")
	case "ubuntu", "fedora", "opensuse", "redhat":
		m.Memory, m.CPUs = 8192, 4
	case "homeassistant":
		disk.New, m.Disks = 32, m.Disks[:1]
	case "other":
		plug("sata", "e1000", "vga")
	}
	return m
}

// nature says which USB sockets a system knows, and whether it knows what our machines do for
// Windows.
func nature(key string) (usb string, hyper bool) {
	switch key {
	case "windowsxp":
		return "piix3-uhci", false
	case "windows7":
		return "ich9-ehci1", true
	}
	return "qemu-xhci", true
}
