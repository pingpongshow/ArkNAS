package docker

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestLeftover(t *testing.T) {
	line := func(kind, ip, port string) string {
		return strings.ReplaceAll("/usr/libexec/docker/docker-proxy -proto "+kind+" -host-ip "+ip+" -host-port "+port+" -container-ip 172.17.0.2 -container-port 80 ", " ", "\x00")
	}
	var boxes []Box
	if err := json.Unmarshal([]byte(`[
		{"Id":"a","State":"running","Ports":[{"IP":"0.0.0.0","PrivatePort":80,"PublicPort":8081,"Type":"tcp"},{"IP":"::","PrivatePort":80,"PublicPort":8081,"Type":"tcp"},{"PrivatePort":443,"Type":"tcp"}]},
		{"Id":"b","State":"paused","Ports":[{"IP":"10.0.0.5","PrivatePort":53,"PublicPort":53,"Type":"udp"}]},
		{"Id":"c","State":"exited","Ports":[{"IP":"0.0.0.0","PrivatePort":80,"PublicPort":8082,"Type":"tcp"}]}]`), &boxes); err != nil {
		t.Fatal(err)
	}
	mine := map[int]string{1: line("tcp", "0.0.0.0", "8081"), 2: line("tcp", "::", "8081"), 3: line("udp", "10.0.0.5", "53")}
	if l := leftover(mine, boxes); len(l) != 0 {
		t.Error("ports of containers that run are called left over:", l)
	}
	for what, x := range map[string]string{
		"a container that doesn't run": line("tcp", "0.0.0.0", "8082"),
		"no container":                 line("tcp", "0.0.0.0", "8083"),
		"another protocol":             line("udp", "0.0.0.0", "8081"),
		"another address":              line("tcp", "10.0.0.5", "8081"),
		"something that isn't read":    "docker-proxy\x00-help\x00",
	} {
		if l := leftover(map[int]string{1: mine[1], 9: x}, boxes); len(l) != 1 || !l[9] {
			t.Errorf("%s: %v", what, l)
		}
	}
}
