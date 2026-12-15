//go:build !linux

package mover

import (
	"context"
	"errors"
	"time"
)

// The rest of the program can be built and tested elsewhere.

func carry(carried, Route, Place) error { return errors.New("files can be moved only on Linux") }

func full(string) int { return 0 }

func Mend(Place, func(Place) bool) ([]Stayed, bool, error) { return nil, false, nil }

var elsewhere = errors.New("folders can be copied this way only on Linux")

func Weigh(context.Context, string) (files, size int64, err error) { return 0, 0, elsewhere }

func Copy(context.Context, string, string, time.Time, func(int64)) (int, error) { return 0, elsewhere }

func Settle(context.Context, string, string, time.Time, time.Time) ([]string, error) {
	return nil, elsewhere
}
