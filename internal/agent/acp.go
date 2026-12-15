package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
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

type acpModelOption struct {
	Value   string
	Name    string
	Options []acpModelOption
}

type acpSessionResult struct {
	SessionID     string
	ConfigOptions []struct {
		ID, Type, Category string
		CurrentValue       json.RawMessage
		Options            []acpModelOption
	}
	Models struct {
		CurrentModelID  string
		AvailableModels []struct{ ModelID, Name string }
	}
}

type acpModelSelection struct {
	configID, current string
	models            []Model
}

func (res acpSessionResult) modelSelection() acpModelSelection {
	out := acpModelSelection{models: []Model{}}
	for _, opt := range res.ConfigOptions {
		if opt.Type != "select" || (opt.Category != "model" && opt.ID != "model") {
			continue
		}
		out.configID = opt.ID
		_ = json.Unmarshal(opt.CurrentValue, &out.current)
		for _, group := range opt.Options {
			items := group.Options
			if items == nil {
				items = []acpModelOption{group}
			}
			for _, item := range items {
				if item.Value != "" {
					out.models = append(out.models, Model{item.Value, item.Name, item.Value == out.current})
				}
			}
		}
		return out
	}
	out.current = res.Models.CurrentModelID
	for _, m := range res.Models.AvailableModels {
		out.models = append(out.models, Model{m.ModelID, m.Name, m.ModelID == out.current})
	}
	return out
}

func (s *acpSession) setModel(ctx context.Context, model string) error {
	if model == s.selection.current {
		return nil
	}
	if !slices.ContainsFunc(s.selection.models, func(m Model) bool { return m.Model == model }) {
		return fmt.Errorf("Agent 无法选择模型 %q", model)
	}
	method, params := "session/set_model", map[string]string{"sessionId": s.id, "modelId": model}
	if s.selection.configID != "" {
		method, params = "session/set_config_option", map[string]string{"sessionId": s.id, "configId": s.selection.configID, "value": model}
	}
	_, err := s.client.request(ctx, method, params)
	return err
}

func acpServers(options Options, room RoomSession) ([]acpServer, error) {
	configs := map[string]config.MCPServer{}
	maps.Copy(configs, options.MCPServers)
	if options.MCPURL != "" {
		configs["aicat"] = config.MCPServer{URL: options.MCPURL, TokenFile: options.MCPTokenFile}
	}
	servers := make([]acpServer, 0, len(configs))
	for name, conf := range configs {
		headers := []acpHeader{}
		if conf.TokenFile != "" {
			token, err := readTokenFile(conf.TokenFile, "MCP "+name)
			if err != nil {
				return nil, fmt.Errorf("读取 MCP %s 凭据: %w", name, err)
			}
			headers = append(headers, acpHeader{"Authorization", "Bearer " + token})
		} else if conf.TokenEnv != "" {
			token := strings.TrimSpace(os.Getenv(conf.TokenEnv))
			if token == "" {
				return nil, fmt.Errorf("MCP %s 凭据为空", name)
			}
			headers = append(headers, acpHeader{"Authorization", "Bearer " + token})
		}
		if slices.Contains(room.HeaderServers, name) {
			for k, v := range room.Headers {
				headers = append(headers, acpHeader{k, v})
			}
		}
		servers = append(servers, acpServer{"http", name, conf.URL, headers})
	}
	return servers, nil
}

func acpProcess(spec config.ACPCommand, workspace string) *exec.Cmd {
	cmd := exec.Command(spec.Command, spec.Args...)
	dirs := []string{"/opt/homebrew/bin", "/usr/local/bin"}
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(home, ".local", "bin"))
	}
	if errors.Is(cmd.Err, exec.ErrNotFound) {
		for _, dir := range dirs {
			if binary, err := exec.LookPath(filepath.Join(dir, spec.Command)); err == nil {
				cmd = exec.Command(binary, spec.Args...)
				break
			}
		}
	}
	cmd.Dir = workspace
	search := filepath.SplitList(os.Getenv("PATH"))
	for _, dir := range dirs {
		if !slices.Contains(search, dir) {
			search = append(search, dir)
		}
	}
	cmd.Env = append(cmd.Environ(), "PATH="+strings.Join(search, string(os.PathListSeparator)))
	return cmd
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
	params, method := map[string]any{"cwd": room.Workspace, "mcpServers": servers}, "session/new"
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
	text := s.room.instructions() + "\n\n" + s.room.contextInput() + "\n\n" + prompt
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
			for _, opt := range req.Options {
				if opt.Kind == want {
					outcome = map[string]string{"outcome": "selected", "optionId": opt.OptionID}
					break
				}
			}
			_ = client.respond(msg.ID, map[string]any{"outcome": outcome})
		}
	}
}
