package spec

import "github.com/fishioon/aicat/internal/agent/manifest"

const ID = "workbuddy"

func Package() manifest.Package {
	return manifest.Package{
		ID: ID, Name: "WorkBuddy", Publisher: "Tencent", Summary: "使用本机 CodeBuddy CLI 或 WorkBuddy 内置命令行处理会话",
		NPM: "@aicat/workbuddy", Protocol: "cli", Bin: "codebuddy", ModelAPI: "chat",
		ProviderID: "@workbuddy", ProviderName: "WorkBuddy", ProviderAPIs: []string{"chat"},
		LocalPaths: []string{"codebuddy", "/Applications/WorkBuddy.app/Contents/Resources/app.asar.unpacked/cli/bin/codebuddy"}, UserAgents: []string{"codebuddy"},
	}
}
