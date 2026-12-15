package main

import (
	"context"
	"encoding/json"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"arrayinspect/internal/manage"
)

// containers asks the management service to end every container that uses a disk or pool,
// before it's unmounted. A container may see the files through the shares too. If the
// service doesn't answer, unmounting fails as long as a container has something open there,
// and says so.
func containers(dir string) (done func()) {
	var more []string
	es, _ := os.ReadDir(dir)
	for _, e := range es {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			more = append(more, "/mnt/user/"+e.Name())
		}
	}
	return letgo(append([]string{dir}, more...))
}

func letgo(folders []string) (done func()) {
	dir := folders[0]
	client := &http.Client{Timeout: 12 * time.Minute, Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, "unix", manage.Socket)
	}}}
	none := func() {}
	x := manage.Letgo{Folders: folders}
	b, _ := json.Marshal(x)
	r, err := client.Post("http://arknas/letgo", "application/json", strings.NewReader(string(b)))
	if err != nil {
		return none // there are no containers if the service never ran
	}
	defer r.Body.Close()
	var held manage.Held
	if r.StatusCode != http.StatusOK || json.NewDecoder(r.Body).Decode(&held) != nil {
		log.Printf("not all containers that use %s have ended", dir)
		return none
	}
	return func() {
		q, _ := http.NewRequest("DELETE", "http://arknas/letgo/"+held.ID, nil)
		if r, err := client.Do(q); err == nil {
			r.Body.Close()
		}
	}
}
