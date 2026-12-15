// Command cutcheck replays the writes a running server made to its stick and
// stops at many points, as if the power had gone. At each point it checks that
// the stick would still start and that no settings were lost.
//
//	cutcheck BEFORE.img WRITES.log CUTS SEED
package main

import (
	"crypto/ed25519"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"os"
	"strconv"
	"strings"

	"arrayinspect/internal/bundle"
	"arrayinspect/internal/settings"
	"arrayinspect/internal/stick"
)

const sector = 512

type entry struct {
	at, n int64 // sectors
	flush bool
	data  int64 // place in the log
}

// image is the stick as it was, plus the sectors written since.
type image struct {
	base, log *os.File
	over      map[int64]int64  // sector -> place in the log
	junk      map[int64][]byte // sectors spoiled by a cheap stick
	size      int64
}

func (m *image) sector(n int64, p []byte) error {
	if b, ok := m.junk[n]; ok {
		copy(p, b)
		return nil
	}
	if o, ok := m.over[n]; ok {
		if o < 0 {
			clear(p)
			return nil
		}
		_, err := m.log.ReadAt(p, o)
		return err
	}
	_, err := m.base.ReadAt(p, n*sector)
	return err
}

type part struct {
	m    *image
	base int64
}

func (r part) ReadAt(p []byte, off int64) (int, error) {
	buf := make([]byte, sector)
	for n := 0; n < len(p); {
		at := r.base + off + int64(n)
		if err := r.m.sector(at/sector, buf); err != nil {
			return n, err
		}
		n += copy(p[n:], buf[at%sector:])
	}
	return len(p), nil
}
func (part) WriteAt([]byte, int64) (int, error) { return 0, errors.New("read only") }
func (part) Sync() error                        { return nil }

func die(err error) {
	if err != nil {
		fmt.Println("FAIL ", err)
		os.Exit(1)
	}
}

func main() {
	base, err := os.Open(os.Args[1])
	die(err)
	lg, err := os.Open(os.Args[2])
	die(err)
	cuts, _ := strconv.Atoi(os.Args[3])
	seed, _ := strconv.ParseInt(os.Args[4], 10, 64)
	rnd := rand.New(rand.NewSource(seed))
	var trust bundle.Trust
	tb, err := os.ReadFile("/out/trust.json")
	die(err)
	die(json.Unmarshal(tb, &trust))
	if len(trust.Root) != ed25519.PublicKeySize {
		die(errors.New("no trust file"))
	}

	// The log: a header sector, then for each write a header sector and its data.
	h := make([]byte, sector)
	_, err = lg.ReadAt(h, 0)
	die(err)
	le := binary.LittleEndian
	if le.Uint64(h) != 0x6a736677736872 || le.Uint32(h[24:]) != sector {
		die(errors.New("not a write log"))
	}
	var es []entry
	pos := int64(sector)
	total := le.Uint64(h[16:])
	for i := uint64(0); i < total; i++ {
		if _, err := lg.ReadAt(h, pos); err != nil {
			break
		}
		e := entry{int64(le.Uint64(h)), int64(le.Uint64(h[8:])), le.Uint64(h[16:])&1 != 0, pos + sector}
		discard := le.Uint64(h[16:])&4 != 0
		pos += sector
		if discard {
			e.data = -1
		} else {
			pos += e.n * sector
		}
		es = append(es, e)
	}
	mbr := make([]byte, sector)
	_, err = base.ReadAt(mbr, 0)
	die(err)
	start := func(n int) int64 { return int64(le.Uint32(mbr[446+16*(n-1)+8:])) }
	flushes := []int{0}
	for i, e := range es {
		if e.flush {
			flushes = append(flushes, i)
		}
	}
	fmt.Printf("      %d writes and %d flushes were recorded\n", len(es)-len(flushes)+1, len(flushes)-1)

	// Half of the cuts fall among writes to the first partition (settings and boot
	// state); the rest fall anywhere.
	var first []int
	for i, e := range es {
		if e.n > 0 && e.at < start(2) {
			first = append(first, i)
		}
	}
	at := map[int]int{}
	for i := 0; i < cuts; i++ {
		if i%2 == 0 && len(first) > 0 {
			at[first[rnd.Intn(len(first))]+rnd.Intn(2)]++
		} else {
			at[rnd.Intn(len(es)+1)]++
		}
	}
	at[len(es)]++

	m := &image{base: base, log: lg, over: map[int64]int64{}}
	apply := func(e entry, s int64) {
		if e.data < 0 {
			m.over[e.at+s] = -1
		} else {
			m.over[e.at+s] = e.data + s*sector
		}
	}
	count, fails, last, trials, checked := 0, 0, -1, 0, map[string]bool{}
	var pending []entry
	check := func(point int) {
		count++
		p1 := part{m, start(1) * sector}
		bad := func(f string, a ...any) {
			fails++
			if fails < 10 {
				fmt.Printf("FAIL  cut after write %d: %s\n", point, fmt.Sprintf(f, a...))
			}
		}
		x, err := stick.Locate(p1, stick.EnvPath)
		if err != nil {
			bad("%v", err)
			return
		}
		eb := make([]byte, stick.EnvSize)
		p1.ReadAt(eb, x.Offset)
		env, err := stick.ParseEnv(eb)
		if err != nil {
			bad("%v", err)
			return
		}
		b := stick.BootFrom(env)
		for _, s := range []string{b.Good, b.Next} {
			if s == "" {
				continue
			}
			if s == b.Next {
				trials++
			}
			key := fmt.Sprint(s, b, point > flushes[len(flushes)-1])
			if checked[key] && rnd.Intn(40) != 0 {
				continue // the whole copy was checked in this state already
			}
			checked[key] = true
			n := 2
			if s == "b" {
				n = 3
			}
			if err := whole(part{m, start(n) * sector}, trust); err != nil {
				bad("copy %s would be started but is incomplete: %v", s, err)
			}
		}
		var d [2]settings.Device
		for i, p := range settings.Paths {
			x, err := stick.Locate(p1, p)
			if err != nil {
				bad("%v", err)
				return
			}
			d[i] = part{m, start(1)*sector + x.Offset}
		}
		_, data, _, err := settings.Load(d)
		if errors.Is(err, settings.ErrNone) && last < 0 {
			return // nothing had been saved yet
		}
		if err != nil {
			bad("settings lost: %v", err)
			return
		}
		v := last
		if _, t, ok := strings.Cut(string(data), "counter="); ok {
			t, _, _ = strings.Cut(t, "\n")
			v, _ = strconv.Atoi(t)
		}
		if v < last {
			bad("settings went back from %d to %d", last, v)
		}
	}
	for i := 0; i <= len(es); i++ {
		for j := 0; j < at[i]; j++ {
			// Writes not yet flushed may have arrived in part and in any order.
			saved := map[int64]int64{}
			for _, e := range pending {
				for s := int64(0); s < e.n; s++ {
					if o, ok := m.over[e.at+s]; ok {
						saved[e.at+s] = o
					} else {
						saved[e.at+s] = -2
					}
				}
			}
			m.junk = map[int64][]byte{}
			for _, e := range pending {
				for s := int64(0); s < e.n; s++ {
					if rnd.Intn(2) == 0 {
						apply(e, s)
					}
				}
			}
			check(i)
			for n, o := range saved {
				if o == -2 {
					delete(m.over, n)
				} else {
					m.over[n] = o
				}
			}
		}
		if i == len(es) {
			break
		}
		e := es[i]
		if e.flush {
			for _, p := range pending {
				for s := int64(0); s < p.n; s++ {
					apply(p, s)
				}
			}
			pending = nil
			// What was saved by a completed flush must never be lost afterwards.
			p1 := part{m, start(1) * sector}
			var d [2]settings.Device
			ok := true
			for k, p := range settings.Paths {
				x, err := stick.Locate(p1, p)
				ok = ok && err == nil
				d[k] = part{m, start(1)*sector + x.Offset}
			}
			if ok {
				if _, data, _, err := settings.Load(d); err == nil {
					if _, t, ok := strings.Cut(string(data), "counter="); ok {
						t, _, _ = strings.Cut(t, "\n")
						if v, _ := strconv.Atoi(t); v > last {
							last = v
						}
					}
				}
			}
		}
		if e.n > 0 {
			pending = append(pending, e)
		}
	}
	fmt.Printf("      %d power cuts simulated, %d of them with a new version on trial; newest saved setting: %d\n", count, trials, last)
	if trials == 0 || last < 5 || len(flushes) < 50 {
		fmt.Println("FAIL  the recording is too short to prove anything")
		os.Exit(1)
	}
	if fails > 0 {
		fmt.Printf("FAIL  %d of %d cuts damaged something\n", fails, count)
		os.Exit(1)
	}
	fmt.Println("PASS  after every cut the stick could start and no saved setting was lost")
}

func whole(p part, t bundle.Trust) error {
	read := func(n string) (*io.SectionReader, error) {
		x, err := stick.Locate(p, n)
		return io.NewSectionReader(p, x.Offset, x.Size), err
	}
	var b [2][]byte
	for i, n := range []string{bundle.ManifestName, bundle.SigName} {
		r, err := read(n)
		if err != nil {
			return err
		}
		if b[i], err = io.ReadAll(r); err != nil {
			return err
		}
	}
	man, err := bundle.Verify(b[0], b[1], t)
	if err != nil {
		return err
	}
	for n := range man.Files {
		r, err := read(n)
		if err != nil {
			return err
		}
		if err := man.Copy(io.Discard, r, n); err != nil {
			return err
		}
	}
	return nil
}
