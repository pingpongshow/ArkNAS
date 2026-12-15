// Package ui has the server's pages.
package ui

import (
	"embed"
	"io/fs"
)

//go:embed files
var all embed.FS

// Files is what browsers may load.
func Files() fs.FS {
	f, err := fs.Sub(all, "files")
	if err != nil {
		panic(err)
	}
	return f
}
