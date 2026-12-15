//go:build !linux

package appsave

import "os"

func drop(*os.File) {}
