// Package script runs small array scripts on the real or the simulated driver
// and writes down everything that can be observed. If both transcripts match,
// the simulation behaves like the driver for that script.
//
// Operations, one per line ("#" starts a comment):
//
//	disk A KB [slow]      create a test disk with KB usable blocks of 1 KB
//	gone A / back A       unplug it, plug it in again
//	load keep|empty|damaged|v1   load the driver with that array file; v1 turns
//	                      it into the older format first
//	cmd ...               send a command, then read the status
//	blind ...             send a command without reading the status
//	put SLOT A [erased] [ID]  assign a disk the normal way
//	none SLOT             assign "no disk"
//	partly                let a check get somewhere in the middle
//	wait                  wait until the check, rebuild or clear has ended
//	write SLOT BLOCK N SEED, read SLOT BLOCK N    through the array, 4 KB blocks
//	poke A BLOCK N SEED, raw A BLOCK N            directly on the disk
//	fresh                 make the driver forget blocks it has in memory
//	hold SLOT / release SLOT   keep the array device open
//	file                  decode the array file the driver wrote
package script

import (
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"math/rand"
	"strconv"
	"strings"
	"syscall"

	"arrayinspect/internal/driver"
	"arrayinspect/internal/superblock"
)

// Offset is where test disks' usable area starts, in 512-byte sectors.
const Offset = 64

// Recorded is how many random scripts have transcripts in testdata.
const Recorded = 40

type ReadWriter interface {
	io.ReaderAt
	io.WriterAt
}

// Device is an opened array device.
type Device interface {
	ReadWriter
	io.Closer
}

// Bench is a place where scripts can run.
type Bench interface {
	driver.Driver
	NewDisk(name string, bytes int64, slow bool) error
	Disk(name string) ReadWriter
	Plug(name string, in bool) error
	Load(file []byte) error // unloads first
	File() []byte
	Open(slot int) (Device, error)
	Partly() error
	Wait(since int) error // since is the event count before the check was sent
	Close() error
}

var names = []struct {
	e syscall.Errno
	n string
}{{syscall.EINVAL, "EINVAL"}, {syscall.EPERM, "EPERM"}, {syscall.EBUSY, "EBUSY"}, {syscall.ENOENT, "ENOENT"}, {syscall.EIO, "EIO"}}

func result(err error) string {
	if err == nil {
		return "ok"
	}
	for _, x := range names {
		if errors.Is(err, x.e) {
			return x.n
		}
	}
	return "error: " + err.Error()
}

// View is the part of the status that must match. Times, event statistics that
// depend on caching, and the exact place an interrupted check stopped may differ.
func View(text string) []string {
	var out []string
	cutShort := !strings.Contains("\n"+text, "\nsbSyncExit=0\n")
	for _, l := range strings.Split(strings.TrimSpace(text), "\n") {
		k, v, _ := strings.Cut(l, "=")
		switch strings.SplitN(k, ".", 2)[0] {
		case "sbName", "sbCreated", "sbUpdated", "sbSynced", "sbSynced2", "rdevReads", "rdevWrites", "mdResyncDt", "mdResyncDb", "diskNumber", "rdevNumber":
			continue
		case "mdResyncPos":
			if v != "0" {
				l = k + "=partway"
			}
		case "rdevNumErrors":
			if cutShort && v != "0" { // it depends on how much was under way
				l = k + "=some"
			}
		}
		out = append(out, l)
	}
	return out
}

func pattern(seed int64, n int) []byte {
	b := make([]byte, n)
	if seed != 0 {
		rand.New(rand.NewSource(seed)).Read(b)
	}
	return b
}

// Runner carries out operations one at a time.
type Runner struct {
	B    Bench
	Out  strings.Builder
	last map[string]string
	size map[string]int64
	held map[int]Device
	seen int // event count before the latest check
}

func NewRunner(b Bench) *Runner {
	return &Runner{B: b, last: map[string]string{}, size: map[string]int64{}, held: map[int]Device{}}
}

func (r *Runner) say(f string, a ...any) { fmt.Fprintf(&r.Out, "    "+f+"\n", a...) }

// status writes the lines that changed since the last time.
func (r *Runner) status() {
	t, err := r.B.Status()
	if err != nil {
		r.say("status: %s", result(err))
		return
	}
	if _, err := driver.Parse(t); err != nil {
		r.say("status can't be parsed: %v", err)
	}
	for _, l := range View(t) {
		k, v, _ := strings.Cut(l, "=")
		if old, ok := r.last[k]; !ok && (v == "" || v == "0" || v == driver.DiskNone) || ok && old == v {
			r.last[k] = v
			continue
		}
		r.last[k] = v
		r.say("%s", l)
	}
}

// Do carries out one line.
func (r *Runner) Do(line string) error {
	line, _, _ = strings.Cut(line, "#")
	f := strings.Fields(line)
	if len(f) == 0 {
		return nil
	}
	fmt.Fprintf(&r.Out, "> %s\n", strings.Join(f, " "))
	num := func(i int) int64 {
		if i >= len(f) {
			return 0
		}
		n, _ := strconv.ParseInt(f[i], 10, 64)
		return n
	}
	rest := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), f[0]))
	const kb = 1024
	switch f[0] {
	case "disk":
		r.size[f[1]] = num(2)
		return r.B.NewDisk("ark-"+f[1], num(2)*kb+Offset*512, len(f) > 3)
	case "gone", "back":
		return r.B.Plug("ark-"+f[1], f[0] == "back")
	case "load":
		file := []byte(nil)
		if f[1] != "empty" {
			file = r.B.File()
		}
		if f[1] == "damaged" && len(file) > 200 {
			file = append([]byte(nil), file...)
			file[200] ^= 1
		}
		if f[1] == "v1" {
			if file = oldFormat(file); file == nil {
				return errors.New("no array file to convert")
			}
		}
		for s, d := range r.held {
			d.Close()
			delete(r.held, s)
		}
		if err := r.B.Load(file); err != nil {
			return err
		}
		r.last = map[string]string{}
		r.status()
	case "cmd", "blind":
		if f[0] == "cmd" && f[1] == "check" {
			if st, err := driver.Get(r.B); err == nil {
				r.seen = st.Events
			}
		}
		err := r.B.Command(rest)
		r.say("%s", result(err))
		if f[0] == "cmd" && f[1] != "check" { // a check runs on by itself; "wait" looks
			r.status()
		}
	case "put":
		erased, id := 0, "Maker_"+f[2]
		for _, x := range f[3:] {
			if x == "erased" {
				erased = 1
			} else {
				id = x
			}
		}
		err := r.B.Command(fmt.Sprintf("import %s ark-%s %d %d %d %s", f[1], f[2], Offset, r.size[f[2]], erased, id))
		r.say("%s", result(err))
		r.status()
	case "none":
		r.say("%s", result(r.B.Command("import "+f[1]+" '' 0 0 0 ''")))
		r.status()
	case "partly":
		return r.B.Partly()
	case "wait":
		if err := r.B.Wait(r.seen); err != nil {
			return err
		}
		r.status()
	case "write", "read":
		d, err := r.B.Open(int(num(1)))
		if err != nil {
			r.say("%s", result(err))
			return nil
		}
		n := int(num(3)) * driver.BlockSize
		if f[0] == "write" {
			_, err = d.WriteAt(pattern(num(4), n), num(2)*driver.BlockSize)
			d.Close()
			r.say("%s", result(err))
		} else {
			b := make([]byte, n)
			_, err = d.ReadAt(b, num(2)*driver.BlockSize)
			d.Close()
			if err != nil {
				r.say("%s", result(err))
			} else {
				r.say("%08x", crc32.ChecksumIEEE(b))
			}
		}
		r.status()
	case "poke":
		_, err := r.B.Disk("ark-"+f[1]).WriteAt(pattern(num(4), int(num(3))*driver.BlockSize), Offset*512+num(2)*driver.BlockSize)
		return err
	case "raw":
		b := make([]byte, int(num(3))*driver.BlockSize)
		if _, err := r.B.Disk("ark-"+f[1]).ReadAt(b, Offset*512+num(2)*driver.BlockSize); err != nil {
			return err
		}
		r.say("%08x", crc32.ChecksumIEEE(b))
	case "fresh":
		for _, n := range []string{"0", "1280"} {
			if err := r.B.Command("set md_num_stripes " + n); err != nil {
				return err
			}
		}
	case "hold":
		d, err := r.B.Open(int(num(1)))
		r.say("%s", result(err))
		if err == nil {
			r.held[int(num(1))] = d
		}
	case "release":
		if d := r.held[int(num(1))]; d != nil {
			d.Close()
			delete(r.held, int(num(1)))
		}
	case "file":
		sb, err := superblock.Parse(r.B.File())
		if err != nil {
			r.say("array file: %v", err)
			return nil
		}
		r.say("events %d, width %d, label %q, clean %v, sync errors %d, exit %d", sb.Events, sb.NumDisks, sb.Label, sb.Clean, sb.SyncErrors, sb.SyncExit)
		for _, d := range sb.Disks {
			if d.State != 0 || d.SizeKB != 0 || d.ID != "" {
				r.say("%s: state %d, %d KB, %q", d.Name(), d.State, d.SizeKB, d.ID)
			}
		}
	default:
		return fmt.Errorf("unknown operation %q", f[0])
	}
	return nil
}

// Run carries out a whole script on a fresh bench and returns the transcript.
func Run(b Bench, text string) (string, error) {
	r := NewRunner(b)
	defer func() {
		for _, d := range r.held {
			d.Close()
		}
	}()
	for i, l := range strings.Split(text, "\n") {
		if err := r.Do(l); err != nil {
			return r.Out.String(), fmt.Errorf("line %d (%s): %w", i+1, l, err)
		}
	}
	return r.Out.String(), nil
}

// oldFormat rewrites an array file the way versions before 2 stored it: sizes
// in 32 bits, and model and serial in separate fields padded with spaces.
func oldFormat(file []byte) []byte {
	sb, err := superblock.Parse(file)
	if err != nil {
		return nil
	}
	out := append([]byte(nil), file...)
	le := binary.LittleEndian
	le.PutUint32(out[4:], 1)
	clear(out[52:128])
	for i, d := range sb.Disks {
		o := out[128*(i+1):][:128]
		clear(o[16:])
		le.PutUint32(o[16:], uint32(d.SizeKB))
		if d.ID != "" {
			model, ser, _ := strings.Cut(d.ID, "_")
			copy(o[20:60], fmt.Sprintf("%-40s", model))
			copy(o[60:80], fmt.Sprintf("%-20s", ser))
		}
	}
	le.PutUint32(out[16:], superblock.Checksum(out))
	return out
}
