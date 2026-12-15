package manage

import (
	"errors"
	"strings"
	"testing"

	"arrayinspect/internal/docker"
	"arrayinspect/internal/rest"
)

func TestClashes(t *testing.T) {
	taken := map[string]string{"udp 53": "pihole", "tcp 8080": "qbittorrent", "tcp 8081": "web"}
	a := docker.App{Network: "bridge", Ports: []docker.Port{{Outside: 53, Inside: 53, Protocol: "tcp"}, {Outside: 53, Inside: 53, Protocol: "udp"}, {Outside: 8080, Inside: 80, Protocol: "tcp"}, {Outside: 9000, Inside: 9000}, {Outside: 9000, Inside: 9001}}}
	l := clashes(a, taken)
	if len(l) != 3 || l[0].Outside != 53 || l[0].Protocol != "udp" || l[0].By != "pihole" || l[0].Free != 54 || l[1].Free != 8082 || l[2].By != "another port of the same container" {
		t.Fatalf("%+v", l)
	}
	err := refuseClashes(l)
	var f rest.Failure
	if !errors.As(err, &f) || f.Status != 409 || !strings.Contains(err.Error(), "The port 53 UDP is in use by pihole. Choose another one, such as 54.") {
		t.Error(err)
	}
	a.Network = "host"
	if len(clashes(a, taken)) != 0 || refuseClashes(nil) != nil {
		t.Error("with the network of the host, ports aren't given out")
	}
}
