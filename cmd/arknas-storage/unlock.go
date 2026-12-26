//go:build linux

package main

import (
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"

	"arrayinspect/internal/array"
	"arrayinspect/internal/driver"
	"arrayinspect/internal/luks"
	"arrayinspect/internal/pool"
)

// locked is everything encrypted: the array's disks and the pools.
type locked struct {
	e *array.Engine
	y *array.System
	p *pool.Manager
}

func (l locked) disks() (vs []array.Vault) {
	s := l.e.View().Status
	if s == nil || s.State != driver.Started { // it asks again when the array runs
		return nil
	}
	vs, _ = l.y.Vaults(s)
	return slices.DeleteFunc(vs, func(v array.Vault) bool { return v.Damaged })
}

func (l locked) Waiting() (out []string) {
	if !l.y.KeptLocked() {
		for _, v := range l.disks() {
			if !v.Open {
				out = append(out, array.SlotName(v.Slot))
			}
		}
	}
	for _, n := range l.p.Waiting() {
		out = append(out, "pool "+n)
	}
	return out
}

func (l locked) Opened() (out []string) {
	for _, v := range l.disks() {
		if v.Open {
			out = append(out, array.SlotName(v.Slot))
		}
	}
	for _, n := range l.p.Opened() {
		out = append(out, "pool "+n)
	}
	return out
}

// lock restarts the computer, which closes everything cleanly, takes the keys out of memory
// and leaves the storage locked. anyway says that a parity check or rebuild doesn't hold it
// up. Those go on after the start, even if the disks are locked.
func (l locked) lock(anyway bool, note func()) (holds string, err error) {
	v := l.e.View()
	n := l.p.Changing()
	switch {
	case v.Busy || v.State == array.Unsettled:
		return "the array is being changed", nil
	case v.Adding != nil && v.Adding.Ended.IsZero(), v.Removing != nil && v.Removing.Ended.IsZero(), v.Swap != nil && v.Swap.Ended.IsZero(), v.Recrypt != nil:
		return "a disk of the array is being changed", nil
	case n != "":
		return "the pool " + n + " is being changed", nil
	case !anyway && v.Status != nil && v.Status.Syncing():
		return "a " + v.Work(), nil
	}
	note()
	out, err := exec.Command("systemctl", "--no-block", "reboot").CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("the restart failed: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return "", nil
}

func (l locked) Try(k luks.Secret) (opens, other []string, err error) {
	opens, other, err = l.p.Try(k)
	if s := l.e.View().Status; s != nil && err == nil {
		vs, e := l.y.Vaults(s)
		if e != nil {
			return nil, nil, e
		}
		for _, v := range vs {
			if v.Damaged {
				continue
			}
			switch e := l.y.Try(s, v.Slot, k); {
			case e == nil:
				opens = append(opens, array.SlotName(v.Slot))
			case errors.Is(e, luks.ErrKey):
				other = append(other, array.SlotName(v.Slot))
			default:
				return nil, nil, e
			}
		}
	}
	return opens, other, err
}

func (l locked) Unlock(k luks.Secret) (err error) {
	if slices.ContainsFunc(l.disks(), func(v array.Vault) bool { return !v.Open }) {
		p, e := l.e.Plan(array.CmdUnlock, array.Args{Key: slices.Clone(k), By: "startup"})
		if e == nil {
			e = l.e.Confirm(p.Token)
		}
		err = e
	}
	for _, n := range l.p.Waiting() {
		p, e := l.p.Plan(pool.CmdOpen, pool.Args{Name: n, Key: slices.Clone(k)})
		if e == nil {
			e = l.p.Confirm(p.Token)
		}
		if e != nil {
			err = errors.Join(err, fmt.Errorf("pool %s: %w", n, e))
		}
	}
	return err
}
