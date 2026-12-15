//go:build !linux

package guard

import "errors"

func Busy(string) bool { return false }

func Lock([]string) ([]Result, error) {
	return nil, errors.New("drives can be locked only on Linux")
}
