package stickmaker

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/windows"
)

func power(script string) ([]byte, error) {
	p := filepath.Join(os.Getenv("SystemRoot"), `System32\WindowsPowerShell\v1.0\powershell.exe`)
	var bad strings.Builder
	c := exec.Command(p, "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", script)
	c.Stderr = &bad
	b, err := c.Output()
	if err != nil {
		return nil, fmt.Errorf("Windows says: %s", strings.Join(strings.Fields(bad.String()+" "+err.Error()), " "))
	}
	return b, nil
}

// Disks lists the drives of this computer.
func Disks() ([]Disk, error) {
	b, err := power(question)
	if err != nil {
		return nil, err
	}
	return answer(b)
}

type raw struct{ *os.File }

func (r raw) Settle() error { return windows.FlushFileBuffers(windows.Handle(r.Fd())) }

// Open removes what is on the drive, so that Windows lets go of it, and opens it as a whole.
func Open(d Disk) (Raw, error) {
	n, err := strconv.Atoi(d.ID)
	if err != nil {
		return nil, err
	}
	if _, err := power(fmt.Sprintf("$ErrorActionPreference='Stop'; $d=Get-Disk -Number %d; if ($d.IsBoot -or $d.IsSystem -or $d.BusType -ne 'USB' -or $d.Size -ne %d) { throw 'This is another drive now' }; if ($d.PartitionStyle -ne 'RAW') { Clear-Disk -Number %d -RemoveData -RemoveOEM -Confirm:$false }", n, d.Bytes, n)); err != nil {
		return nil, err
	}
	p, err := windows.UTF16PtrFromString(fmt.Sprintf(`\\.\PhysicalDrive%d`, n))
	if err != nil {
		return nil, err
	}
	// Without buffers: what is read again really comes from the stick.
	h, err := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_NO_BUFFERING|windows.FILE_FLAG_WRITE_THROUGH, 0)
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return nil, errors.New("Windows doesn't let this program write to the stick. A virus scanner may forbid it")
	} else if err != nil {
		return nil, err
	}
	return raw{os.NewFile(uintptr(h), "stick")}, nil
}

// Done makes Windows look at the stick anew.
func Done(Disk) { power("Update-HostStorageCache") }

// Admin reports whether this program may write to drives, and Again starts it so that it may.
func Admin() bool { return windows.GetCurrentProcessToken().IsElevated() }

// Again lets Windows ask, and opens another window.
func Again(args []string) error {
	me, err := os.Executable()
	if err != nil {
		return err
	}
	w := func(s string) *uint16 { p, _ := windows.UTF16PtrFromString(s); return p }
	for i, a := range args {
		args[i] = windows.EscapeArg(a)
	}
	return windows.ShellExecute(0, w("runas"), w(me), w(strings.Join(args, " ")), nil, windows.SW_SHOWNORMAL)
}
