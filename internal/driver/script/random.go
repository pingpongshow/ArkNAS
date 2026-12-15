package script

import (
	"fmt"
	"math/rand"
	"strings"

	"arrayinspect/internal/driver"
)

// Random makes a script of n steps. It follows along on the simulation to stay
// mostly sensible, but also does unwise things on purpose. Anything whose result
// depends on timing inside the real driver is left out.
func Random(seed int64, n int) string {
	rnd := rand.New(rand.NewSource(seed))
	pick := func(s ...string) string { return s[rnd.Intn(len(s))] }
	r := NewRunner(NewSimBench())
	var out strings.Builder
	do := func(f string, a ...any) {
		l := fmt.Sprintf(f, a...)
		out.WriteString(l + "\n")
		if err := r.Do(l); err != nil {
			panic(err)
		}
	}
	size := map[string]int{"a": 4096, "b": 4096, "c": 2048, "d": 6144, "e": 8192, "f": 8192, "g": 8192}
	names := []string{"a", "b", "c", "d", "e", "f", "g"}
	for _, d := range names {
		do("disk %s %d", d, size[d])
	}
	slots := []int{0, 1, 2, 3, driver.SlotQ}
	where := map[int]string{0: pick("e", "f"), 1: pick("a", "b"), 2: pick("c", "d")}
	if rnd.Intn(2) == 0 {
		where[driver.SlotQ] = "g"
	}
	if rnd.Intn(8) == 0 {
		delete(where, 0)
	}
	assign := func() {
		for _, s := range slots {
			if where[s] != "" {
				do("put %d %s", s, where[s])
			} else {
				do("none %d", s)
			}
		}
	}
	dirty := false // parity may not match, so a lucky disk error would change the count
	do("load empty")
	assign()
	for i := 0; i < n; i++ {
		st, err := driver.Get(r.B)
		if err != nil {
			panic(err)
		}
		if st.State == driver.Started && st.SyncExit != 0 {
			do("cmd stop") // the error counts now depend on timing: reset them
			do("load keep")
			assign()
			continue
		}
		if st.State != driver.Started {
			lost := false
			for _, m := range st.Slot {
				lost = lost || m.State&2 != 0 && m.MemberKB == 0
			}
			if lost && st.State == driver.Stopped {
				do("load keep") // starting now would crash the real driver
				assign()
				continue
			}
			switch x := rnd.Intn(20); {
			case x < 9:
				do("cmd start %s", st.State)
			case x < 13: // change one slot, then start over with a fresh driver
				s := slots[rnd.Intn(len(slots))]
				where[s] = ""
				free := ""
				for _, j := range rnd.Perm(len(names)) {
					used := false
					for _, w := range where {
						used = used || w == names[j]
					}
					if !used {
						free = names[j]
						break
					}
				}
				if rnd.Intn(3) > 0 {
					where[s] = free
				}
				do("load keep")
				assign()
			case x < 15: // the same without starting over
				s := slots[rnd.Intn(len(slots))]
				if where[s] != "" && rnd.Intn(2) == 0 {
					do("put %d %s", s, where[s])
				} else {
					do("none %d", s)
				}
			case x < 16:
				do("poke %s %d 1 %d", names[rnd.Intn(len(names))], rnd.Intn(512), rnd.Int63n(1e6)+1)
				dirty = true
			case x < 17:
				do("cmd %s", pick("start", "stop", "check", "nocheck", "start NEW_ARRAY", "label L"+pick("1", "2")))
			case x < 18 && rnd.Intn(4) == 0:
				do("load empty")
				assign()
				dirty = true
			default:
				do("load keep")
				assign()
			}
			continue
		}
		var data, errorable []int
		for s := range st.Slot {
			if st.Slot[s].State == 7 && st.Slot[s].MemberKB != 0 {
				errorable = append(errorable, s)
			}
			if s > 0 && s < driver.SlotQ && st.Slot[s].Device != "" {
				data = append(data, s)
			}
		}
		slot := func() int {
			if len(data) == 0 {
				return 1
			}
			return data[rnd.Intn(len(data))]
		}
		at := func(s int) int { return rnd.Intn(max(1, int(st.Slot[s].SizeKB/4))) }
		switch x := rnd.Intn(24); {
		case x < 6:
			s := slot()
			do("write %d %d 1 %d", s, at(s), rnd.Int63n(1e6)+1)
		case x < 10:
			s := slot()
			do("read %d %d 1", s, at(s))
		case x < 15:
			fix := pick("CORRECT", "NOCORRECT", "NOCORRECT")
			if st.ResyncSizeKB == 0 {
				do("cmd check %s", fix)
				continue
			}
			do("fresh") // blocks in memory can cause false alarms when disks are out
			do("cmd check %s", fix)
			do("wait")
			dirty = dirty && (fix != "CORRECT" || !strings.HasPrefix(st.Action, "check"))
		case x < 17 && len(errorable) > 0 && !dirty && strings.HasPrefix(st.Action, "check"):
			do("fresh")
			do("cmd set rderror %d", errorable[rnd.Intn(len(errorable))])
			do("cmd check NOCORRECT")
			do("wait")
			do("fresh")
		case x < 18 && len(errorable) > 0 && rnd.Intn(2) == 0:
			s := errorable[rnd.Intn(len(errorable))]
			if s == 0 || s == driver.SlotQ {
				s = slot()
			}
			if st.Slot[s].State == 7 {
				do("fresh")
				do("cmd set wrerror %d", s)
				do("write %d %d 1 %d", s, at(s), rnd.Int63n(1e6)+1)
				do("fresh")
			}
		case x < 19:
			do("cmd %s", pick("start", "nocheck", "check RESUME", "label x", "set md_write_method 1", "set md_write_method 0"))
		case x < 20:
			do("file")
		default:
			do("cmd stop")
			if rnd.Intn(3) > 0 {
				do("load keep")
				assign()
			}
		}
	}
	return out.String()
}
