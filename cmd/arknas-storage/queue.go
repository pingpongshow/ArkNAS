package main

import (
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"arrayinspect/internal/api"
)

// queue changes how requests to hard disks wait in the kernel, and puts it back. SSDs are left
// alone, because the kernel's own way is the best for them.
type queue struct {
	sys string            // /sys/block
	was map[string]string // what it was before we changed it, by file
	bad map[string]bool   // that couldn't be changed, so it isn't tried again and again
}

var queues = queue{sys: "/sys/block", was: map[string]string{}, bad: map[string]bool{}}

func (q *queue) set(x api.Expert) {
	ds, _ := filepath.Glob(filepath.Join(q.sys, "sd*"))
	for _, d := range ds {
		if b, err := os.ReadFile(filepath.Join(d, "queue/rotational")); err != nil || strings.TrimSpace(string(b)) != "1" {
			continue
		}
		// The order goes first, as a new one has its own number of requests.
		order := x.Order
		if order != "" && !slices.Contains(strings.Fields(strings.NewReplacer("[", "", "]", "").Replace(read(filepath.Join(d, "queue/scheduler")))), order) {
			order = "" // this kernel doesn't have it
		}
		q.one(filepath.Join(d, "queue/scheduler"), order)
		n := ""
		if x.Requests != 0 {
			n = strconv.Itoa(x.Requests)
		}
		q.one(filepath.Join(d, "queue/nr_requests"), n)
	}
}

func read(file string) string {
	b, _ := os.ReadFile(file)
	return strings.TrimSpace(string(b))
}

// now is what is chosen in a file of the kernel, such as "none [mq-deadline] bfq".
func now(file string) string {
	s := read(file)
	if i, j := strings.Index(s, "["), strings.Index(s, "]"); i >= 0 && j > i {
		return s[i+1 : j]
	}
	return s
}

// one sets a file, or puts back what was there if want is empty.
func (q *queue) one(file, want string) {
	is := now(file)
	was, changed := q.was[file]
	if want == "" {
		if !changed {
			return
		}
		want = was
	}
	if is == "" || is == want || q.bad[file+want] {
		if changed && is == was && want == was {
			delete(q.was, file)
		}
		return
	}
	if err := os.WriteFile(file, []byte(want), 0); err != nil {
		q.bad[file+want] = true
		log.Printf("%s can't be %s: %v", file, want, err)
		return
	}
	if !changed {
		q.was[file] = is
	} else if want == was {
		delete(q.was, file)
	}
}
