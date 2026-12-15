//go:build !linux

package manage

import "net"

func uidOf(net.Conn) int { return -1 }
