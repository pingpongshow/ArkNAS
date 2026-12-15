//go:build !linux

package bays

import (
	"context"
	"errors"
)

// Read is only for Linux.
func Read(context.Context, string) error { return errors.New("only on Linux") }
