package agent

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/fishioon/aicat/internal/config"
	"github.com/fishioon/aicat/internal/provider"
)

type Model struct {
	Model       string `json:"model"`
	DisplayName string `json:"displayName"`
	IsDefault   bool   `json:"isDefault"`
}

type SessionState struct {
	CallerHash       string `json:"callerHash,omitempty"`
	HeadersHash      string `json:"headersHash,omitempty"`
	Agent            string `json:"agent,omitempty"`
	ThreadID         string `json:"threadId,omitempty"`
	InstructionsHash string `json:"instructionsHash,omitempty"`
	ContextHash      string `json:"contextHash,omitempty"`
	Model            string `json:"model,omitempty"`
}

type RoomSession struct {
	Workspace     string
	Agent         string
	Model         string
	Instructions  string
	Context       string
	HasContext    bool
	Headers       map[string]string
	HeaderServers []string
}

type Session interface {
	Turn(context.Context, string, string, chan<- struct{}) error
	Close()
}

type Steerable interface {
	Steer(context.Context, string) error
}

type Runner struct {
	codex   *codexRunner
	options Options
}

func New(options Options) *Runner { return &Runner{newCodex(options), options} }
func (r *Runner) Close()          { r.codex.Close() }

func providerModels(store *provider.Store) []Model {
	models := []Model{}
	for _, m := range store.ResponsesModels() {
		name := m.Name
		if name == "" {
			name = m.ID
		}
		models = append(models, Model{Model: m.Provider + "/" + m.ID, DisplayName: m.ProviderName + " / " + name})
	}
	return models
}

func ListModels(ctx context.Context, home string, execution config.MessageExecution, id, workspace string) ([]Model, error) {
	if id == config.DefaultMessageAgent {
		store, err := provider.Open(home)
		if err != nil {
			return nil, err
		}
		return providerModels(store), nil
	}
	cmd, err := execution.ACPCommand(id)
	if err != nil {
		return nil, err
	}
	s, err := openACP(ctx, cmd, Options{}, RoomSession{Workspace: workspace}, "")
	if err != nil {
		return nil, err
	}
	defer s.Close()
	return s.selection.models, nil
}

func readTokenFile(path, label string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read %s token: %w", label, err)
	}
	val := strings.TrimSpace(string(raw))
	if val == "" {
		return "", fmt.Errorf("%s token is empty", label)
	}
	return val, nil
}

func shaHex(v any) string {
	var raw []byte
	switch x := v.(type) {
	case string:
		raw = []byte(x)
	default:
		raw, _ = json.Marshal(x)
	}
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

func (r *Runner) Open(ctx context.Context, execution config.MessageExecution, room RoomSession, previous SessionState) (Session, SessionState, error) {
	if room.Agent == config.DefaultMessageAgent {
		if room.Model == "" {
			return nil, SessionState{}, errors.New("请在 Room 或默认设置中选择 aicat 供应商模型")
		}
		if r.options.Providers == nil || !slices.ContainsFunc(providerModels(r.options.Providers), func(m Model) bool { return m.Model == room.Model }) {
			return nil, SessionState{}, fmt.Errorf("模型 %s 不可用，请在 aicat 接入供应商并选择已启用的模型", room.Model)
		}
	}
	if previous.Agent == "" {
		previous.Agent = config.DefaultMessageAgent
	}
	if previous.Agent != room.Agent || previous.Model != room.Model {
		if previous.Agent == config.DefaultMessageAgent && previous.ThreadID != "" {
			if err := r.codex.Unsubscribe(ctx, previous.ThreadID); err != nil {
				return nil, SessionState{}, err
			}
		}
		previous = SessionState{}
	}
	headersHash := shaHex(struct {
		Headers map[string]string
		Servers []string
	}{room.Headers, room.HeaderServers})
	callerHash := shaHex([]string{room.Headers["X-Aicat-Peer"], room.Headers["X-Aicat-Peer-Identity"]})
	if previous.ThreadID != "" && previous.Agent == config.DefaultMessageAgent && previous.HeadersHash != headersHash {
		if err := r.codex.Unsubscribe(ctx, previous.ThreadID); err != nil {
			return nil, SessionState{}, err
		}
	}
	if previous.HeadersHash != headersHash && previous.CallerHash != callerHash {
		previous = SessionState{}
	}
	next := SessionState{CallerHash: callerHash, HeadersHash: headersHash, Agent: room.Agent, Model: room.Model, InstructionsHash: shaHex(room.Instructions), ContextHash: shaHex(room.Context)}
	if room.Agent != config.DefaultMessageAgent {
		cmd, err := execution.ACPCommand(room.Agent)
		if err != nil {
			return nil, SessionState{}, err
		}
		s, err := openACP(ctx, cmd, r.options, room, previous.ThreadID)
		if err != nil {
			return nil, SessionState{}, err
		}
		next.ThreadID = s.id
		return s, next, nil
	}
	s, err := r.codex.openRoom(ctx, execution.CodexBinary, room, previous, next)
	if err != nil {
		return nil, SessionState{}, err
	}
	next.ThreadID = s.id
	return s, next, nil
}

type codexSession struct {
	runner *codexRunner
	id     string
	model  string
}

func (r *codexRunner) openRoom(ctx context.Context, binary string, room RoomSession, previous, next SessionState) (*codexSession, error) {
	headers := map[string]any{}
	for _, server := range room.HeaderServers {
		for name, value := range room.Headers {
			headers["mcp_servers."+server+".http_headers."+name] = value
		}
	}
	id, err := r.Thread(ctx, binary, room.Workspace, previous.ThreadID, ThreadOptions{Instructions: room.Instructions, Model: room.Model, Config: headers})
	if err != nil {
		return nil, err
	}
	if previous.ThreadID != "" && previous.InstructionsHash != next.InstructionsHash {
		if err = r.InjectText(ctx, id, "developer", room.Instructions); err != nil {
			return nil, err
		}
	}
	if previous.ContextHash != next.ContextHash && (previous.ThreadID != "" || room.HasContext) {
		if err = r.InjectText(ctx, id, "user", room.Context); err != nil {
			return nil, err
		}
	}
	return &codexSession{r, id, room.Model}, nil
}

func (s *codexSession) Turn(ctx context.Context, taskID, prompt string, started chan<- struct{}) error {
	return s.runner.TurnWithModel(ctx, s.id, taskID, prompt, s.model, started)
}
func (s *codexSession) Steer(ctx context.Context, prompt string) error {
	return s.runner.Steer(ctx, s.id, prompt)
}
func (s *codexSession) Close() {}
