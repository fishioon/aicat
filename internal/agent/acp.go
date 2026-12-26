package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/fishioon/aicat/internal/agent/transport"
	"github.com/fishioon/aicat/internal/config"
)

type acpSession struct {
	client    *transport.Client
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
	_, err := s.client.Request(ctx, method, params)
	return err
}

func acpServers(options Runtime, room RoomSession) []acpServer {
	if options.MCPURL == "" {
		return []acpServer{}
	}
	headers := []acpHeader{}
	if room.Token != "" {
		headers = append(headers, acpHeader{"Authorization", "Bearer " + room.Token})
	}
	if roomID := room.Headers["X-Aicat-Room"]; roomID != "" {
		headers = append(headers, acpHeader{"X-Aicat-Room", roomID})
	}
	return []acpServer{{"http", "aicat", options.MCPURL, headers}}
}

func acpProcess(spec Command, room RoomSession) (*exec.Cmd, error) {
	args := spec.Args
	// Model discovery can run in the application home. Only a Room turn has a Room ID.
	if id := room.Headers["X-Aicat-Room"]; id != "" && len(spec.RoomArgs) != 0 {
		dir, err := filepath.Abs(room.Workspace)
		if err != nil {
			return nil, err
		}
		dir, err = filepath.EvalSymlinks(dir)
		if err != nil {
			return nil, err
		}
		if !config.ValidRoomID(id) || filepath.Base(dir) != id {
			return nil, errors.New("Room 标识与工作目录不匹配")
		}
		expand := strings.NewReplacer("${roomDir}", dir, "${roomId}", id)
		args = slices.Clone(args)
		for _, arg := range spec.RoomArgs {
			args = append(args, expand.Replace(arg))
		}
	}
	cmd := exec.Command(spec.Command, args...)
	cmd.Dir = room.Workspace
	return cmd, nil
}

func openACP(ctx context.Context, cmd Command, options Runtime, room RoomSession, id string) (_ *acpSession, err error) {
	process, err := acpProcess(cmd, room)
	if err != nil {
		return nil, err
	}
	if cmd.ModelAPI != "" {
		if options.ModelBaseURL == "" || room.Model == "" {
			return nil, errors.New("缺少供应商模型或网关地址")
		}
		process.Env = append(process.Environ(), "AICAT_MODEL_BASE_URL="+options.ModelBaseURL, "AICAT_MODEL="+room.Model, "AICAT_MODEL_API="+cmd.ModelAPI)
	}
	servers := acpServers(options, room)
	client, err := transport.Start(process, "2.0")
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			client.Stop()
		}
	}()
	go handleACPRequests(client)
	callCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	raw, err := client.Request(callCtx, "initialize", map[string]any{"protocolVersion": 1, "clientCapabilities": struct{}{}, "clientInfo": map[string]string{"name": "aicat", "version": "1"}})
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
	raw, err = client.Request(callCtx, method, params)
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
	text := s.room.Instructions() + "\n\n" + s.room.ContextInput() + "\n\n" + prompt
	raw, err := s.client.Request(ctx, "session/prompt", map[string]any{"sessionId": s.id, "prompt": []map[string]string{{"type": "text", "text": text}}})
	if err != nil {
		if ctx.Err() != nil {
			_ = s.client.Notify("session/cancel", map[string]string{"sessionId": s.id})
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

func (s *acpSession) Close() {
	s.client.Stop()
}

func handleACPRequests(client *transport.Client) {
	for {
		select {
		case <-client.Done:
			return
		case msg := <-client.Events:
			if len(msg.ID) == 0 {
				continue
			}
			if msg.Method != "session/request_permission" {
				_ = client.RejectServerRequest(msg)
				continue
			}
			_ = client.Respond(msg.ID, map[string]any{"outcome": rejectACPPermission(msg.Params)})
		}
	}
}

func rejectACPPermission(params json.RawMessage) map[string]string {
	var req struct {
		Options []struct{ OptionID, Kind string }
	}
	if json.Unmarshal(params, &req) == nil {
		for _, opt := range req.Options {
			if opt.Kind == "reject_once" && opt.OptionID != "" {
				return map[string]string{"outcome": "selected", "optionId": opt.OptionID}
			}
		}
	}
	return map[string]string{"outcome": "cancelled"}
}

type acpDriver struct{ options Runtime }

func (acpDriver) ListModels(ctx context.Context, cmd Command, workspace string) ([]Model, error) {
	session, err := openACP(ctx, cmd, Runtime{}, RoomSession{Workspace: workspace}, "")
	if err != nil {
		return nil, err
	}
	defer session.Close()
	return session.selection.models, nil
}

func (a acpDriver) Open(ctx context.Context, cmd Command, room RoomSession, previous Resume) (Session, string, error) {
	session, err := openACP(ctx, cmd, a.options, room, previous.ThreadID)
	if err != nil {
		return nil, "", err
	}
	return session, session.id, nil
}

func (acpDriver) Close() {}
