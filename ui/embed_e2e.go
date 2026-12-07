//go:build e2e

// Package ui embeds the framework-independent web frontend. This file only
// bridges Go's embed rule (paths are relative to the containing package).
package ui

import (
	"embed"
	"io/fs"

	"github.com/egoist/mygo"
)

//go:embed all:dist-e2e
var files embed.FS

func init() {
	mygo.SetFrontend(Files())
}

func Files() fs.FS {
	web, err := fs.Sub(files, "dist-e2e")
	if err != nil {
		panic(err)
	}
	return web
}
