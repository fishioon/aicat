package spec

import "github.com/fishioon/aicat/internal/agent/manifest"

const ID = "workbuddy"

func Package() manifest.Package {
	return manifest.Package{
		ID: ID, Name: "WorkBuddy", Publisher: "Tencent", Summary: "使用 CodeBuddy Code 处理会话，可登录 WorkBuddy 或使用网关模型",
		NPM: "@tencent-ai/codebuddy-code", Protocol: "cli", Bin: "codebuddy", ModelAPI: "chat",
		ProviderID: "@workbuddy", ProviderName: "WorkBuddy", ProviderAPIs: []string{"chat"},
		UserAgents: []string{"codebuddy"},
	}
}
