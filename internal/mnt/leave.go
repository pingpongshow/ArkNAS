package mnt

import "sync/atomic"

var leave atomic.Pointer[func(dir string) (done func())]

// OnLeave says what has to let go of a filesystem before it's unmounted: the shares, which
// show it at another place too. What it returns is called when the attempt has ended.
func OnLeave(f func(dir string) (done func())) { leave.Store(&f) }

// Leaving announces that a filesystem is going to be unmounted.
func Leaving(dir string) (done func()) {
	if f := leave.Load(); f != nil {
		return (*f)(dir)
	}
	return func() {}
}
