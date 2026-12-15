package health

import (
	"os"
	"syscall"
	"unsafe"
)

// power asks an NVMe drive how much it draws. Both questions change nothing.
func power(name string) (Value, bool) {
	f, err := os.Open("/dev/" + name)
	if err != nil {
		return Value{}, false
	}
	defer f.Close()
	type command struct { // struct nvme_admin_cmd in the kernel's linux/nvme_ioctl.h
		op, flags                  uint8
		_                          uint16
		nsid, dw2, dw3             uint32
		meta, addr                 uint64
		metaLen, length            uint32
		dw10, _, _, _, _, _, limit uint32
		result                     uint32
	}
	ask := func(c *command) bool {
		const admin = 0xc0484e41
		c.limit = 5000 // ms
		_, _, e := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), admin, uintptr(unsafe.Pointer(c)))
		return e == 0
	}
	if unsafe.Sizeof(command{}) != 0x48 {
		return Value{}, false
	}
	b := make([]byte, 4096)
	id := command{op: 0x06, addr: uint64(uintptr(unsafe.Pointer(&b[0]))), length: 4096, dw10: 1}
	state := command{op: 0x0a, dw10: 2} // Get Features: Power Management
	if !ask(&id) || !ask(&state) {
		return Value{}, false
	}
	return watts(b, state.result)
}
