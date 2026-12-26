package agentcatalog

const CodexID = "codex"

var codexPackage = Package{
	ID: CodexID, Name: "Codex", Publisher: "OpenAI", Summary: "使用供应商模型处理消息和定时任务",
	NPM: "@openai/codex", Protocol: "app-server", Bin: "codex", ModelAPI: "responses", VersionPrefix: "codex-cli ",
	UserAgents: []string{"codex_cli_rs", "codex_exec", "codex-tui"},
}
