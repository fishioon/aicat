package spec

import "github.com/fishioon/aicat/internal/agent/manifest"

const ID = "claude"

func Package() manifest.Package {
	return manifest.Package{
		ID: ID, Name: "Claude Code", Publisher: "Anthropic", Summary: "使用 Claude Code，通过 AICat 网关调用 Messages 模型",
		NPM: "@anthropic-ai/claude-code", Protocol: "cli", Bin: "claude", ModelAPI: "anthropic",
		PlatformBinary: true, VersionSuffix: " (Claude Code)", UserAgents: []string{"claude"},
	}
}
