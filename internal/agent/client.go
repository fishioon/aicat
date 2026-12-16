package agent

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/fishioon/aicat/internal/channelplugin"
	"github.com/fishioon/aicat/internal/kit"
)

type rpcMessage = kit.RPCMessage

type rpcClient struct {
	rpc    *kit.StdioRPC
	events chan rpcMessage
	done   <-chan struct{}
}

type CodexRuntime struct {
	Source    string `json:"source"`
	Path      string `json:"path"`
	Version   string `json:"version"`
	Available bool   `json:"available"`
	bun, dir  string
}

func ResolveCodex(ctx context.Context, home, configured string, readVersion bool) CodexRuntime {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var c CodexRuntime
	if configured != "" {
		path, err := exec.LookPath(configured)
		c = CodexRuntime{Source: "configured", Path: cmp.Or(path, configured), Available: err == nil}
	} else if cmd := exec.CommandContext(ctx, "codex", "app-server", "--stdio", "--help"); cmd.Run() == nil {
		c = CodexRuntime{Source: "system", Path: cmd.Path, Available: true}
	} else {
		rt, err := channelplugin.RuntimeDir()
		if err != nil {
			return c
		}
		c = CodexRuntime{Source: "managed", bun: channelplugin.BunPath(rt), dir: filepath.Join(home, "runtime", "codex")}
		c.Path = filepath.Join(c.dir, "install/global/node_modules/@openai/codex/bin/codex.js")
		info, err := os.Stat(c.Path)
		c.Available = err == nil && info.Mode().IsRegular()
	}
	if readVersion && c.Available {
		out, err := c.command(ctx, "--version").Output()
		if v, ok := strings.CutPrefix(strings.TrimSpace(string(out)), "codex-cli "); err == nil && ok {
			c.Version = v
		}
		c.Available = c.bun == "" || c.Version != ""
	}
	return c
}

func (c CodexRuntime) command(ctx context.Context, args ...string) *exec.Cmd {
	if c.bun != "" {
		return exec.CommandContext(ctx, c.bun, append([]string{"--no-install", "--no-env-file", c.Path}, args...)...)
	}
	cmd := exec.CommandContext(ctx, c.Path, args...)
	if filepath.IsAbs(c.Path) {
		appendAgentPath(cmd, []string{filepath.Dir(c.Path)})
	}
	return cmd
}

func (c CodexRuntime) Install(ctx context.Context, mirror bool) error {
	if c.bun == "" {
		return errors.New("请通过原安装渠道更新 Codex")
	}
	if err := os.MkdirAll(c.dir, 0700); err != nil {
		return err
	}
	add := func(run context.Context, registry string) error {
		cmd := exec.CommandContext(run, c.bun, "add", "--global", "@openai/codex@latest",
			"--ignore-scripts", "--no-progress", "--no-cache", "--registry", registry)
		cmd.Dir = c.dir
		cmd.Env = append(channelplugin.RuntimeEnv(filepath.Dir(c.bun), c.dir, os.TempDir()), "BUN_INSTALL="+c.dir)
		if out, err := cmd.CombinedOutput(); err != nil {
			return cmp.Or(run.Err(), fmt.Errorf("bun add: %w %s", err, strings.TrimSpace(string(out))))
		}
		return nil
	}
	if mirror {
		first, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		if err := add(first, "https://registry.npmmirror.com"); err == nil || ctx.Err() != nil {
			return err
		}
	}
	return add(ctx, "https://registry.npmjs.org")
}

func startCodexClient(cli CodexRuntime, workspace string, o Options) (*rpcClient, error) {
	if o.ModelBaseURL == "" {
		return nil, errors.New("未配置 aicat 模型 API 地址")
	}
	args := []string{"app-server", "--stdio",
		"-c", `model_provider="aicat"`,
		"-c", fmt.Sprintf(`model_providers.aicat={name="aicat",base_url=%q,wire_api="responses",requires_openai_auth=false}`, o.ModelBaseURL),
		"-c", fmt.Sprintf("model_catalog_json=%q", o.ModelCatalogPath),
		"-c", "model_auto_compact_token_limit=150000",
	}
	var env []string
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
	if o.MCPURL != "" {
		val, err := readTokenFile(o.MCPTokenFile, "aicat MCP")
		if err != nil {
			return nil, err
		}
		args = append(args, "-c", fmt.Sprintf("mcp_servers.aicat.url=%q", o.MCPURL), "-c", `mcp_servers.aicat.tool_timeout_sec=200`, "-c", `mcp_servers.aicat.bearer_token_env_var="AICAT_MCP_TOKEN"`, "-c", `mcp_servers.aicat.default_tools_approval_mode="approve"`)
		env = append(env, "AICAT_MCP_TOKEN="+val)
		protect("AICAT_MCP_TOKEN", o.MCPTokenFile)
	}
	names := make([]string, 0, len(o.MCPServers))
	for name := range o.MCPServers {
		names = append(names, name)
	}
	sort.Strings(names)
	for i, name := range names {
		server := o.MCPServers[name]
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
			env = append(env, envKey+"="+val)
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
	cmd := cli.command(context.Background(), args...)
	cmd.Dir, cmd.Stderr = workspace, io.Discard
	if o.Home != "" {
		codexHome := filepath.Join(o.Home, "codex")
		if err := os.MkdirAll(codexHome, 0700); err != nil {
			return nil, err
		}
		cmd.Env = setEnv(cmd.Environ(), "CODEX_HOME", codexHome)
	} else {
		cmd.Env = cmd.Environ()
	}
	cmd.Env = append(cmd.Env, env...)
	if runtime.GOOS == "darwin" {
		appendAgentPath(cmd, agentBinDirs())
	}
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

func setEnv(base []string, key, value string) []string {
	prefix := key + "="
	out := make([]string, 0, len(base)+1)
	for _, entry := range base {
		if !strings.HasPrefix(entry, prefix) {
			out = append(out, entry)
		}
	}
	return append(out, prefix+value)
}
