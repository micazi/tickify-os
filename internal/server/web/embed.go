package web

import (
	"embed"
	"io/fs"
)

//go:embed dist/* dist/assets/*
var assets embed.FS

// DistFS returns the embedded SolidJS dashboard filesystem rooted at dist/.
func DistFS() (fs.FS, error) {
	return fs.Sub(assets, "dist")
}
