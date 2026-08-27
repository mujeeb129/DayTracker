// Package web embeds the progressive web app so the server ships as one binary.
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:app
var assets embed.FS

// FS returns the PWA file tree rooted at the directory holding index.html.
func FS() (fs.FS, error) {
	return fs.Sub(assets, "app")
}
