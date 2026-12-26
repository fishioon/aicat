package spec

import "github.com/fishioon/aicat/internal/agent/manifest"

const (
	ID       = "codex"
	Protocol = "app-server"
	ModelAPI = "responses"
)

func Package() manifest.Package {
	return manifest.Package{
		ID: ID, Name: "Codex", Publisher: "OpenAI", Summary: "使用 Codex 账号或 AICat 供应商模型处理消息和定时任务",
		NPM: "@openai/codex", Protocol: Protocol, Bin: ID, ModelAPI: ModelAPI, VersionPrefix: "codex-cli ",
		SupportsAccount: true, UserAgents: []string{"codex_cli_rs", "codex_exec", "codex-tui"},
	}
}
