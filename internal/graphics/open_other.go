//go:build !linux

package graphics

import "errors"

// Open only works on Linux.
func Open(kind, cpu int, config uint64) (Counter, error) { return nil, errors.New("not here") }
