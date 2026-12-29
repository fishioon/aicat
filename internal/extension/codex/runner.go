package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fishioon/aicat/internal/agent"
	"github.com/fishioon/aicat/internal/agent/transport"
	"github.com/fishioon/aicat/internal/extension/codex/spec"
	layout "github.com/fishioon/aicat/internal/home"
)

const (
	ID              = spec.ID
	codexDelegation = "根据当前会话的任务指引自主决定是否委派子任务。"
	role            = "你是当前会话的智能助手，负责理解需求、执行任务并交付结果。"
)

type codexRunner struct {
	options     agent.Runtime
	unsubscribe func()
	mu          sync.Mutex
	client      *transport.Client
	sessions    map[string]*turnSession
	closed      bool
	loaded      map[string]bool
}

type turnSession struct {
	events chan transport.Message
	done   chan struct{}
	id     string
}

func Definition() agent.Definition {
	return agent.Definition{
		Role:        role,
		Account:     &agent.AccountActions{ID: "@chatgpt", Name: "ChatGPT", Login: login, Logout: logout},
		PublicFiles: true,
		PrivateSSH:  true,
		New: func(o agent.Runtime) agent.Driver {
			r := &codexRunner{options: o, sessions: map[string]*turnSession{}}
			if !o.UseAccount {
				r.unsubscribe = cacheRoomModels(o.Providers, catalogPath(o.Home), role)
			}
			return r
		},
	}
}

func catalogPath(home string) string {
	return filepath.Join(layout.Cache(home), "codex-models.json")
}

func (r *codexRunner) connect(ctx context.Context, cli agent.Command, workspace string) (*transport.Client, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil, errors.New("Codex 驱动已停止")
	}
	if (cli.AccountSession != "") != r.options.UseAccount {
		return nil, errors.New("模型来源已更改，请重试")
	}
	if r.client != nil && !r.client.IsDone() {
		return r.client, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	client, err := startCodexClient(cli, workspace, r.options)
	if err != nil {
		return nil, err
	}
	r.client, r.loaded = client, map[string]bool{}
	go r.route(client)
	return client, nil
}

func (r *codexRunner) route(client *transport.Client) {
	for {
		select {
		case <-client.Done:
			return
		case event := <-client.Events:
			var p struct {
				ThreadID string `json:"threadId"`
			}
			_ = json.Unmarshal(event.Params, &p)
			r.mu.Lock()
			session := r.sessions[p.ThreadID]
			r.mu.Unlock()
			if session == nil {
				if len(event.ID) > 0 {
					_ = client.RejectServerRequest(event)
				}
				continue
			}
			if event.Method == "turn/completed" || event.Method == "model/rerouted" || len(event.ID) > 0 {
				select {
				case session.events <- event:
				case <-session.done:
				case <-client.Done:
					return
				}
			} else {
				select {
				case session.events <- event:
				case <-session.done:
				case <-client.Done:
					return
				default:
				}
			}
		}
	}
}

func (r *codexRunner) thread(ctx context.Context, cli agent.Command, threadID string, room agent.RoomSession, headers map[string]any) (string, error) {
	workspace := room.Workspace
	client, err := r.connect(ctx, cli, filepath.Dir(workspace))
	if err != nil {
		return "", err
	}
	if r.options.UseAccount {
		if err := requireAccount(ctx, client); err != nil {
			return "", err
		}
	}
	r.mu.Lock()
	loaded := r.loaded[threadID]
	r.mu.Unlock()
	if threadID != "" && loaded {
		return threadID, nil
	}
	roots := []string{workspace}
	if room.Public != nil {
		roots = append(roots, room.Public.Directory)
	}
	params := map[string]any{"cwd": workspace, "approvalPolicy": "never", "permissions": "aicat-room", "runtimeWorkspaceRoots": roots, "developerInstructions": room.Instructions()}
	if !r.options.UseAccount {
		params["modelProvider"] = "aicat"
	}
	if room.Model != "" {
		params["model"] = room.Model
	}
	if len(headers) > 0 {
		params["config"] = headers
	}
	method := "thread/start"
	if threadID == "" {
		params["serviceName"] = "aicat_messages"
	} else {
		method, params["threadId"], params["excludeTurns"] = "thread/resume", threadID, true
	}
	callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	result, err := client.Request(callCtx, method, params)
	if err != nil && threadID != "" && isMissingThreadError(err) {
		slog.Warn("codex thread missing, starting fresh thread", "thread", threadID, "err", err)
		delete(params, "threadId")
		delete(params, "excludeTurns")
		params["serviceName"] = "aicat_messages"
		threadID = ""
		result, err = client.Request(callCtx, "thread/start", params)
	}
	if err != nil {
		return "", err
	}
	var resp struct {
		Model  string `json:"model"`
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
	}
	if json.Unmarshal(result, &resp) != nil || resp.Thread.ID == "" {
		return "", errors.New("Codex 未返回 thread.id")
	}
	if room.Model != "" && resp.Model != "" && resp.Model != room.Model {
		slog.Warn("codex thread model differs from Room model", "thread", resp.Thread.ID, "room", room.Model, "codex", resp.Model)
	}
	if threadID != "" && threadID != resp.Thread.ID {
		return "", errors.New("Codex 恢复了不同的会话")
	}
	r.mu.Lock()
	r.loaded[resp.Thread.ID] = true
	r.mu.Unlock()
	return resp.Thread.ID, nil
}

func isMissingThreadError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "no rollout found") || strings.Contains(msg, "thread not found")
}

func (r *codexRunner) Unsubscribe(ctx context.Context, threadID string) error {
	r.mu.Lock()
	client := r.client
	loaded := r.loaded[threadID]
	delete(r.loaded, threadID)
	r.mu.Unlock()
	if !loaded || client == nil || client.IsDone() {
		return nil
	}
	callCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	_, err := client.Request(callCtx, "thread/unsubscribe", map[string]string{"threadId": threadID})
	return err
}

func (r *codexRunner) injectContext(ctx context.Context, threadID, text string) error {
	r.mu.Lock()
	client := r.client
	r.mu.Unlock()
	if client == nil || client.IsDone() {
		return errors.New("Codex 连接已关闭")
	}
	callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	_, err := client.Request(callCtx, "thread/inject_items", map[string]any{"threadId": threadID, "items": []any{map[string]any{"type": "message", "role": "user", "content": []any{map[string]string{"type": "input_text", "text": text}}}}})
	return err
}

func (r *codexRunner) TurnWithModel(ctx context.Context, threadID, taskID, prompt, model string, started chan<- struct{}) error {
	r.mu.Lock()
	client := r.client
	if client == nil || client.IsDone() || r.closed {
		r.mu.Unlock()
		return errors.New("Codex 连接已关闭")
	}
	if r.sessions[threadID] != nil {
		r.mu.Unlock()
		return errors.New("Room 已有任务运行")
	}
	session := &turnSession{events: make(chan transport.Message, 1024), done: make(chan struct{})}
	r.sessions[threadID] = session
	r.mu.Unlock()
	defer func() { close(session.done); r.mu.Lock(); delete(r.sessions, threadID); r.mu.Unlock() }()
	callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	params := map[string]any{"threadId": threadID, "clientUserMessageId": taskID, "approvalPolicy": "never", "input": []any{map[string]any{"type": "text", "text": prompt}}}
	if model != "" {
		params["model"] = model
	}
	result, err := client.Request(callCtx, "turn/start", params)
	cancel()
	if err != nil {
		return fmt.Errorf("%w: %v", agent.ErrUnknown, err)
	}
	var resp struct {
		Turn struct {
			ID string `json:"id"`
		} `json:"turn"`
	}
	if json.Unmarshal(result, &resp) != nil || resp.Turn.ID == "" {
		return fmt.Errorf("%w: 未返回 turn.id", agent.ErrUnknown)
	}
	turnID := resp.Turn.ID
	r.mu.Lock()
	session.id = turnID
	r.mu.Unlock()
	if started != nil {
		close(started)
	}
	for {
		select {
		case <-ctx.Done():
			stopCtx, stop := context.WithTimeout(context.Background(), 3*time.Second)
			_, _ = client.Request(stopCtx, "turn/interrupt", map[string]string{"threadId": threadID, "turnId": turnID})
			stop()
			return fmt.Errorf("%w: %v", agent.ErrUnknown, ctx.Err())
		case <-client.Done:
			return fmt.Errorf("%w: 进程退出", agent.ErrUnknown)
		case event := <-session.events:
			if event.Method == "model/rerouted" && model != "" {
				var changed struct {
					TurnID  string `json:"turnId"`
					ToModel string `json:"toModel"`
				}
				if json.Unmarshal(event.Params, &changed) == nil && changed.TurnID == turnID && changed.ToModel != model {
					slog.Warn("codex rerouted Room turn model", "thread", threadID, "turn", turnID, "room", model, "codex", changed.ToModel)
				}
			}
			if len(event.ID) > 0 {
				_ = client.RejectServerRequest(event)
			}
			if event.Method == "turn/completed" {
				var p struct {
					Turn struct {
						ID     string `json:"id"`
						Status string `json:"status"`
						Error  *struct {
							Message string `json:"message"`
						} `json:"error"`
					} `json:"turn"`
				}
				if json.Unmarshal(event.Params, &p) != nil || p.Turn.ID != turnID {
					continue
				}
				if p.Turn.Status == "completed" {
					return nil
				}
				if p.Turn.Error != nil {
					return fmt.Errorf("Codex %s: %s", p.Turn.Status, p.Turn.Error.Message)
				}
				return fmt.Errorf("Codex %s", p.Turn.Status)
			}
		}
	}
}

func (r *codexRunner) Steer(ctx context.Context, threadID, prompt string) error {
	r.mu.Lock()
	client, turn := r.client, ""
	if s := r.sessions[threadID]; s != nil {
		turn = s.id
	}
	r.mu.Unlock()
	if client == nil || turn == "" {
		return agent.ErrTurnEnded
	}
	callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	_, err := client.Request(callCtx, "turn/steer", map[string]any{"threadId": threadID, "expectedTurnId": turn, "input": []any{map[string]string{"type": "text", "text": prompt}}})
	if err != nil && (strings.Contains(err.Error(), "not active") || strings.Contains(err.Error(), "expectedTurnId") || strings.Contains(err.Error(), "no active turn")) {
		return agent.ErrTurnEnded
	}
	return err
}

func (r *codexRunner) Close() {
	r.mu.Lock()
	r.closed = true
	if r.unsubscribe != nil {
		r.unsubscribe()
	}
	client := r.client
	r.mu.Unlock()
	if client != nil {
		client.Stop()
	}
}
