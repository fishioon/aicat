package codex

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/fishioon/aicat/internal/agent"
	"github.com/fishioon/aicat/internal/agent/transport"
	"github.com/fishioon/aicat/internal/extension/codex/spec"
	layout "github.com/fishioon/aicat/internal/home"
)

func roomFilesystem(o agent.Runtime, sshDir string) map[string]string {
	rules := map[string]string{":project_roots": "write", ":root": "read", ":tmpdir": "write", ":slash_tmp": "write"}
	denyPath := func(p string) string {
		if p == "" {
			return ""
		}
		if abs, err := filepath.Abs(p); err == nil {
			if resolved, err := filepath.EvalSymlinks(abs); err == nil {
				abs = resolved
			}
			rules[abs] = "deny"
			return abs
		}
		return ""
	}
	switch runtime.GOOS {
	case "darwin":
		denyPath("/Users")
	case "linux":
		denyPath("/home")
		denyPath("/root")
	}
	if userHome, err := os.UserHomeDir(); err == nil {
		denyPath(userHome)
	}
	if home := denyPath(o.Home); home != "" {
		rules[layout.MessageFormat(home)] = "read"
	}
	if o.MCPURL != "" {
		denyPath(o.MCPTokenFile)
	}
	if sshDir != "" {
		rules[sshDir] = "read"
	}
	return rules
}

func startCodexClient(cli agent.Command, workspace string, o agent.Runtime) (*transport.Client, error) {
	args := []string{spec.Protocol, "--stdio"}
	// The system proxy feature can take precedence over the child process proxy on macOS.
	if len(cli.NetworkEnv) > 0 {
		args = append(args, "-c", "features.respect_system_proxy=false")
	}
	if o.UseAccount {
		if o.Home == "" {
			return nil, errors.New("未配置 Codex 账号目录")
		}
		args = append(args, "--forced-login-method", "chatgpt", "-c", `model_provider="openai"`, "-c", `cli_auth_credentials_store="file"`)
	} else {
		if o.ModelBaseURL == "" {
			return nil, errors.New("未配置 aicat 模型 API 地址")
		}
		args = append(args, "-c", `model_provider="aicat"`,
			"-c", fmt.Sprintf(`model_providers.aicat={name="aicat",base_url=%q,wire_api=%q,requires_openai_auth=false}`, o.ModelBaseURL, spec.ModelAPI),
			"-c", fmt.Sprintf("model_catalog_json=%q", catalogPath(o.Home)))
	}
	args = append(args, "-c", "model_auto_compact_token_limit=200000",
		"-c", "model_post_turn_compact_threshold_percent=15",
		"-c", "project_doc_max_bytes=0",
		"-c", fmt.Sprintf("features.multi_agent_v2.multi_agent_mode_hint_text=%q", codexDelegation))
	if o.MCPURL != "" {
		args = append(args, "-c", fmt.Sprintf("mcp_servers.aicat.url=%q", o.MCPURL), "-c", `mcp_servers.aicat.tool_timeout_sec=200`, "-c", `mcp_servers.aicat.default_tools_approval_mode="approve"`)
	}
	rules := roomFilesystem(o, "")
	var fs []string
	for path, access := range rules {
		fs = append(fs, fmt.Sprintf(`%q=%q`, path, access))
	}
	sort.Strings(fs)
	args = append(args, "-c", "permissions.aicat-room={filesystem={"+strings.Join(fs, ",")+"},network={enabled=true}}", "-c", `default_permissions="aicat-room"`)
	cmd := exec.Command(cli.Command, append(cli.Args, args...)...)
	cmd.Dir, cmd.Stderr = workspace, io.Discard
	if o.Home != "" {
		codexHome := layout.Gateway(o.Home, spec.ID)
		if o.UseAccount {
			codexHome = layout.Account(o.Home, spec.ID)
		}
		if err := os.MkdirAll(codexHome, 0700); err != nil {
			return nil, err
		}
		env := cmd.Environ()
		if o.UseAccount {
			env = slices.DeleteFunc(env, func(pair string) bool {
				k, _, _ := strings.Cut(pair, "=")
				k = strings.ToUpper(k)
				return strings.HasPrefix(k, "OPENAI_") || strings.HasPrefix(k, "CODEX_") || strings.HasPrefix(k, "CHATGPT_")
			})
		}
		cmd.Env = append(env, "CODEX_HOME="+codexHome)
	}
	cli.ConfigureNetwork(cmd)
	client, err := transport.Start(cmd, "")
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if _, err := client.Request(ctx, "initialize", map[string]any{
		"clientInfo":   map[string]string{"name": "aicat_messages", "title": "aicat Messages", "version": "1"},
		"capabilities": map[string]bool{"experimentalApi": true},
	}); err != nil {
		client.Stop()
		return nil, err
	}
	if err := client.Notify("initialized", map[string]any{}); err != nil {
		client.Stop()
		return nil, err
	}
	return client, nil
}
