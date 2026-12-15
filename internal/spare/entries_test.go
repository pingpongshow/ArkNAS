package spare

import "testing"

func TestEntries(t *testing.T) {
	n, o := Entries("BootCurrent: 0001\nTimeout: 1 seconds\nBootOrder: 0001,0000\nBoot0000* UEFI Shell\tFvVol(x)\nBoot0001* ArkNAS\tHD(1,x)\nBoot0007* ArkNAS spare\tHD(1,y)/File(z)\nBoot000A  ArkNAS spare\n", "ArkNAS spare")
	if len(n) != 2 || n[0] != "0007" || n[1] != "000A" || o != "0001,0000" {
		t.Error(n, o)
	}
	if n, o := Entries("No BootOrder is set", "x"); n != nil || o != "" {
		t.Error(n, o)
	}
}
