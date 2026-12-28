package agent

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/fishioon/aicat/internal/channelplugin"
	"github.com/fishioon/aicat/internal/config"
	"github.com/fishioon/aicat/internal/kit"
	"github.com/fishioon/aicat/internal/provider"
)

type SessionState struct {
	AccountSession   string `json:"accountSession,omitempty"`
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

	Public     *config.PublicContent
	SSHDir     string
	sshDomains []string
	Token      string
}

type Session interface {
	Turn(context.Context, string, string, chan<- struct{}) error
	Close()
}

type Steerable interface {
	Steer(context.Context, string) error
}

// Runtime contains process configuration. The host alone issues credentials and selects workspace grants.
type Runtime struct {
	UseAccount   bool
	Home         string
	ModelBaseURL string
	Providers    *provider.Store
	MCPURL       string
	MCPTokenFile string
}

type Options struct {
	AgentNetwork func(string) []string
	Runtime
	SSHConfig      func(room, token string) (string, []string, error)
	IssueRoomToken func(map[string]string) string
	Public         *config.PublicContent
}

var (
	ErrTurnEnded = errors.New("Agent 回合已结束")
	ErrUnknown   = errors.New("Agent 任务结果不明")
)

// Resume carries only the continuation authorized for the current caller.
type Resume struct {
	ThreadID       string
	ContextChanged bool
}

// Driver opens a conversational session. Live steering is optional.
type Driver interface {
	Open(context.Context, Command, RoomSession, Resume) (Session, string, error)
	Close()
}

type Definition struct {
	ConfigureGateway GatewaySetup
	Account          *AccountActions
	New              func(Runtime) Driver
	Role             string
	PublicFiles      bool
	PrivateSSH       bool
}

type Runner struct {
	plugins       *channelplugin.Store
	mu            sync.Mutex
	changing      map[string]bool
	active        map[string]int
	reload        map[string]bool
	drivers       map[driverKey]Driver
	discovered    map[string][]Model
	modelsChanged kit.Notifier
	definitions   map[string]Definition
	options       Options
	closed        bool
}

func New(options Options, definitions map[string]Definition) *Runner {
	plugins := channelplugin.New(options.Home)
	plugins.AgentNetwork = options.AgentNetwork
	return &Runner{
		plugins:     plugins,
		options:     options,
		definitions: definitions,
		drivers:     map[driverKey]Driver{},
		discovered:  map[string][]Model{},
		active:      map[string]int{},
		changing:    map[string]bool{},
		reload:      map[string]bool{},
	}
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

func (r *Runner) Open(ctx context.Context, room RoomSession, previous SessionState) (session Session, state SessionState, err error) {
	if r == nil {
		return nil, SessionState{}, errors.New("Agent 未启动")
	}
	release := r.acquire(room.Agent)
	if release == nil {
		return nil, SessionState{}, errChanging
	}
	defer func() {
		if err != nil {
			release()
		}
	}()
	cmd, err := r.resolveCommand(room.Agent)
	if err != nil {
		return nil, SessionState{}, err
	}
	if cmd.ModelAPI != "" {
		if room.Model == "" {
			return nil, SessionState{}, errors.New("请先接入供应商并选择可用模型")
		}
		account := r.definitions[room.Agent].Account
		if account != nil && strings.HasPrefix(room.Model, account.ID+"/") {
			cmd.AccountSession = cmd.Settings.AccountSession
			if cmd.AccountSession == "" || cmd.AccountSession != room.AccountSession {
				return nil, SessionState{}, ErrSignInRequired
			}
		}
		if !slices.ContainsFunc(r.Models(room.Agent, cmd.ModelAPI, cmd.Settings), func(m Model) bool { return m.Model == room.Model }) {
			return nil, SessionState{}, fmt.Errorf("模型 %s 不可用，请选择已启用且兼容的对话模型", room.Model)
		}
	}
	room.AccountSession = cmd.AccountSession
	if cmd.ACP != nil {
		room.AccountSession = cmd.Settings.ACPRevision
	}
	driver, def, err := r.driver(room.Agent, cmd)
	if err != nil {
		return nil, SessionState{}, err
	}
	if def.PublicFiles {
		room.Public = r.options.Public
	}
	headersHash := shaHex(room.Headers)
	if r.options.IssueRoomToken != nil {
		room.Token = r.options.IssueRoomToken(room.Headers)
		if def.PrivateSSH && runtime.GOOS == "darwin" && r.options.SSHConfig != nil && room.Headers["X-Aicat-Room-Kind"] == "direct" && room.Token != "" {
			dir, domains, err := r.options.SSHConfig(room.Headers["X-Aicat-Room"], room.Token)
			if err != nil {
				return nil, SessionState{}, err
			}
			room.SSHDir, room.sshDomains = dir, domains
			if dir != "" {
				headersHash = shaHex([]string{headersHash, dir})
			}
		}
	}
	instructionsHash := shaHex([]string{def.Role, room.Instructions()})
	callerHash := shaHex([]string{room.Headers["X-Aicat-Peer"], room.Headers["X-Aicat-Peer-Identity"]})
	// Injecting replacement instructions would leave the old rules in the thread.
	reset := previous.AccountSession != room.AccountSession || previous.Agent != room.Agent || previous.Model != room.Model || previous.InstructionsHash != instructionsHash
	if previous.ThreadID != "" && (reset || previous.HeadersHash != headersHash) {
		if err := r.unsubscribe(ctx, previous); err != nil {
			return nil, SessionState{}, err
		}
	}
	if reset || previous.HeadersHash != headersHash && previous.CallerHash != callerHash {
		previous = SessionState{}
	}
	next := SessionState{AccountSession: room.AccountSession, CallerHash: callerHash, HeadersHash: headersHash, Agent: room.Agent, Model: room.Model, InstructionsHash: instructionsHash, ContextHash: shaHex(room.ContextInput())}
	resume := Resume{ThreadID: previous.ThreadID, ContextChanged: previous.ContextHash != next.ContextHash}
	if cmd.AccountSession != "" {
		// Native protocols expect their own slug. Persist the qualified ID above.
		_, room.Model, _ = strings.Cut(room.Model, "/")
		cmd.ModelAPI = ""
	}
	opened, threadID, err := driver.Open(ctx, cmd, room, resume)
	if err != nil {
		if errors.Is(err, ErrSignInRequired) || errors.Is(err, ErrACPLogin) {
			r.rememberModels(room.Agent, nil)
		}
		return nil, SessionState{}, err
	}
	next.ThreadID = threadID
	held := heldSession{Session: opened, close: sync.OnceFunc(func() { opened.Close(); release() })}
	if steer, ok := opened.(Steerable); ok {
		return struct {
			heldSession
			Steerable
		}{held, steer}, next, nil
	}
	return held, next, nil
}

type heldSession struct {
	Session
	close func()
}

func (s heldSession) Close() { s.close() }
