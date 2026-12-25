package agent

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"sync"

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
	config.RoomSettings
	Prompts   config.RoomPrompts
	Scene     string
	Workspace string
	Headers   map[string]string

	public     *config.PublicContent
	sshDir     string
	sshDomains []string
	token      string
}

type Session interface {
	Turn(context.Context, string, string, chan<- struct{}) error
	Close()
}

type Steerable interface {
	Steer(context.Context, string) error
}

type Runner struct {
	mu      sync.Mutex
	active  map[string]int
	reload  bool
	codex   *codexRunner
	options Options
}

func New(options Options) *Runner {
	return &Runner{codex: newCodex(options), options: options, active: map[string]int{}}
}
func (r *Runner) Close() {
	r.codex.Close()
}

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
	cmd, err := ResolveACP(home, execution, id)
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

func (r *Runner) Open(ctx context.Context, execution config.MessageExecution, room RoomSession, previous SessionState) (session Session, state SessionState, err error) {
	if room.Agent == config.DefaultMessageAgent {
		if room.Model == "" {
			return nil, SessionState{}, errors.New("请在 Room 或默认设置中选择 aicat 供应商模型")
		}
		if r.options.Providers == nil || !slices.ContainsFunc(providerModels(r.options.Providers), func(m Model) bool { return m.Model == room.Model }) {
			return nil, SessionState{}, fmt.Errorf("模型 %s 不可用，请在 aicat 接入供应商并选择已启用的模型", room.Model)
		}
	}
	release := r.acquire(room.Agent)
	defer func() {
		if err != nil {
			release()
		}
	}()
	if previous.Agent == "" {
		previous.Agent = config.DefaultMessageAgent
	}
	role := ""
	if room.Agent == config.DefaultMessageAgent {
		role = r.options.CodexRole
		room.public = r.options.Public
	}
	headersHash := shaHex(room.Headers)
	if room.Agent == config.DefaultMessageAgent && r.options.IssueRoomToken != nil {
		room.token = r.options.IssueRoomToken(room.Headers)
		if runtime.GOOS == "darwin" && r.options.SSHConfig != nil && room.Headers["X-Aicat-Room-Kind"] == "direct" && room.token != "" {
			dir, domains, err := r.options.SSHConfig(room.Headers["X-Aicat-Room"], room.token)
			if err != nil {
				return nil, SessionState{}, err
			}
			room.sshDir, room.sshDomains = dir, domains
			if dir != "" {
				headersHash = shaHex([]string{headersHash, dir})
			}
		}
	}
	instructionsHash := shaHex([]string{role, room.instructions()})
	callerHash := shaHex([]string{room.Headers["X-Aicat-Peer"], room.Headers["X-Aicat-Peer-Identity"]})
	// Injecting replacement instructions would leave the old rules in the thread.
	reset := previous.Agent != room.Agent || previous.Model != room.Model || previous.InstructionsHash != instructionsHash
	if previous.ThreadID != "" && previous.Agent == config.DefaultMessageAgent && (reset || previous.HeadersHash != headersHash) {
		if err := r.codex.Unsubscribe(ctx, previous.ThreadID); err != nil {
			return nil, SessionState{}, err
		}
	}
	if reset || previous.HeadersHash != headersHash && previous.CallerHash != callerHash {
		previous = SessionState{}
	}
	next := SessionState{CallerHash: callerHash, HeadersHash: headersHash, Agent: room.Agent, Model: room.Model, InstructionsHash: instructionsHash, ContextHash: shaHex(room.contextInput())}
	if room.Agent != config.DefaultMessageAgent {
		cmd, err := ResolveACP(r.options.Home, execution, room.Agent)
		if err != nil {
			return nil, SessionState{}, err
		}
		s, err := openACP(ctx, cmd, r.options, room, previous.ThreadID)
		if err != nil {
			return nil, SessionState{}, err
		}
		s.release = release
		next.ThreadID = s.id
		return s, next, nil
	}
	s, err := r.codex.openRoom(ctx, execution.CodexBinary, room, previous, next)
	if err != nil {
		return nil, SessionState{}, err
	}
	s.release = release
	next.ThreadID = s.id
	return s, next, nil
}

type codexSession struct {
	release func()
	runner  *codexRunner
	id      string
	model   string
}

func (r *codexRunner) openRoom(ctx context.Context, binary string, room RoomSession, previous, next SessionState) (*codexSession, error) {
	headers := map[string]any{}
	if room.token != "" {
		headers["mcp_servers.aicat.http_headers.Authorization"] = "Bearer " + room.token
	}
	if roomID := room.Headers["X-Aicat-Room"]; roomID != "" {
		headers["mcp_servers.aicat.http_headers.X-Aicat-Room"] = roomID
	}
	if room.sshDir != "" {
		headers["permissions.aicat-room.filesystem"] = roomFilesystem(r.options, room.sshDir)
		headers["allow_login_shell"] = false
		headers["shell_environment_policy.set"] = map[string]string{"PATH": room.sshDir + ":/usr/bin:/bin:/usr/sbin:/sbin:/opt/homebrew/bin"}
	}
	id, err := r.thread(ctx, binary, previous.ThreadID, room, headers)
	if err != nil {
		return nil, err
	}
	resumed := previous.ThreadID != "" && id == previous.ThreadID
	if (resumed && previous.ContextHash != next.ContextHash) || (!resumed && len(room.Context) > 0) {
		if err = r.injectContext(ctx, id, room.contextInput()); err != nil {
			return nil, err
		}
	}
	return &codexSession{runner: r, id: id, model: room.Model}, nil
}

func (s *codexSession) Turn(ctx context.Context, taskID, prompt string, started chan<- struct{}) error {
	return s.runner.TurnWithModel(ctx, s.id, taskID, prompt, s.model, started)
}
func (s *codexSession) Steer(ctx context.Context, prompt string) error {
	return s.runner.Steer(ctx, s.id, prompt)
}
func (s *codexSession) Close() { s.release() }
