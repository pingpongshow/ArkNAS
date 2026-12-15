//go:build !linux

package disk

import "os"

// Fresh does nothing here.
func Fresh(*os.File) {}
