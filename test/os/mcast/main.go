// mcast waits for messages to a group of computers, as programs that look for televisions
// do, and answers them. It's only for the firewall's test.
package main

import (
	"fmt"
	"net"
	"os"
)

func main() {
	c, err := net.ListenMulticastUDP("udp4", nil, &net.UDPAddr{IP: net.IPv4(239, 255, 255, 250), Port: 1900})
	if len(os.Args) > 1 { // asks instead
		u, e := net.ListenPacket("udp4", os.Args[1]+":0")
		if e != nil {
			panic(e)
		}
		u.WriteTo([]byte("who"), &net.UDPAddr{IP: net.IPv4(239, 255, 255, 250), Port: 1900})
		b := make([]byte, 99)
		n, from, _ := u.ReadFrom(b)
		fmt.Println(string(b[:n]), from)
		return
	}
	if err != nil {
		panic(err)
	}
	b := make([]byte, 99)
	for {
		if n, from, err := c.ReadFromUDP(b); err == nil && string(b[:n]) == "who" {
			c.WriteToUDP([]byte("me"), from)
		}
	}
}
