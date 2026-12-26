// Package agentcatalog lists trusted native extensions without loading their drivers.
package agentcatalog

import (
	"github.com/fishioon/aicat/internal/agent/manifest"
	agy "github.com/fishioon/aicat/internal/extension/agy/spec"
	claude "github.com/fishioon/aicat/internal/extension/claude/spec"
	codex "github.com/fishioon/aicat/internal/extension/codex/spec"
	workbuddy "github.com/fishioon/aicat/internal/extension/workbuddy/spec"
)

const DefaultID = codex.ID

func Packages() []manifest.Package {
	return []manifest.Package{codex.Package(), workbuddy.Package(), claude.Package(), agy.Package()}
}

func Lookup(id string) (manifest.Package, bool) {
	for _, p := range Packages() {
		if p.ID == id {
			return p, true
		}
	}
	return manifest.Package{}, false
}
