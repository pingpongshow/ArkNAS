package docker

import (
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"net/netip"
	"syscall"
	"time"
)

// Probe asks with ARP whether a device in the network of a connection has an address. It asks
// as RFC 5227 says, from no address, so that nobody's table is changed by it.
func Probe(ctx context.Context, parent string, ip netip.Addr) (bool, error) {
	if !ip.Is4() {
		return false, fmt.Errorf("%s isn't an IPv4 address", ip)
	}
	i, err := net.InterfaceByName(parent)
	if err != nil {
		return false, err
	}
	if len(i.HardwareAddr) != 6 {
		return false, fmt.Errorf("%s has no Ethernet address", parent)
	}
	const arp = 0x0806
	proto := int(htons(arp))
	fd, err := syscall.Socket(syscall.AF_PACKET, syscall.SOCK_DGRAM|syscall.SOCK_CLOEXEC, proto)
	if err != nil {
		return false, err
	}
	defer syscall.Close(fd)
	if err := syscall.Bind(fd, &syscall.SockaddrLinklayer{Protocol: htons(arp), Ifindex: i.Index}); err != nil {
		return false, err
	}
	tv := syscall.NsecToTimeval((200 * time.Millisecond).Nanoseconds())
	if err := syscall.SetsockoptTimeval(fd, syscall.SOL_SOCKET, syscall.SO_RCVTIMEO, &tv); err != nil {
		return false, err
	}
	target := ip.As4()
	ask := make([]byte, 28)
	binary.BigEndian.PutUint16(ask[0:], 1)      // Ethernet
	binary.BigEndian.PutUint16(ask[2:], 0x0800) // IPv4
	ask[4], ask[5] = 6, 4
	binary.BigEndian.PutUint16(ask[6:], 1) // a request
	copy(ask[8:14], i.HardwareAddr)
	// its own address stays 0.0.0.0, and the one asked for is unknown
	copy(ask[24:28], target[:])
	to := &syscall.SockaddrLinklayer{Protocol: htons(arp), Ifindex: i.Index, Halen: 6, Addr: [8]byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff}}
	buf := make([]byte, 128)
	for try := range 3 {
		if err := syscall.Sendto(fd, ask, 0, to); err != nil {
			return false, err
		}
		until := time.Now().Add(time.Duration(300+200*try) * time.Millisecond)
		for time.Now().Before(until) {
			if ctx.Err() != nil {
				return false, ctx.Err()
			}
			n, _, err := syscall.Recvfrom(fd, buf, 0)
			if err != nil {
				continue // nothing yet
			}
			// An answer, or somebody else asking for it from the same address: either way it's used.
			if n >= 28 && binary.BigEndian.Uint16(buf[2:]) == 0x0800 && [4]byte(buf[14:18]) == target && [6]byte(buf[8:14]) != [6]byte(i.HardwareAddr) {
				return true, nil
			}
		}
	}
	return false, nil
}

func htons(n uint16) uint16 { return n<<8 | n>>8 }
