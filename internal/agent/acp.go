package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/fishioon/aicat/internal/config"
)

type acpSession struct {
	client    *rpcClient
	id        string
	room      RoomSession
	selection acpModelSelection
}

type acpHeader struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type acpServer struct {
	Type    string      `json:"type"`
	Name    string      `json:"name"`
	URL     string      `json:"url"`
	Headers []acpHeader `json:"headers"`
}

func acpServers(options Options, room RoomSession) ([]acpServer, error) {
	servers := make([]acpServer, 0, len(options.MCPServers)+1)
	configs := map[string]config.MCPServer{}
	for name, server := range options.MCPServers {
		configs[name] = server
	}
	if options.MCPURL != "" {
		configs["aicat"] = config.MCPServer{URL: options.MCPURL, TokenFile: options.MCPTokenFile}
	}
	for name, conf := range configs {
		headers := []acpHeader{}
		if conf.TokenFile != "" || conf.TokenEnv != "" {
			token := os.Getenv(conf.TokenEnv)
			if conf.TokenFile != "" {
				raw, err := os.ReadFile(conf.TokenFile)
				if err != nil {
					return nil, fmt.Errorf("读取 MCP %s 凭据: %w", name, err)
				}
				token = string(raw)
			}
			token = strings.TrimSpace(token)
			if token == "" {
				return nil, fmt.Errorf("MCP %s 凭据为空", name)
			}
			headers = append(headers, acpHeader{"Authorization", "Bearer " + token})
		}
		if slices.Contains(room.HeaderServers, name) {
			for key, value := range room.Headers {
				headers = append(headers, acpHeader{key, value})
			}
		}
		servers = append(servers, acpServer{"http", name, conf.URL, headers})
	}
	return servers, nil
}

func acpProcess(spec config.ACPCommand, workspace string) *exec.Cmd {
	command := exec.Command(spec.Command, spec.Args...)
	command.Dir = workspace
	dirs := []string{"/opt/homebrew/bin", "/usr/local/bin"}
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(home, ".local", "bin"))
	}
	if errors.Is(command.Err, exec.ErrNotFound) {
		for _, dir := range dirs {
			if binary, err := exec.LookPath(filepath.Join(dir, spec.Command)); err == nil {
				command = exec.Command(binary, spec.Args...)
				command.Dir = workspace
				break
			}
		}
	}
	search := filepath.SplitList(os.Getenv("PATH"))
	for _, dir := range dirs {
		if !slices.Contains(search, dir) {
			search = append(search, dir)
		}
	}
	command.Env = append(command.Environ(), "PATH="+strings.Join(search, string(os.PathListSeparator)))
	return command
}

func openACP(ctx context.Context, cmd config.ACPCommand, options Options, room RoomSession, id string) (_ *acpSession, err error) {
	servers, err := acpServers(options, room)
	if err != nil {
		return nil, err
	}
	client, err := startRPC(acpProcess(cmd, room.Workspace), "2.0")
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			client.stop()
		}
	}()
	go handleACPRequests(client, servers)
	callCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	raw, err := client.request(callCtx, "initialize", map[string]any{"protocolVersion": 1, "clientCapabilities": struct{}{}, "clientInfo": map[string]string{"name": "aicat", "version": "1"}})
	if err != nil {
		return nil, err
	}
	var init struct {
		ProtocolVersion   int
		AgentCapabilities struct {
			LoadSession         bool
			MCPCapabilities     struct{ HTTP bool }
			SessionCapabilities struct{ Resume *struct{} }
		}
	}
	if json.Unmarshal(raw, &init) != nil || init.ProtocolVersion != 1 {
		return nil, errors.New("Agent 未协商 ACP v1")
	}
	if len(servers) > 0 && !init.AgentCapabilities.MCPCapabilities.HTTP {
		return nil, errors.New("该 Agent 缺少 Room 回复需要的 HTTP MCP 能力")
	}
	params := map[string]any{"cwd": room.Workspace, "mcpServers": servers}
	method := "session/new"
	if id != "" {
		params["sessionId"] = id
		switch {
		case init.AgentCapabilities.SessionCapabilities.Resume != nil:
			method = "session/resume"
		case init.AgentCapabilities.LoadSession:
			method = "session/load"
		default:
			return nil, errors.New("Agent 无法恢复此 Room 的会话")
		}
	} else if !init.AgentCapabilities.LoadSession && init.AgentCapabilities.SessionCapabilities.Resume == nil {
		return nil, errors.New("该 Agent 缺少 Room 多轮对话需要的会话恢复能力")
	}
	raw, err = client.request(callCtx, method, params)
	if err != nil {
		return nil, err
	}
	var result acpSessionResult
	if err = json.Unmarshal(raw, &result); err != nil {
		return nil, err
	}
	if id == "" {
		id = result.SessionID
	} else if result.SessionID != "" && result.SessionID != id {
		return nil, errors.New("Agent 恢复了不同的会话")
	}
	if id == "" {
		return nil, errors.New("Agent 未返回 sessionId")
	}
	s := &acpSession{client: client, id: id, room: room, selection: result.modelSelection()}
	if room.Model != "" {
		if err = s.setModel(callCtx, room.Model); err != nil {
			return nil, err
		}
	}
	return s, nil
}

func (s *acpSession) Turn(ctx context.Context, _ string, prompt string, _ chan<- struct{}) error {
	text := s.room.Instructions + "\n\n" + s.room.Context + "\n\n" + prompt
	raw, err := s.client.request(ctx, "session/prompt", map[string]any{"sessionId": s.id, "prompt": []map[string]string{{"type": "text", "text": text}}})
	if err != nil {
		if ctx.Err() != nil {
			_ = s.client.notify("session/cancel", map[string]string{"sessionId": s.id})
		}
		return fmt.Errorf("%w: %v", ErrUnknown, err)
	}
	var result struct{ StopReason string }
	if json.Unmarshal(raw, &result) != nil || result.StopReason == "" {
		return fmt.Errorf("%w: ACP 未返回 stopReason", ErrUnknown)
	}
	if result.StopReason != "end_turn" {
		return fmt.Errorf("ACP 回合结束: %s", result.StopReason)
	}
	return nil
}
func (s *acpSession) Close() { s.client.stop() }

func handleACPRequests(client *rpcClient, servers []acpServer) {
	for {
		select {
		case <-client.done:
			return
		case msg := <-client.events:
			if len(msg.ID) == 0 {
				continue
			}
			if msg.Method != "session/request_permission" {
				_ = client.rejectServerRequest(msg)
				continue
			}
			var req struct {
				ToolCall struct {
					Meta struct {
						Gemini struct {
							MCP struct {
								Server string `json:"server_name"`
							}
						} `json:"gemini-cli"`
						Claude struct {
							MCPServer struct{ Name, Source string } `json:"mcpServer"`
						} `json:"claudeCode"`
					} `json:"_meta"`
				}
				Options []struct{ OptionID, Kind string }
			}
			_ = json.Unmarshal(msg.Params, &req)
			want := "reject_once"
			for _, server := range servers {
				if req.ToolCall.Meta.Gemini.MCP.Server == server.Name || (req.ToolCall.Meta.Claude.MCPServer.Name == server.Name && req.ToolCall.Meta.Claude.MCPServer.Source == "dynamic") {
					want = "allow_once"
					break
				}
			}
			outcome := map[string]string{"outcome": "cancelled"}
			for _, option := range req.Options {
				if option.Kind == want {
					outcome = map[string]string{"outcome": "selected", "optionId": option.OptionID}
					break
				}
			}
			_ = client.write(map[string]any{"id": msg.ID, "result": map[string]any{"outcome": outcome}})
		}
	}
}
