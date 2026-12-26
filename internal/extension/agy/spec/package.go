package spec

import "github.com/fishioon/aicat/internal/agent/manifest"

const ID = "agy"

func Package() manifest.Package {
	return manifest.Package{
		ID: ID, Name: "Antigravity CLI", Publisher: "Google", Summary: "使用本机 agy，通过 AICat 网关调用对话模型",
		NPM: "@aicat/agy", Protocol: "cli", Bin: "agy", ModelAPI: "chat",
		LocalPaths: []string{"agy", "/Applications/Gemini.app/Contents/Helpers/agy", "/Applications/Antigravity.app/Contents/Helpers/agy"}, UserAgents: []string{"agy"},
	}
}
