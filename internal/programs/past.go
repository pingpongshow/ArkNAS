package programs

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Sample is how busy the server was at a time.
type Sample struct {
	Time    time.Time `json:"time"`
	CPU     float64   `json:"cpu_percent"` // of the whole processor
	Memory  uint64    `json:"memory_bytes"`
	Read    uint64    `json:"read"` // bytes each second, of all drives
	Written uint64    `json:"written"`
	In      uint64    `json:"in"` // bytes each second, of all network cards
	Out     uint64    `json:"out"`
}

// Past keeps the last minutes.
type Past struct {
	Proc, Sys string
	Keep      time.Duration

	mu   sync.Mutex
	list []Sample
	was  totals
}

type totals struct {
	at                                           time.Time
	busy, all, used, read, written, received, to uint64
}

var drive = regexp.MustCompile(`^(sd[a-z]+|vd[a-z]+|hd[a-z]+|nvme\d+n\d+|mmcblk\d+)$`)

func (p *Past) count() totals {
	t := totals{at: time.Now()}
	num := func(s string) uint64 { n, _ := strconv.ParseUint(s, 10, 64); return n }
	first, _, _ := strings.Cut(text(p.Proc+"/stat"), "\n")
	if f := strings.Fields(first); len(f) > 8 && f[0] == "cpu" {
		for i, x := range f[1:9] {
			t.all += num(x)
			if i != 3 && i != 4 { // idle, and waiting for a drive
				t.busy += num(x)
			}
		}
	}
	var total, free uint64
	for _, l := range strings.Split(text(p.Proc+"/meminfo"), "\n") {
		if f := strings.Fields(l); len(f) > 1 && f[0] == "MemTotal:" {
			total = num(f[1]) << 10
		} else if len(f) > 1 && f[0] == "MemAvailable:" {
			free = num(f[1]) << 10
		}
	}
	if total > free {
		t.used = total - free
	}
	for _, l := range strings.Split(text(p.Proc+"/diskstats"), "\n") {
		if f := strings.Fields(l); len(f) > 9 && drive.MatchString(f[2]) {
			t.read, t.written = t.read+num(f[5])*512, t.written+num(f[9])*512
		}
	}
	ds, _ := filepath.Glob(filepath.Join(p.Sys, "class/net/*"))
	for _, d := range ds {
		if _, err := os.Stat(d + "/device"); err == nil {
			t.received, t.to = t.received+num(text(d+"/statistics/rx_bytes")), t.to+num(text(d+"/statistics/tx_bytes"))
		}
	}
	return t
}

// Tick adds a sample.
func (p *Past) Tick() {
	now := p.count()
	p.mu.Lock()
	defer p.mu.Unlock()
	was := p.was
	p.was = now
	s := now.at.Sub(was.at).Seconds()
	if was.at.IsZero() || s <= 0 {
		return
	}
	x := Sample{Time: now.at.UTC().Truncate(time.Second), Memory: now.used, Read: rate(was.read, now.read, s), Written: rate(was.written, now.written, s), In: rate(was.received, now.received, s), Out: rate(was.to, now.to, s)}
	if now.all > was.all && now.busy >= was.busy {
		x.CPU = float64(int(float64(now.busy-was.busy)/float64(now.all-was.all)*1000+.5)) / 10
	}
	p.list = append(p.list, x)
	i := 0
	for i < len(p.list) && now.at.Sub(p.list[i].Time) > p.Keep {
		i++
	}
	p.list = append([]Sample(nil), p.list[i:]...)
}

// Fresh adds a sample if the last one is older than that. So the curves move while somebody looks.
func (p *Past) Fresh(d time.Duration) {
	p.mu.Lock()
	old := time.Since(p.was.at) >= d
	p.mu.Unlock()
	if old {
		p.Tick()
	}
}

// List has the newest last.
func (p *Past) List() []Sample {
	if p == nil {
		return []Sample{}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]Sample{}, p.list...)
}
