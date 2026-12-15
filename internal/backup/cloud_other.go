//go:build !linux

package backup

import (
	"context"
	"os"
)

func readFile(p string) (*os.File, error) { return os.Open(p) }

type shelving struct {
	w                 *work
	c                 *cloud
	units             []Unit
	was               *Version
	had, sent, broken sums
	file              string
	change            change
	again             sums
}

func (*shelving) used(sum) bool { return false }

func (*shelving) make(context.Context, string) (*Version, error) { return nil, elsewhere }

func (*work) cloudBack(context.Context, Wish) error { return elsewhere }
