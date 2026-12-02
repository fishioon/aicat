package config

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestMCPServersConfigAndWeComUploadDerivation(t *testing.T) {
	home := t.TempDir()
	raw := `messageExecution:
  roomHeaderServers:
    - legacy
  mcpServers:
    netcat:
      url: "https://ai.tiny.yun/mcp/assistant"
      tokenEnv: "WECOM_API_TOKEN"
      roomHeaders: true
      wecomUpload: true
    other:
      url: "https://mcp.example.com/sse"
`
	if err := os.WriteFile(filepath.Join(home, "aicat.yaml"), []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(home)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}

	gotHeaders := cfg.RoomHeaderServerNames()
	wantHeaders := []string{"aicat", "legacy", "netcat"}
	if !reflect.DeepEqual(gotHeaders, wantHeaders) {
		t.Fatalf("RoomHeaderServerNames() = %v, want %v", gotHeaders, wantHeaders)
	}

	upload := cfg.WeComUploadConfig()
	if upload == nil {
		t.Fatal("WeComUploadConfig() = nil, want non-nil")
	}
	if upload.TokenURL != "https://ai.tiny.yun/v1/assistant/wecom-token" || upload.TokenEnv != "WECOM_API_TOKEN" || upload.TokenFile != "" {
		t.Fatalf("unexpected WeComUploadConfig: %+v", upload)
	}
}

func TestMCPServersValidationErrors(t *testing.T) {
	cases := []struct {
		name string
		yaml string
	}{
		{
			name: "reserved name aicat",
			yaml: "messageExecution:\n  mcpServers:\n    aicat:\n      url: https://ai.tiny.yun/mcp/assistant\n",
		},
		{
			name: "both tokenEnv and tokenFile",
			yaml: "messageExecution:\n  mcpServers:\n    netcat:\n      url: https://ai.tiny.yun/mcp/assistant\n      tokenEnv: A\n      tokenFile: /tmp/a\n",
		},
		{
			name: "wecomUpload without token",
			yaml: "messageExecution:\n  mcpServers:\n    netcat:\n      url: https://ai.tiny.yun/mcp/assistant\n      wecomUpload: true\n",
		},
		{
			name: "multiple wecomUpload servers",
			yaml: "messageExecution:\n  mcpServers:\n    a:\n      url: https://a.example/mcp\n      tokenEnv: A\n      wecomUpload: true\n    b:\n      url: https://b.example/mcp\n      tokenEnv: B\n      wecomUpload: true\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			if err := os.WriteFile(filepath.Join(home, "aicat.yaml"), []byte(tc.yaml), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := Load(home); err == nil {
				t.Fatalf("expected validation error for %s", tc.name)
			}
		})
	}
}
