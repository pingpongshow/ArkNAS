package mnt

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

// Open lists the files below a folder that programs have open, in the folder's own
// filesystem and through the shares. With writing it lists only those that can be changed
// this way. Who it is isn't said: for files in shares that is always the same program. If like
// is given, only files in the same filesystem as this place count.
func Open(dir string, writing bool, like string) (out []string) {
	var dev uint64
	if like != "" {
		dev = device(like)
	}
	procs, _ := filepath.Glob("/proc/[0-9]*")
	for _, p := range procs {
		es, err := os.ReadDir(p + "/fd")
		if err != nil {
			continue // it has just ended
		}
		for _, e := range es {
			t, err := os.Readlink(p + "/fd/" + e.Name())
			if err != nil || t != dir && !strings.HasPrefix(t, dir+"/") {
				continue
			}
			b, _ := os.ReadFile(p + "/fdinfo/" + e.Name())
			if path, write := flags(string(b)); path || writing && !write { // only its name is held, not the file
				continue
			}
			if like != "" && device(p+"/fd/"+e.Name()) != dev {
				continue
			}
			out = append(out, strings.TrimSuffix(t, " (deleted)"))
		}
		if t, err := os.Readlink(p + "/cwd"); err == nil && !writing && like == "" && (t == dir || strings.HasPrefix(t, dir+"/")) {
			name, _ := os.ReadFile(p + "/comm")
			out = append(out, fmt.Sprintf("%s (%s)", t, strings.TrimSpace(string(name))))
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func device(p string) uint64 {
	var s syscall.Stat_t
	if syscall.Stat(p, &s) != nil {
		return 0
	}
	return uint64(s.Dev)
}

// flags reads how a file was opened.
func flags(info string) (path, write bool) {
	for _, l := range strings.Split(info, "\n") {
		if f := strings.Fields(l); len(f) == 2 && f[0] == "flags:" {
			n, _ := strconv.ParseUint(f[1], 8, 64)
			return n&0o10000000 != 0, n&3 != 0
		}
	}
	return false, true
}
