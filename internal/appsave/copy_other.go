//go:build !linux

package appsave

import (
	"context"
	"errors"
)

// Tree copies folders file by file; only on Linux.
type Tree struct{}

var elsewhere = errors.New("backups can be made only on Linux")

func (Tree) Copy(context.Context, string, string, string, string, func(string, bool) bool, func(int64)) (Copied, error) {
	return Copied{}, elsewhere
}

func (Tree) Bring(context.Context, string, string, func(int64)) error { return elsewhere }
