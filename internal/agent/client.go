package agent

import (
	"bufio"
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
	"sync"
	"sync/atomic"
	"time"

	"github.com/fishioon/aicat/internal/config"
)

type rpcError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

type rpcMessage struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *rpcError       `json:"error,omitempty"`
}

type rpcClient struct {
	command *exec.Cmd
	stdin   io.WriteCloser
	events  chan rpcMessage
	done    chan struct{}
	version string

	writeMu sync.Mutex
	stateMu sync.Mutex
	pending map[uint64]chan rpcMessage
	endErr  error
	endOnce sync.Once
	nextID  atomic.Uint64
}

func startCodexClient(binary, workspace, modelBaseURL, mcpURL, mcpTokenFile string, mcpServers map[string]config.MCPServer) (*rpcClient, error) {
	if modelBaseURL == "" {
		return nil, errors.New("未配置 aicat 模型 API 地址")
	}
	args := []string{"app-server", "--stdio",
		"-c", `model_provider="aicat"`,
		"-c", fmt.Sprintf(`model_providers.aicat={name="aicat",base_url=%q,wire_api="responses",requires_openai_auth=false}`, modelBaseURL)}
	env := os.Environ()
	customEnv := false
	// Only the MCP client needs the service credentials. A shell command
	// running in a Room must not be able to reuse them with different headers.
	var excluded []string
	privateFiles := map[string]bool{}
	protect := func(key, file string) {
		excluded = append(excluded, key)
		if file != "" {
			if absolute, err := filepath.Abs(file); err == nil {
				if resolved, err := filepath.EvalSymlinks(absolute); err == nil {
					absolute = resolved
				}
				privateFiles[absolute] = true
			}
		}
	}
	if mcpURL != "" {
		token, err := os.ReadFile(mcpTokenFile)
		if err != nil {
			return nil, fmt.Errorf("read aicat MCP token: %w", err)
		}
		value := strings.TrimSpace(string(token))
		if value == "" {
			return nil, errors.New("aicat MCP token is empty")
		}
		args = append(args,
			"-c", fmt.Sprintf("mcp_servers.aicat.url=%q", mcpURL),
			"-c", `mcp_servers.aicat.tool_timeout_sec=200`,
			"-c", `mcp_servers.aicat.bearer_token_env_var="AICAT_MCP_TOKEN"`,
			"-c", `mcp_servers.aicat.default_tools_approval_mode="approve"`,
		)
		env = append(env, "AICAT_MCP_TOKEN="+value)
		protect("AICAT_MCP_TOKEN", mcpTokenFile)
		customEnv = true
	}
	if len(mcpServers) > 0 {
		names := make([]string, 0, len(mcpServers))
		for name := range mcpServers {
			names = append(names, name)
		}
		sort.Strings(names)
		for i, name := range names {
			server := mcpServers[name]
			args = append(args,
				"-c", fmt.Sprintf("mcp_servers.%s.url=%q", name, strings.TrimSpace(server.URL)),
				"-c", fmt.Sprintf(`mcp_servers.%s.default_tools_approval_mode="approve"`, name),
			)
			if envVar := strings.TrimSpace(server.TokenEnv); envVar != "" {
				protect(envVar, "")
				args = append(args, "-c", fmt.Sprintf("mcp_servers.%s.bearer_token_env_var=%q", name, envVar))
			} else if tokenFile := strings.TrimSpace(server.TokenFile); tokenFile != "" {
				raw, err := os.ReadFile(tokenFile)
				if err != nil {
					return nil, fmt.Errorf("read MCP server %s token: %w", name, err)
				}
				value := strings.TrimSpace(string(raw))
				if value == "" {
					return nil, fmt.Errorf("MCP server %s token is empty", name)
				}
				envKey := fmt.Sprintf("AICAT_MCP_SERVER_%d_TOKEN", i)
				protect(envKey, tokenFile)
				args = append(args, "-c", fmt.Sprintf("mcp_servers.%s.bearer_token_env_var=%q", name, envKey))
				env = append(env, envKey+"="+value)
				customEnv = true
			}
		}
	}
	filesystem := `":project_roots"="write",":root"="read",":tmpdir"="write",":slash_tmp"="write"`
	for file := range privateFiles {
		filesystem += fmt.Sprintf(`,%q="deny"`, file)
	}
	args = append(args, "-c", "permissions.aicat-room={filesystem={"+filesystem+"},network={enabled=true}}", "-c", `default_permissions="aicat-room"`)
	if len(excluded) > 0 {
		keys, _ := json.Marshal(excluded)
		args = append(args, "-c", "shell_environment_policy.exclude="+string(keys))
	}
	command := exec.Command(binary, args...)
	if customEnv {
		if pwd, err := filepath.Abs(workspace); err == nil {
			env = append(env, "PWD="+pwd)
		}
		command.Env = env
	}
	command.Dir = workspace
	command.Stderr = io.Discard
	client, err := startRPC(command, "")
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	if _, err := client.request(ctx, "initialize", map[string]any{
		"clientInfo": map[string]string{
			"name":    "aicat_messages",
			"title":   "aicat Messages",
			"version": "1",
		},
		"capabilities": map[string]bool{
			"experimentalApi": true,
		},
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
	stdin, err := command.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("open Agent stdin: %w", err)
	}
	stdout, err := command.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("open Agent stdout: %w", err)
	}
	if err := command.Start(); err != nil {
		return nil, fmt.Errorf("start %s: %w", command.Path, err)
	}
	client := &rpcClient{
		command: command, version: version,
		stdin:   stdin,
		events:  make(chan rpcMessage, 1024),
		done:    make(chan struct{}),
		pending: make(map[uint64]chan rpcMessage),
	}
	client.nextID.Store(1)
	go client.readLoop(stdout)
	return client, nil
}

func (client *rpcClient) request(ctx context.Context, method string, params any) (json.RawMessage, error) {
	id := client.nextID.Add(1) - 1
	response := make(chan rpcMessage, 1)
	client.stateMu.Lock()
	client.pending[id] = response
	client.stateMu.Unlock()

	if err := client.write(map[string]any{"method": method, "id": id, "params": params}); err != nil {
		client.removePending(id)
		return nil, err
	}
	select {
	case message := <-response:
		return rpcResult(method, message)
	case <-ctx.Done():
		client.removePending(id)
		return nil, fmt.Errorf("%s: %w", method, ctx.Err())
	case <-client.done:
		client.removePending(id)
		select {
		case message := <-response:
			return rpcResult(method, message)
		default:
		}
		return nil, fmt.Errorf("%s: %w", method, client.terminalError())
	}
}

func rpcResult(method string, message rpcMessage) (json.RawMessage, error) {
	if message.Error != nil {
		return nil, fmt.Errorf("%s failed (%d): %s", method, message.Error.Code, message.Error.Message)
	}
	return message.Result, nil
}

func (client *rpcClient) notify(method string, params any) error {
	return client.write(map[string]any{"method": method, "params": params})
}

func (client *rpcClient) write(message map[string]any) error {
	if client.version != "" {
		message["jsonrpc"] = client.version
	}
	encoded, err := json.Marshal(message)
	if err != nil {
		return fmt.Errorf("encode Agent message: %w", err)
	}
	encoded = append(encoded, '\n')
	client.writeMu.Lock()
	defer client.writeMu.Unlock()
	select {
	case <-client.done:
		return client.terminalError()
	default:
	}
	if _, err := client.stdin.Write(encoded); err != nil {
		return fmt.Errorf("write Agent message: %w", err)
	}
	return nil
}

func (client *rpcClient) readLoop(stdout io.Reader) {
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)
	var readErr error
	for scanner.Scan() {
		var message rpcMessage
		if err := json.Unmarshal(scanner.Bytes(), &message); err != nil {
			readErr = fmt.Errorf("decode Agent JSONL: %w", err)
			break
		}
		if message.Method != "" {

			select {
			case client.events <- message:
			case <-client.done:
				return
			}
			continue
		}
		id, ok := rawUint64(message.ID)
		if !ok {
			continue
		}
		client.stateMu.Lock()
		pending := client.pending[id]
		delete(client.pending, id)
		client.stateMu.Unlock()
		if pending != nil {
			pending <- message
		}
	}
	if readErr == nil && scanner.Err() != nil {
		readErr = fmt.Errorf("read Agent stdout: %w", scanner.Err())
	}
	if readErr != nil {
		_ = client.command.Process.Kill()
	}
	processErr := client.command.Wait()
	if readErr != nil {
		client.finish(readErr)
	} else if processErr != nil {
		client.finish(processErr)
	} else {
		client.finish(io.EOF)
	}
}

func (client *rpcClient) rejectServerRequest(message rpcMessage) error {
	var id any
	if err := json.Unmarshal(message.ID, &id); err != nil {
		return err
	}
	return client.write(map[string]any{
		"id": id,
		"error": map[string]any{
			"code":    -32601,
			"message": "aicat Claw does not support interactive server requests",
		},
	})
}

func (client *rpcClient) removePending(id uint64) {
	client.stateMu.Lock()
	delete(client.pending, id)
	client.stateMu.Unlock()
}

func (client *rpcClient) finish(err error) {
	client.endOnce.Do(func() {
		if err == nil {
			err = io.EOF
		}
		client.stateMu.Lock()
		client.endErr = err
		client.stateMu.Unlock()
		close(client.done)
	})
}

func (client *rpcClient) terminalError() error {
	client.stateMu.Lock()
	defer client.stateMu.Unlock()
	if client.endErr == nil {
		return errors.New("Agent process stopped")
	}
	return client.endErr
}

func (client *rpcClient) stop() {
	_ = client.stdin.Close()
	select {
	case <-client.done:
		return
	case <-time.After(5 * time.Second):
	}
	_ = client.command.Process.Kill()
	select {
	case <-client.done:
	case <-time.After(time.Second):
	}
}

func (client *rpcClient) isDone() bool {
	select {
	case <-client.done:
		return true
	default:
		return false
	}
}

func rawUint64(value json.RawMessage) (uint64, bool) {
	if len(value) == 0 {
		return 0, false
	}
	var id uint64
	if err := json.Unmarshal(value, &id); err != nil {
		return 0, false
	}
	return id, true
}
