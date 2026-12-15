package health

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// request is one line of the kernel's record of requests to a block device.
type request struct {
	dev  string // such as 8,16
	who  string // the thread's name
	pid  string
	read bool
}

// requests takes apart what the kernel wrote about "block_bio_queue":
//
//	cat-812     [002] .....    60.17: block_bio_queue: 8,16 R 43072 + 32 [cat]
func requests(trace string) (out []request) {
	for _, l := range strings.Split(trace, "\n") {
		head, tail, ok := strings.Cut(l, ": block_bio_queue: ")
		if !ok || strings.HasPrefix(l, "#") {
			continue
		}
		f := strings.Fields(tail)
		open, end := strings.IndexByte(tail, '['), strings.LastIndexByte(tail, ']')
		if len(f) < 5 || open < 0 || end < open {
			continue
		}
		who := tail[open+1 : end]
		r := request{dev: f[0], who: who, read: strings.Contains(f[1], "R")}
		if rest, ok := strings.CutPrefix(strings.TrimSpace(head), who+"-"); ok {
			r.pid, _, _ = strings.Cut(rest, " ")
		}
		out = append(out, r)
	}
	return out
}

// culprit says in plain words who used a drive first. above are the devices on top of
// it, where the request began, and own is the drive itself. kernel reports whether a
// process is part of the kernel.
func culprit(rs []request, above, own []string, kernel func(pid string) bool) string {
	for _, devs := range [][]string{above, own} {
		for _, r := range rs {
			if !slices.Contains(devs, r.dev) {
				continue
			}
			if r.pid != "" && !kernel(r.pid) {
				what := "writing"
				if r.read {
					what = "reading"
				}
				return fmt.Sprintf("%s (process %s), %s", r.who, r.pid, what)
			}
			for _, p := range []string{"kworker", "xfsaild", "btrfs", "txg", "z_"} {
				if strings.HasPrefix(r.who, p) {
					return "the system, storing what a program wrote a moment before"
				}
			}
			return "the array, because of another disk"
		}
	}
	return ""
}

// counted adds up the finished requests in /sys/block/*/stat: reads, writes, discards
// and flushes. The ninth number is the requests that aren't finished.
func counted(stat string) (n uint64, busy bool, err error) {
	f := strings.Fields(stat)
	if len(f) < 11 {
		return 0, false, fmt.Errorf("the kernel's counters look different: %q", stat)
	}
	for _, i := range []int{0, 4, 11, 15} {
		if i < len(f) {
			v, err := strconv.ParseUint(f[i], 10, 64)
			if err != nil {
				return 0, false, err
			}
			n += v
		}
	}
	return n, f[8] != "0", nil
}
