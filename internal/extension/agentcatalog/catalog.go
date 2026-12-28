// Package agentcatalog lists trusted Agent packages without loading their drivers.
package agentcatalog

import (
	"github.com/fishioon/aicat/internal/agent/manifest"
	codex "github.com/fishioon/aicat/internal/extension/codex/spec"
	"github.com/fishioon/aicat/internal/extension/dsh"
)

func Packages() []manifest.Package {
	return []manifest.Package{codex.Package(), dsh.Package()}
}

func Lookup(id string) (manifest.Package, bool) {
	for _, p := range Packages() {
		if p.ID == id {
			return p, true
		}
	}
	return manifest.Package{}, false
}
