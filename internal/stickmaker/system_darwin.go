package stickmaker

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
)

// told is what diskutil says about a drive.
type told struct {
	DeviceIdentifier, MediaName, IORegistryEntryName, BusProtocol, VirtualOrPhysical, MountPoint, VolumeName string
	Internal, RemovableMedia, WholeDisk, WritableMedia                                                       bool
	Size                                                                                                     int64
}

func ask(out any, args ...string) error {
	b, err := exec.Command("/usr/sbin/diskutil", args...).Output()
	if err != nil {
		return fmt.Errorf("diskutil doesn't answer: %w", err)
	}
	c := exec.Command("/usr/bin/plutil", "-convert", "json", "-o", "-", "-")
	c.Stdin = bytes.NewReader(b)
	if b, err = c.Output(); err != nil {
		return fmt.Errorf("the answer of diskutil can't be read: %w", err)
	}
	return json.Unmarshal(b, out)
}

func (x told) disk() Disk {
	return Disk{ID: x.DeviceIdentifier, Name: strings.TrimSpace(x.MediaName), Bytes: x.Size, USB: x.BusProtocol == "USB" && x.VirtualOrPhysical != "Virtual",
		Removable: x.RemovableMedia, System: x.Internal, ReadOnly: !x.WritableMedia}
}

// Disks lists the drives of this Mac. Disk images look much like sticks, but aren't
// connected by USB.
func Disks() ([]Disk, error) {
	var l struct {
		AllDisksAndPartitions []struct {
			DeviceIdentifier string
			Partitions       []struct{ VolumeName, MountPoint string }
			VolumeName       string
		}
	}
	if err := ask(&l, "list", "-plist"); err != nil {
		return nil, err
	}
	var out []Disk
	for _, e := range l.AllDisksAndPartitions {
		var x told
		if err := ask(&x, "info", "-plist", e.DeviceIdentifier); err != nil || !x.WholeDisk {
			continue // it was pulled out just now
		}
		d := x.disk()
		for _, p := range e.Partitions {
			if p.VolumeName != "" {
				d.Volumes = append(d.Volumes, p.VolumeName)
			}
			if p.MountPoint != "" && !strings.HasPrefix(p.MountPoint, "/Volumes/") {
				d.System = true
			}
		}
		if e.VolumeName != "" {
			d.Volumes = append(d.Volumes, e.VolumeName)
		}
		out = append(out, d)
	}
	return out, nil
}

type raw struct{ *os.File }

// Settle uses a plain fsync: Go's Sync asks for F_FULLFSYNC, which a whole raw drive refuses
// with ENOTTY. rdisk doesn't go through the memory, and the stick is read back afterwards.
func (r raw) Settle() error {
	if err := syscall.Fsync(int(r.Fd())); err != nil && !errors.Is(err, syscall.ENOTTY) && !errors.Is(err, syscall.ENOTSUP) {
		return err
	}
	return nil
}

// Open lets go of what is on the drive and opens it as a whole.
func Open(d Disk) (Raw, error) {
	if out, err := exec.Command("/usr/sbin/diskutil", "unmountDisk", d.ID).CombinedOutput(); err != nil {
		return nil, errors.New(strings.TrimSpace(string(out)))
	}
	f, err := os.OpenFile("/dev/r"+d.ID, os.O_RDWR, 0)
	if os.IsPermission(err) {
		return nil, errors.New("the Mac doesn't let this program write to the stick. Allow “Removable Volumes” for Terminal in the System Settings, under Privacy & Security, and start again")
	} else if err != nil {
		return nil, err
	}
	return raw{f}, nil
}

// Done makes the Mac look at the stick anew.
func Done(d Disk) { exec.Command("/usr/sbin/diskutil", "mountDisk", d.ID).Run() }

// Admin reports whether this program may write to drives, and Again starts it so that it may.
func Admin() bool { return os.Geteuid() == 0 }

func Again(args []string) error { return sudo(args) }
