//go:build aicat_embed && !e2e

// Package ui embeds the framework-independent web frontend. This file only
// bridges Go's embed rule (paths are relative to the containing package).
package ui

import (
	"embed"
	"io/fs"

	"github.com/egoist/mygo"
)

//go:embed all:dist
var files embed.FS

func init() {
	web, err := fs.Sub(files, "dist")
	if err != nil {
		panic(err)
	}
	mygo.SetFrontend(web)
}
