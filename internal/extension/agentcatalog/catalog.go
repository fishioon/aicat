// Package agentcatalog lists trusted Agent packages without loading their drivers.
package agentcatalog

import (
	"github.com/fishioon/aicat-plugins/plugins/deepseek"
	"github.com/fishioon/aicat/internal/agent/manifest"
	codex "github.com/fishioon/aicat/internal/extension/codex/spec"
)

func Packages() []manifest.Package {
	return []manifest.Package{
		codex.Package(),
		{ID: deepseek.ID, Name: "DeepSeek Harness", Publisher: "DeepSeek", Summary: "处理消息和定时任务，无需登录 DeepSeek",
			NPM: deepseek.NPM, Version: deepseek.Version, Bin: deepseek.ID, Protocol: "acp", ModelAPI: deepseek.ModelAPI},
	}
}

func Lookup(id string) (manifest.Package, bool) {
	for _, p := range Packages() {
		if p.ID == id {
			return p, true
		}
	}
	return manifest.Package{}, false
}
