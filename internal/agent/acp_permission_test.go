package agent

import (
	"encoding/json"
	"testing"
)

func TestACPPermissionOutcome(t *testing.T) {
	servers := []acpServer{{Type: "http", Name: "aicat"}}
	options := `"options":[{"kind":"allow_always","optionId":"allow_always"},{"kind":"allow_once","optionId":"allow"},{"kind":"reject_once","optionId":"reject"}]`
	cases := []struct {
		name, toolCall, want string
	}{
		{"codebuddy direct", `{"rawInput":{"target_room_id":"r","text":"hi"},"_meta":{"codebuddy.ai/toolName":"mcp__aicat__messages_send"}}`, "allow"},
		{"codebuddy deferred", `{"rawInput":{"toolName":"mcp__aicat__messages_send","params":{"text":"hi"}},"_meta":{"codebuddy.ai/toolName":"DeferExecuteTool"}}`, "allow"},
		{"codebuddy other server", `{"rawInput":{},"_meta":{"codebuddy.ai/toolName":"mcp__aicatx__messages_send"}}`, "reject"},
		{"codebuddy deferred other server", `{"rawInput":{"toolName":"mcp__other__run"},"_meta":{"codebuddy.ai/toolName":"DeferExecuteTool"}}`, "reject"},
		{"codebuddy builtin tool", `{"rawInput":{"command":"ls"},"_meta":{"codebuddy.ai/toolName":"Bash"}}`, "reject"},
		{"codebuddy empty tool suffix", `{"rawInput":{},"_meta":{"codebuddy.ai/toolName":"mcp__aicat__"}}`, "reject"},
		{"gemini", `{"_meta":{"gemini-cli":{"mcp":{"server_name":"aicat"}}}}`, "allow"},
		{"claude dynamic", `{"_meta":{"claudeCode":{"mcpServer":{"Name":"aicat","Source":"dynamic"}}}}`, "allow"},
		{"claude non-dynamic", `{"_meta":{"claudeCode":{"mcpServer":{"Name":"aicat","Source":"user"}}}}`, "reject"},
		{"no meta", `{}`, "reject"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			params := json.RawMessage(`{"toolCall":` + c.toolCall + `,` + options + `}`)
			got := acpPermissionOutcome(params, servers)
			if got["outcome"] != "selected" || got["optionId"] != c.want {
				t.Fatalf("got %v, want optionId %q", got, c.want)
			}
		})
	}
	if got := acpPermissionOutcome(json.RawMessage(`{"toolCall":{"_meta":{"codebuddy.ai/toolName":"Bash"}},"options":[{"kind":"allow_once","optionId":"allow"}]}`), servers); got["outcome"] != "cancelled" {
		t.Fatalf("missing reject option should cancel, got %v", got)
	}
}
