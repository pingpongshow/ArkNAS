// Package sysdir finds the folder "system", where the server keeps what it adds to itself,
// such as packages with drivers and Python's libraries.
//
// Where it is:
//  1. A pool or array disk that has a folder "system" already. If several have one, the one
//     with our files in it, such as packages, is taken first.
//  2. Otherwise a new one: on the pool with Docker's files if Docker is set up, else on the
//     first pool by name, else on the first disk of the array. These are fast, and stay on.
//
// Nothing is chosen while a pool or disk isn't open, because it may have the folder already.
// One on a disk of the array is moved to a pool once there is one (see OnArray and PoolFor):
// written to now and then, it would keep that disk and parity awake.
package sysdir

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
)

// Name is the folder's, at the top of a pool or disk. Like a share, it isn't shared on the network.
const Name = "system"

// Readme is the file that says what the folder is.
const Readme = "README.txt"

// Spot is a pool or a disk of the array.
type Spot struct {
	Name string // such as "data" or "disk1"
	Dir  string // where it's mounted, or "" while it isn't open
	Pool bool
}

// ours are what the server puts into the folder.
var ours = []string{"packages", "python", Readme}

// Pick says where the folder is, or should be made. has tells whether a path exists.
func Pick(spots []Spot, docker string, has func(path string) bool) (string, error) {
	order := slices.Clone(spots)
	rank := func(s Spot) int {
		switch {
		case s.Pool && s.Name == docker:
			return 0
		case s.Pool:
			return 1
		}
		return 2
	}
	slices.SortStableFunc(order, func(a, b Spot) int {
		if r := rank(a) - rank(b); r != 0 {
			return r
		}
		if a.Pool && b.Pool {
			return strings.Compare(a.Name, b.Name)
		}
		return 0 // disks stay in their order
	})
	var closed, found []string
	for _, s := range order {
		if s.Dir == "" {
			closed = append(closed, s.Name)
			continue
		}
		if d := filepath.Join(s.Dir, Name); has(d) {
			found = append(found, d)
		}
	}
	for _, d := range found {
		if slices.ContainsFunc(ours, func(n string) bool { return has(filepath.Join(d, n)) }) {
			return d, nil
		}
	}
	if len(found) > 0 {
		return found[0], nil
	}
	if len(closed) > 0 {
		return "", fmt.Errorf("%s isn't open yet, and may have the folder %s", strings.Join(closed, " and "), Name)
	}
	if len(order) == 0 {
		return "", errors.New("there is no pool or array yet")
	}
	return filepath.Join(order[0].Dir, Name), nil
}

var onArray = regexp.MustCompile(`^/mnt/disk[0-9]+/` + Name + `$`)

// OnArray says whether the folder is on a disk of the array, such as /mnt/disk1/system.
func OnArray(dir string) bool { return onArray.MatchString(dir) }

// PoolFor is the pool the folder goes to from the array: the one with Docker's files if it's
// open, else the first by name, or "" when none is open.
func PoolFor(open []string, docker string) string {
	if slices.Contains(open, docker) {
		return docker
	}
	if len(open) == 0 {
		return ""
	}
	return slices.Min(open)
}

const note = `This folder holds what ArkNAS adds to the system, such as the Nvidia
driver. ArkNAS loads it at every start.

Don't delete, move or rename this folder, or those drivers won't load
after a restart.

Don't share it on the network.

If something is lost, install the package again on the page Packages.
`

// Note writes the README into the folder if it's missing. It never follows a link.
func Note(dir string) error {
	f, err := os.OpenFile(filepath.Join(dir, Readme), os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o644)
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = f.WriteString(note)
	return errors.Join(err, f.Close())
}
