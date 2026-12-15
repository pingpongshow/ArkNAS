package stickmaker

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// question asks Windows about its drives. It's here, and not in a file for Windows only, so
// that what comes back can be tested anywhere.
const question = `$ErrorActionPreference='Stop'; [Console]::OutputEncoding=[Text.Encoding]::UTF8
$c=@{}; Get-CimInstance Win32_DiskDrive | ForEach-Object { $c[[int]$_.Index]=$_ }
ConvertTo-Json -Depth 3 -InputObject @(Get-Disk | ForEach-Object { $n=[int]$_.Number; $w=$c[$n]
[pscustomobject]@{Number=$n;Name=[string]$_.FriendlyName;Serial=[string]$_.SerialNumber;Size=[int64]$_.Size;Bus=[string]$_.BusType;Media=[string]$w.MediaType;Interface=[string]$w.InterfaceType;Boot=[bool]($_.IsBoot -or $_.IsSystem);ReadOnly=[bool]$_.IsReadOnly
Letters=@(Get-Partition -DiskNumber $n -ErrorAction SilentlyContinue | Where-Object DriveLetter | ForEach-Object { [string]$_.DriveLetter })} })`

func answer(b []byte) ([]Disk, error) {
	var l []struct {
		Number                              int
		Name, Serial, Bus, Media, Interface string
		Size                                int64
		Boot, ReadOnly                      bool
		Letters                             []string
	}
	if err := json.Unmarshal(bytes.TrimPrefix(b, []byte("\xef\xbb\xbf")), &l); err != nil {
		return nil, errors.New("the answer of Windows can't be read")
	}
	var out []Disk
	for _, x := range l {
		d := Disk{ID: fmt.Sprint(x.Number), Name: strings.TrimSpace(x.Name), Serial: strings.Trim(x.Serial, " \x00"), Bytes: x.Size,
			USB: x.Bus == "USB", Removable: x.Media == "Removable Media", System: x.Boot, ReadOnly: x.ReadOnly}
		for _, c := range x.Letters {
			if d.Volumes = append(d.Volumes, c+":"); c == "C" {
				d.System = true
			}
		}
		out = append(out, d)
	}
	return out, nil
}
