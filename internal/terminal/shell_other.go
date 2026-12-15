//go:build !linux

package terminal

import "errors"

// Shell is only for the server itself.
func Shell(string, int, int) (Line, error) { return nil, errors.New("only ArkNAS has this") }
