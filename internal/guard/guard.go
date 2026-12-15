// Package guard makes drives read-only in the kernel, so that no program can
// write to them by mistake.
package guard

// Result says what happened to one device.
type Result struct {
	Device string
	Locked bool
	Err    error
}
