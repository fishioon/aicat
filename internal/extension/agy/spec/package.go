package spec

import "github.com/fishioon/aicat/internal/agent/manifest"

const ID = "agy"

func Package() manifest.Package {
	return manifest.Package{
		ID: ID, Name: "Antigravity CLI", Publisher: "Google", Summary: "使用 Antigravity CLI，通过 AICat 网关调用对话模型",
		NPM: "@aicat/agy", Protocol: "cli", Bin: "agy", ModelAPI: "chat",
		ArchiveEntry:    "antigravity",
		ReleaseManifest: "https://antigravity-cli-auto-updater-974169037036.us-central1.run.app/manifests/",
		ReleasePrefix:   "https://storage.googleapis.com/antigravity-public/antigravity-cli/", UserAgents: []string{"agy"},
	}
}
