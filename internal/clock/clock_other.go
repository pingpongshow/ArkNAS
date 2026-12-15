//go:build !linux

package clock

import (
	"context"
	"errors"
	"time"
)

func See(_ context.Context, zone string, hand bool, _ []string) Seen {
	return Seen{Now: time.Now(), Zone: zone, Hand: hand, Usual: []string{}}
}
func Serve(bool) error    { return nil }
func Set(time.Time) error { return errors.New("the clock can only be set on the server itself") }
