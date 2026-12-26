package spec

import "github.com/fishioon/aicat/internal/agent/manifest"

const ID = "claude"

func Package() manifest.Package {
	return manifest.Package{
		ID: ID, Name: "Claude Code", Publisher: "Anthropic", Summary: "使用本机 Claude Code，通过 AICat 网关调用 Messages 模型",
		NPM: "@aicat/claude", Protocol: "cli", Bin: "claude", ModelAPI: "anthropic",
		LocalPaths: []string{"claude"}, UserAgents: []string{"claude"},
	}
}
