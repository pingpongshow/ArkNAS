package array

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"time"
)

// The journal records each change before and after every step, so that after a
// power cut we know what was attempted. It is a ring of fixed-size records at a
// fixed place, kept twice. Each record is written and flushed to the first copy,
// then to the second. A cheap stick may garble everything near a write that was
// cut short, so the copies are far apart and one of them is always intact.
const (
	recordSize  = 4096
	ringRecords = 512
	copyGap     = 4 << 20
	// JournalSize is the space both copies need.
	JournalSize = copyGap + recordSize*ringRecords
	// maxSteps keeps one change far from overwriting its own beginning.
	maxSteps = 100
)

// JournalPath is the journal's place on the boot stick.
const JournalPath = "config/journal.bin"

// Device holds the journal.
type Device interface {
	io.ReaderAt
	io.WriterAt
	Sync() error
}

// Kind says what a record is about.
type Kind string

const (
	Begin   Kind = "begin"   // the change was confirmed
	Doing   Kind = "doing"   // a step is about to run
	Did     Kind = "did"     // that step finished and was checked
	Done    Kind = "done"    // the whole change finished
	Failed  Kind = "failed"  // a step failed and the array is exactly as it was before
	Stuck   Kind = "stuck"   // a step failed partway; someone must look into it
	Settled Kind = "settled" // someone looked into a change that was cut short
)

// Record is one journal entry.
type Record struct {
	Seq     uint64    `json:"seq"`
	Time    time.Time `json:"time"`
	Op      uint64    `json:"op"` // the Seq of the change's Begin
	Kind    Kind      `json:"kind"`
	Command Command   `json:"command,omitempty"`
	Args    Args      `json:"args,omitempty"`
	Step    int       `json:"step,omitempty"`
	Text    string    `json:"text,omitempty"`
	Before  string    `json:"before,omitempty"` // fingerprint of the array before the step
	Expect  State     `json:"expect,omitempty"` // state the step should lead to
}

// Journal is open for adding.
type Journal struct {
	d    Device
	recs []Record
	next uint64
	// Broken is set when a write failed. From then on only a few things are allowed;
	// see stickless.
	broken error
}

var journalMagic = []byte("ArkJrnl1")

func encode(r Record) ([]byte, error) {
	j, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	b := make([]byte, recordSize)
	const head = 8 + 8 + 4
	if len(j) > recordSize-head-sha256.Size {
		return nil, errors.New("the journal entry is too long")
	}
	copy(b, journalMagic)
	binary.LittleEndian.PutUint64(b[8:], r.Seq)
	binary.LittleEndian.PutUint32(b[16:], uint32(len(j)))
	copy(b[head:], j)
	h := sha256.Sum256(b[:recordSize-sha256.Size])
	copy(b[recordSize-sha256.Size:], h[:])
	return b, nil
}

func decode(b []byte) (r Record, ok bool) {
	if !bytes.HasPrefix(b, journalMagic) {
		return r, false
	}
	h := sha256.Sum256(b[:recordSize-sha256.Size])
	if !bytes.Equal(h[:], b[recordSize-sha256.Size:]) {
		return r, false
	}
	n := int(binary.LittleEndian.Uint32(b[16:]))
	if n > recordSize-20-sha256.Size || json.Unmarshal(b[20:20+n], &r) != nil {
		return r, false
	}
	return r, r.Seq == binary.LittleEndian.Uint64(b[8:])
}

// OpenJournal reads both copies, merges them and repairs the one that is behind.
func OpenJournal(d Device) (*Journal, error) {
	found, raw := map[uint64]Record{}, [2][]byte{}
	for c := range raw {
		raw[c] = make([]byte, recordSize*ringRecords)
		if _, err := d.ReadAt(raw[c], int64(c*copyGap)); err != nil && !errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("the journal can't be read: %w", err)
		}
		for i := 0; i < ringRecords; i++ {
			if r, ok := decode(raw[c][i*recordSize : (i+1)*recordSize]); ok && r.Seq%ringRecords == uint64(i) {
				found[r.Seq] = r
			}
		}
	}
	j := &Journal{d: d, next: 1}
	for _, r := range found {
		j.recs = append(j.recs, r)
		j.next = max(j.next, r.Seq+1)
	}
	slices.SortFunc(j.recs, func(a, b Record) int { return int(int64(a.Seq - b.Seq)) })
	// Only the last unbroken run counts; older leftovers may have gaps.
	for i := len(j.recs) - 1; i > 0; i-- {
		if j.recs[i-1].Seq+1 != j.recs[i].Seq {
			j.recs = j.recs[i:]
			break
		}
	}
	for _, r := range j.recs {
		b, err := encode(r)
		if err != nil {
			return nil, err
		}
		at := int(r.Seq%ringRecords) * recordSize
		for c := range raw {
			if bytes.Equal(b, raw[c][at:at+recordSize]) {
				continue
			}
			if err := j.put(c, r.Seq, b); err != nil {
				return nil, err
			}
		}
	}
	return j, nil
}

func (j *Journal) put(c int, seq uint64, b []byte) error {
	if _, err := j.d.WriteAt(b, int64(c*copyGap)+int64(seq%ringRecords)*recordSize); err != nil {
		return fmt.Errorf("the journal can't be written: %w", err)
	}
	if err := j.d.Sync(); err != nil {
		return fmt.Errorf("the journal can't be written: %w", err)
	}
	return nil
}

// Add stores a record in both copies before returning.
func (j *Journal) Add(r Record) (Record, error) {
	r.Seq = j.next
	if r.Kind == Begin {
		r.Op = r.Seq
	}
	r.Time = r.Time.UTC().Round(time.Millisecond)
	b, err := encode(r)
	if err != nil {
		return r, err
	}
	// Once the stick is known to be broken, the few changes that are still allowed
	// are recorded in memory only, until Move finds a place for them.
	for c := 0; c < 2 && j.broken == nil; c++ {
		if err := j.put(c, r.Seq, b); err != nil {
			j.broken = err
			return r, err
		}
	}
	j.next++
	j.recs = append(j.recs, r)
	if len(j.recs) > ringRecords {
		j.recs = slices.Delete(j.recs, 0, len(j.recs)-ringRecords)
	}
	return r, nil
}

// Records returns everything remembered, oldest first.
func (j *Journal) Records() []Record { return slices.Clone(j.recs) }

// Unfinished returns the records of a change that was cut short, or nil.
func (j *Journal) Unfinished() []Record {
	if len(j.recs) == 0 {
		return nil
	}
	last := j.recs[len(j.recs)-1]
	if last.Kind == Done || last.Kind == Failed || last.Kind == Settled {
		return nil
	}
	i := slices.IndexFunc(j.recs, func(r Record) bool { return r.Op == last.Op })
	return slices.Clone(j.recs[i:])
}
