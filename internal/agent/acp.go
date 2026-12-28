package agent

import (
	"cmp"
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

	"github.com/fishioon/aicat/internal/agent/transport"
	"github.com/fishioon/aicat/internal/channelplugin"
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
	var home string
	if cmd.ACP != nil || cmd.ModelAPI != "" {
		home = cmd.ACP.Home(options.Home, cmp.Or(cmd.AgentID, room.Agent), cmd.ModelAPI)
		if err = os.MkdirAll(home, 0700); err != nil {
			return nil, err
		}
		if cmd.ACP == nil {
			process.Env = channelplugin.RuntimeEnv(filepath.Dir(cmd.Command), home, os.TempDir())
		} else {
			process.Env = cmd.ACP.Environment(filepath.Dir(cmd.Command), home, os.TempDir())
			if room.Agent == "" && (room.Workspace == "" || room.Workspace == options.Home) {
				process.Dir = home
				room.Workspace = home
			}
		}
	}
	if cmd.ModelAPI != "" {
		if options.ModelBaseURL == "" || room.Model == "" {
			return nil, errors.New("缺少供应商模型或网关地址")
		}
		if cmd.ConfigureGateway != nil {
			cleanup, e := cmd.ConfigureGateway(process, home, options.ModelBaseURL, room.Model)
			if e != nil {
				return nil, e
			}
			defer cleanup()
		} else if cmd.ACP != nil {
			process.Env = append(process.Env, "OPENAI_BASE_URL="+options.ModelBaseURL, "OPENAI_API_KEY=aicat", "OPENAI_MODEL="+room.Model)
		} else {
			process.Env = append(process.Env, "AICAT_MODEL_BASE_URL="+options.ModelBaseURL, "AICAT_MODEL="+room.Model, "AICAT_MODEL_API="+cmd.ModelAPI)
		}
	}
	cmd.ConfigureNetwork(process)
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
	go handleACPRequests(client, nil)
	callCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	info, err := client.InitializeACP(callCtx, len(servers) > 0)
	if err != nil {
		return nil, err
	}
	params, method := map[string]any{"cwd": room.Workspace, "mcpServers": servers}, "session/new"
	if id != "" {
		params["sessionId"] = id
		method = info.ResumeMethod
	}
	raw, err := client.Request(callCtx, method, params)
	if err != nil {
		return nil, acpError(err)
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
		model := room.Model
		if (cmd.ACP != nil || cmd.ConfigureGateway != nil) && cmd.ModelAPI != "" {
			// Some agents qualify the model ID with a runtime profile. Accept the
			// current selection only when its advertised name matches the exact model.
			for _, m := range s.selection.models {
				if m.Model == s.selection.current && m.DisplayName == model {
					model = m.Model
					break
				}
			}
		}
		if err = s.setModel(callCtx, model); err != nil {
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
		if errors.Is(acpError(err), ErrACPLogin) {
			return ErrACPLogin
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

func handleACPRequests(client *transport.Client, status chan json.RawMessage) {
	for {
		select {
		case <-client.Done:
			return
		case msg := <-client.Events:
			if len(msg.ID) == 0 {
				if status != nil && msg.Method == "auth/status_update" {
					// Each notification replaces the previous account snapshot.
					select {
					case <-status:
					default:
					}
					status <- msg.Params
				}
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

func (a acpDriver) ListModels(ctx context.Context, cmd Command, workspace string) ([]Model, error) {
	session, err := openACP(ctx, cmd, Runtime{Home: a.options.Home}, RoomSession{Workspace: workspace}, "")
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
