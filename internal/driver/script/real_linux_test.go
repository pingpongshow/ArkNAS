package script

import (
	"os"
	"strconv"
	"sync"
	"syscall"
	"testing"
	"time"

	"arrayinspect/internal/driver"
)

// TestReal runs every script on the real driver and on the simulation. It only
// runs where ARKNAS_ARRAY_TEST names a scratch folder, in a test machine:
// test/os/simulated.py sets that up.
func TestReal(t *testing.T) {
	dir := os.Getenv("ARKNAS_ARRAY_TEST")
	if dir == "" {
		t.Skip("needs the real driver in a test machine")
	}
	n, _ := strconv.Atoi(os.Getenv("ARKNAS_ARRAY_RANDOM"))
	for _, s := range scripts(n) {
		t.Run(s.Name, func(t *testing.T) {
			text := s.text()
			want, err := Run(NewSimBench(), text)
			if err != nil {
				t.Fatal("simulation: ", err)
			}
			b, err := NewRealBench(dir)
			if err != nil {
				t.Fatal(err)
			}
			run("dmesg", "-C")
			got, err := Run(b, text)
			if e := b.Close(); e != nil {
				t.Error("cleaning up: ", e)
			}
			if *update && err == nil {
				if err := os.WriteFile(file(s.Name), []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if err != nil {
				t.Error("real driver: ", err)
			}
			if !zerosIntact() {
				t.Error("the system's shared zeros are damaged")
			}
			same(t, got, want, "real driver", "simulation")
			if t.Failed() {
				log, _ := run("sh", "-c", "dmesg | tail -60")
				t.Log(log)
			}
		})
	}
}

// zerosIntact reports whether untouched memory still reads as zeros.
func zerosIntact() bool {
	m, err := syscall.Mmap(-1, 0, 4096, syscall.PROT_READ, syscall.MAP_PRIVATE|syscall.MAP_ANON)
	if err != nil {
		return false
	}
	defer syscall.Munmap(m)
	for _, b := range m {
		if b != 0 {
			return false
		}
	}
	return true
}

// TestSpoil shows that what the simulation calls damage really is. The system
// must be thrown away afterwards.
func TestSpoil(t *testing.T) {
	name := os.Getenv("ARKNAS_ARRAY_SPOIL")
	if os.Getenv("ARKNAS_ARRAY_TEST") == "" || name == "" {
		t.Skip("damages the system")
	}
	for _, s := range Spoils {
		if s.Name != name {
			continue
		}
		b, err := NewRealBench(os.Getenv("ARKNAS_ARRAY_TEST"))
		if err != nil {
			t.Fatal(err)
		}
		before := zerosIntact()
		Run(b, s.Text)
		os.Stdout.WriteString("RESULT " + name + " before=" + strconv.FormatBool(before) + " after=" + strconv.FormatBool(zerosIntact()) + "\n")
	}
}

// TestCrash shows that the sequence the simulation calls a crash really is one.
func TestCrash(t *testing.T) {
	if os.Getenv("ARKNAS_ARRAY_TEST") == "" || os.Getenv("ARKNAS_ARRAY_CRASH") == "" {
		t.Skip("brings down the system")
	}
	b, err := NewRealBench(os.Getenv("ARKNAS_ARRAY_TEST"))
	if err != nil {
		t.Fatal(err)
	}
	out, err := Run(b, Crashes.Text)
	t.Log(out, err)
}

// TestHastyStatus counts checks that end at once, with success, because someone
// read the status while they were starting. Without our fix to the driver, 8 of
// 300 were lost. See RealBench.Command.
func TestHastyStatus(t *testing.T) {
	if os.Getenv("ARKNAS_ARRAY_TEST") == "" || os.Getenv("ARKNAS_ARRAY_HASTY") == "" {
		t.Skip("needs the real driver in a test machine")
	}
	const tries = 1000
	for _, hasty := range []bool{true, false} {
		b, err := NewRealBench(os.Getenv("ARKNAS_ARRAY_TEST"))
		if err != nil {
			t.Fatal(err)
		}
		b.hasty = hasty
		if _, err := Run(b, "disk p 4096\ndisk a 4096\ndisk b 4096\npoke p 5 1 1\nload empty\ncmd set invalidslot 98 29\nput 0 p\nput 1 a\nput 2 b\ncmd start NEW_ARRAY\n"); err != nil {
			t.Fatal(err)
		}
		skipped, refused, lost := 0, 0, 0
		for i := 0; i < tries; i++ {
			before, err := driver.Get(b)
			if err != nil {
				t.Fatal(err)
			}
			stop := make(chan bool)
			var readers sync.WaitGroup
			for range 3 * map[bool]int{true: 1}[hasty] { // like several monitoring programs
				readers.Add(1)
				go func() {
					defer readers.Done()
					for {
						select {
						case <-stop:
							return
						default:
							b.Status()
						}
					}
				}()
			}
			err = b.Command("check NOCORRECT")
			time.Sleep(20 * time.Millisecond)
			close(stop)
			readers.Wait()
			if err != nil {
				refused++
				continue
			}
			started := false
			for end := time.Now().Add(2 * time.Second); time.Now().Before(end) && !started; time.Sleep(10 * time.Millisecond) {
				now, err := driver.Get(b)
				started = err == nil && !now.Syncing() && now.Events >= before.Events+2
			}
			if !started {
				lost++
				continue
			}
			after, _ := driver.Get(b)
			if after.SyncExit == 0 && after.SyncErrors == 0 { // there is one bad block to find
				skipped++
			}
		}
		t.Logf("RESULT reading the status at once: %v. Checks that did nothing but reported success: %d of %d (also %d refused, %d never started)", hasty, skipped, tries, refused, lost)
		if skipped+refused+lost != 0 {
			t.Error("checks were lost; is os/kernel/patches/nonraid-rebuild-size.patch in the driver?")
		}
		b.Close()
	}
}
