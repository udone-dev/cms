// Package ui embeds the static admin interface assets.
package ui

import (
	"embed"
	"io/fs"
)

//go:embed all:assets
var assets embed.FS

// FS returns the embedded admin UI filesystem rooted at assets/.
func FS() (fs.FS, error) {
	return fs.Sub(assets, "assets")
}
