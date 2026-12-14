package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/fishioon/aicat/internal/config"
	"github.com/fishioon/aicat/internal/kit"
)

type rpcMessage = kit.RPCMessage

type rpcClient struct {
	rpc    *kit.StdioRPC
	events chan rpcMessage
	done   <-chan struct{}
}

func startCodexClient(binary, workspace, modelBaseURL, mcpURL, mcpTokenFile string, mcpServers map[string]config.MCPServer) (*rpcClient, error) {
	if modelBaseURL == "" {
		return nil, errors.New("未配置 aicat 模型 API 地址")
	}
	args := []string{"app-server", "--stdio", "-c", `model_provider="aicat"`, "-c", fmt.Sprintf(`model_providers.aicat={name="aicat",base_url=%q,wire_api="responses",requires_openai_auth=false}`, modelBaseURL)}
	env, customEnv := os.Environ(), false
	var excluded []string
	privateFiles := map[string]bool{}
	protect := func(key, file string) {
		excluded = append(excluded, key)
		if file != "" {
			if abs, err := filepath.Abs(file); err == nil {
				if resolved, err := filepath.EvalSymlinks(abs); err == nil {
					abs = resolved
				}
				privateFiles[abs] = true
			}
		}
	}
	if mcpURL != "" {
		val, err := readTokenFile(mcpTokenFile, "aicat MCP")
		if err != nil {
			return nil, err
		}
		args = append(args, "-c", fmt.Sprintf("mcp_servers.aicat.url=%q", mcpURL), "-c", `mcp_servers.aicat.tool_timeout_sec=200`, "-c", `mcp_servers.aicat.bearer_token_env_var="AICAT_MCP_TOKEN"`, "-c", `mcp_servers.aicat.default_tools_approval_mode="approve"`)
		env, customEnv = append(env, "AICAT_MCP_TOKEN="+val), true
		protect("AICAT_MCP_TOKEN", mcpTokenFile)
	}
	names := make([]string, 0, len(mcpServers))
	for name := range mcpServers {
		names = append(names, name)
	}
	sort.Strings(names)
	for i, name := range names {
		server := mcpServers[name]
		args = append(args, "-c", fmt.Sprintf("mcp_servers.%s.url=%q", name, strings.TrimSpace(server.URL)), "-c", fmt.Sprintf(`mcp_servers.%s.default_tools_approval_mode="approve"`, name))
		if envVar := strings.TrimSpace(server.TokenEnv); envVar != "" {
			protect(envVar, "")
			args = append(args, "-c", fmt.Sprintf("mcp_servers.%s.bearer_token_env_var=%q", name, envVar))
		} else if tokenFile := strings.TrimSpace(server.TokenFile); tokenFile != "" {
			val, err := readTokenFile(tokenFile, "MCP server "+name)
			if err != nil {
				return nil, err
			}
			envKey := fmt.Sprintf("AICAT_MCP_SERVER_%d_TOKEN", i)
			protect(envKey, tokenFile)
			args = append(args, "-c", fmt.Sprintf("mcp_servers.%s.bearer_token_env_var=%q", name, envKey))
			env, customEnv = append(env, envKey+"="+val), true
		}
	}
	fs := `":project_roots"="write",":root"="read",":tmpdir"="write",":slash_tmp"="write"`
	for file := range privateFiles {
		fs += fmt.Sprintf(`,%q="deny"`, file)
	}
	args = append(args, "-c", "permissions.aicat-room={filesystem={"+fs+"},network={enabled=true}}", "-c", `default_permissions="aicat-room"`)
	if len(excluded) > 0 {
		keys, _ := json.Marshal(excluded)
		args = append(args, "-c", "shell_environment_policy.exclude="+string(keys))
	}
	cmd := exec.Command(binary, args...)
	if customEnv {
		if pwd, err := filepath.Abs(workspace); err == nil {
			env = append(env, "PWD="+pwd)
		}
		cmd.Env = env
	}
	cmd.Dir, cmd.Stderr = workspace, io.Discard
	client, err := startRPC(cmd, "")
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if _, err := client.request(ctx, "initialize", map[string]any{
		"clientInfo":   map[string]string{"name": "aicat_messages", "title": "aicat Messages", "version": "1"},
		"capabilities": map[string]bool{"experimentalApi": true},
	}); err != nil {
		client.stop()
		return nil, err
	}
	if err := client.notify("initialized", map[string]any{}); err != nil {
		client.stop()
		return nil, err
	}
	return client, nil
}

func startRPC(command *exec.Cmd, version string) (*rpcClient, error) {
	events := make(chan rpcMessage, 1024)
	rpc, err := kit.StartStdioRPC(command, kit.StdioRPCOptions{
		Version:  version,
		MaxFrame: 16 * 1024 * 1024,
		OnMessage: func(c *kit.StdioRPC, msg kit.RPCMessage) {
			select {
			case events <- msg:
			case <-c.Done():
			}
		},
	})
	if err != nil {
		return nil, err
	}
	return &rpcClient{rpc: rpc, events: events, done: rpc.Done()}, nil
}

func (c *rpcClient) request(ctx context.Context, method string, params any) (json.RawMessage, error) {
	raw, err := c.rpc.Call(ctx, method, params)
	if err != nil {
		var rpcErr *kit.RPCError
		if errors.As(err, &rpcErr) {
			return nil, fmt.Errorf("%s failed (%d): %s", method, rpcErr.Code, rpcErr.Message)
		}
		return nil, fmt.Errorf("%s: %w", method, err)
	}
	return raw, nil
}

func (c *rpcClient) notify(method string, params any) error { return c.rpc.Notify(method, params) }

func (c *rpcClient) respond(id json.RawMessage, result any) error { return c.rpc.Respond(id, result) }

func (c *rpcClient) rejectServerRequest(msg rpcMessage) error {
	return c.rpc.RespondError(msg.ID, -32601, "aicat Claw does not support interactive server requests")
}

func (c *rpcClient) terminalError() error { return c.rpc.Err() }

func (c *rpcClient) stop() { c.rpc.Close() }

func (c *rpcClient) isDone() bool { return c.rpc.IsDone() }
