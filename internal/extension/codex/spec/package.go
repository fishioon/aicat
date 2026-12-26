package spec

import "github.com/fishioon/aicat/internal/agent/manifest"

const (
	ID       = "codex"
	Protocol = "app-server"
	ModelAPI = "responses"
)

func Package() manifest.Package {
	return manifest.Package{
		ID: ID, Name: "Codex", Publisher: "OpenAI", Summary: "使用 ChatGPT 账号或 API 模型处理消息和定时任务",
		NPM: "@openai/codex", Protocol: Protocol, Bin: ID, ModelAPI: ModelAPI, VersionPrefix: "codex-cli ",
		ProviderID: "@chatgpt", ProviderName: "ChatGPT", ProviderAPIs: []string{"responses", "chat", "anthropic"},
		UserAgents: []string{"codex_cli_rs", "codex_exec", "codex-tui"},
	}
}
