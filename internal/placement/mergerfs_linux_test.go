package placement

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Our changed mergerfs has to choose the same disk as the reference, on real filesystems.
// It needs root and a container of its own: test/shares.sh runs it.
func TestMergerfsChoosesTheSame(t *testing.T) {
	bin := os.Getenv("MERGERFS")
	if bin == "" {
		t.Skip("MERGERFS isn't set")
	}
	total, _ := strconv.Atoi(os.Getenv("OPERATIONS"))
	seed, _ := strconv.ParseUint(os.Getenv("SEED"), 10, 64)
	rnd := rand.New(rand.NewPCG(seed, 1))
	done, counts, full, pooled := 0, map[string]int{}, 0, 0
	for world := 0; done < total; world++ {
		done += compare(t, bin, rnd, min(total-done, 5000), counts, &full, &pooled)
		if t.Failed() {
			t.Fatalf("seed %d, world %d", seed, world)
		}
	}
	t.Logf("%d operations: %v, %d had no room, %d went to a pool", done, counts, full, pooled)
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func compare(t *testing.T, bin string, rnd *rand.Rand, ops int, counts map[string]int, full, pooled *int) int {
	base := t.TempDir()
	top := base + "/user"
	must(t, os.Mkdir(top, 0o755))
	var slots []int
	var branches []string
	mount := func(name string, mb int) {
		d := base + "/" + name
		must(t, os.Mkdir(d, 0o755))
		must(t, syscall.Mount("tmpfs", d, "tmpfs", 0, fmt.Sprintf("size=%dm", mb)))
		t.Cleanup(func() { syscall.Unmount(d, syscall.MNT_DETACH) })
		branches = append(branches, d)
	}
	pools := []Pool{{Name: "cache"}, {Name: "fast"}}
	for _, p := range pools {
		mount(p.Name, 4+rnd.IntN(12))
	}
	for n := range 2 + rnd.IntN(5) {
		slots = append(slots, n+1+n/2) // with gaps
		mount(fmt.Sprintf("disk%d", slots[n]), 4+rnd.IntN(24))
	}
	names := []string{"Movies", "TV shows", "50%\tand*", "Ünicode", "Unknown"}
	var shares map[string]Share
	var rest Share
	var global DiskSet
	some := func() (out []int) {
		for _, n := range slots {
			if rnd.IntN(3) == 0 {
				out = append(out, n)
			}
		}
		return out
	}
	set := func() DiskSet {
		switch rnd.IntN(4) {
		case 0:
			return DiskSet{Include: some()}
		case 1:
			return DiskSet{Exclude: some()}
		}
		return DiskSet{}
	}
	random := func() Share {
		s := Share{Method: Method(rnd.IntN(3)), Split: rnd.IntN(5) - 1, MinFree: rnd.Int64N(3) * rnd.Int64N(4<<20), Disks: set()}
		switch rnd.IntN(5) {
		case 0:
			s.First = "cache"
		case 1:
			s.First, s.Then = "cache", Nowhere
		case 2:
			s.First, s.Then = "fast", "cache"
		case 3:
			s.Then = Nowhere
		}
		return s
	}
	rules := base + "/shares"
	write := func() {
		shares, rest, global = map[string]Share{}, random(), DiskSet{}
		if rnd.IntN(3) == 0 {
			global = set()
		}
		for i := range pools {
			pools[i].MinFree = rnd.Int64N(2) * rnd.Int64N(4<<20)
		}
		for _, n := range names[:4] {
			shares[n] = random()
		}
		must(t, os.WriteFile(rules, []byte(Rules(slots, global, pools, shares, rest)), 0o644))
	}
	write()
	var said bytes.Buffer
	c := exec.Command(bin, "-f", "-o", "category.create=share,func.getattr=ff,moveonenospc=false,cache.files=off,shares="+rules, strings.Join(branches, ":"), top)
	c.Stdout, c.Stderr = &said, &said
	must(t, c.Start())
	defer func() {
		syscall.Unmount(top, 0)
		c.Wait()
	}()
	for i := 0; ; i++ {
		if _, err := os.Lstat(top + "/.mergerfs"); err == nil {
			break
		} else if i > 200 {
			t.Fatal("it doesn't start: ", said.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
	free := func(dir string) (size, left int64) {
		var st syscall.Statfs_t
		must(t, syscall.Statfs(dir, &st))
		return int64(st.Blocks) * st.Bsize, int64(st.Bavail) * st.Bsize
	}
	has := func(dir, p string) bool { _, err := os.Lstat(dir + "/" + p); return err == nil }
	above := func(dir, p string) map[string]bool {
		out := map[string]bool{}
		for p = parentOf(p); p != ""; p = parentOf(p) {
			if has(dir, p) {
				out[p] = true
			}
		}
		return out
	}
	expect := func(p string) (string, error) {
		a, q := Array{Global: global}, slices.Clone(pools)
		for _, n := range slots {
			d := fmt.Sprintf("%s/disk%d", base, n)
			size, left := free(d)
			a.Disks = append(a.Disks, Disk{Slot: n, Size: size, Free: left, Folders: above(d, p)})
		}
		for i := range q {
			_, q[i].Free = free(base + "/" + q[i].Name)
			q[i].Folders = above(base+"/"+q[i].Name, p)
		}
		s := rest
		if share, _, deep := strings.Cut(p, "/"); deep {
			if x, ok := shares[share]; ok {
				s = x
			}
		}
		c, err := Place(a, q, s, p)
		if c.Pool != "" {
			return c.Pool, err
		}
		return fmt.Sprintf("disk%d", c.Slot), err
	}
	where := func(p string) (out []string) {
		for _, b := range branches {
			if has(b, p) {
				out = append(out, filepath.Base(b))
			}
		}
		return out
	}
	folders, files := []string{""}, []string{}
	for i := range ops {
		dir := folders[rnd.IntN(len(folders))]
		p := strings.TrimPrefix(fmt.Sprintf("%s/%d", dir, i), "/")
		kind := []string{"folder", "file", "file", "file", "delete", "rename", "rules"}[rnd.IntN(7)]
		if dir == "" && (kind == "folder" || kind == "file") {
			if kind, p = "folder", names[rnd.IntN(len(names))]; slices.Contains(folders, p) {
				continue
			}
		}
		if kind == "rules" && rnd.IntN(20) > 0 || kind == "folder" && strings.Count(p, "/") > 5 {
			continue
		}
		counts[kind]++
		switch kind {
		case "folder", "file":
			want, err := expect(p)
			var got error
			var f *os.File
			if kind == "folder" {
				got = os.Mkdir(top+"/"+p, 0o755)
			} else if f, got = os.OpenFile(top+"/"+p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644); got == nil {
				files = append(files, p)
			}
			if errors.Is(err, ErrNoSpace) {
				if *full++; !errors.Is(got, syscall.ENOSPC) {
					t.Errorf("operation %d: %s %q: got %v, want: %v", i, kind, p, got, err)
				}
			} else if at := where(p); err != nil || got != nil || !slices.Equal(at, []string{want}) {
				t.Errorf("operation %d: %s %q: it is on %v (%v), want %s (%v)\n%s%s", i, kind, p, at, got, want, err, Rules(slots, global, pools, shares, rest), said.String())
			} else if !strings.HasPrefix(want, "disk") {
				*pooled++
			}
			if f != nil {
				f.Write(make([]byte, rnd.IntN(1<<20))) // the disk may be full
				f.Close()
			}
			if kind == "folder" && got == nil {
				folders = append(folders, p)
			}
		case "delete":
			for range min(len(files), 1+rnd.IntN(3)) {
				n := rnd.IntN(len(files))
				must(t, os.Remove(top+"/"+files[n]))
				files = slices.Delete(files, n, n+1)
			}
		case "rename": // a file stays on its disk, whatever the rules are
			if len(files) == 0 || dir == "" {
				continue
			}
			n := rnd.IntN(len(files))
			was := where(files[n])
			must(t, os.Rename(top+"/"+files[n], top+"/"+p))
			if at := where(p); !slices.Equal(at, was) || len(where(files[n])) > 0 {
				t.Errorf("operation %d: renamed from %v to %v", i, was, at)
			}
			files[n] = p
		case "rules":
			write()
			must(t, syscall.Setxattr(top+"/.mergerfs", "user.mergerfs.shares", []byte(rules), 0))
			must(t, os.WriteFile(rules+".bad", []byte("share\t*\tnonsense\n"), 0o644))
			if err := syscall.Setxattr(top+"/.mergerfs", "user.mergerfs.shares", []byte(rules+".bad"), 0); err == nil {
				t.Error("wrong rules were accepted")
			}
		}
		if t.Failed() {
			return i
		}
	}
	// Everything can be seen, and nothing is there twice.
	seen := map[string]int{}
	for _, b := range branches {
		filepath.WalkDir(b, func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				seen[strings.TrimPrefix(p, b+"/")]++
			}
			return err
		})
	}
	for _, f := range files {
		if _, err := os.Stat(top + "/" + f); err != nil || seen[f] != 1 {
			t.Errorf("%q: %v, %d times", f, err, seen[f])
		}
	}
	if len(seen) != len(files) {
		t.Errorf("%d files on the disks, want %d", len(seen), len(files))
	}
	return ops
}
