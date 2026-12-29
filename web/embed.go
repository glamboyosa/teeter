// Package web holds the built web app.
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// Pages returns the built app with index.html at its root.
func Pages() (fs.FS, error) { return fs.Sub(dist, "dist") }
