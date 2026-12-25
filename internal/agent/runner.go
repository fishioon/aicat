package agent

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fishioon/aicat/internal/config"
	"github.com/fishioon/aicat/internal/provider"
)

var (
	ErrTurnEnded = errors.New("Codex turn 已结束")
	ErrUnknown   = errors.New("Agent 任务结果不明")
)

type codexRunner struct {
	options  Options
	mu       sync.Mutex
	client   *rpcClient
	managed  bool
	sessions map[string]*turnSession
	closed   bool
	loaded   map[string]bool
}

type turnSession struct {
	events chan rpcMessage
	done   chan struct{}
	id     string
}

type Options struct {
	SSHConfig        func(room, token string) (string, []string, error)
	Home             string
	ModelBaseURL     string
	ModelCatalogPath string
	CodexRole        string
	Providers        *provider.Store
	MCPURL           string
	MCPTokenFile     string
	IssueRoomToken   func(map[string]string) string
	Public           *config.PublicContent
}

func newCodex(o Options) *codexRunner {
	return &codexRunner{options: o, sessions: map[string]*turnSession{}, loaded: map[string]bool{}}
}

func (r *codexRunner) connect(ctx context.Context, binary, workspace string) (*rpcClient, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil, errors.New("Codex 驱动已停止")
	}
	if r.client != nil && !r.client.isDone() {
		return r.client, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.managed = false
	client, err := startCodexClient(CodexRuntime{Path: cmp.Or(binary, "codex")}, workspace, r.options)
	if err != nil && ctx.Err() == nil {
		cli := ResolveCodex(ctx, r.options.Home, binary, false)
		if !cli.Available && binary != "" {
			return nil, fmt.Errorf("请检查 aicat.yaml 中的 messageExecution.codexBinary，找不到可执行文件 %q", binary)
		}
		if !cli.Available {
			return nil, errors.New("未找到可用的 Codex，请在「扩展 → Codex」安装 Agent，或配置 messageExecution.codexBinary")
		}
		if cli.Source == "managed" {
			r.managed = true
			client, err = startCodexClient(cli, workspace, r.options)
		}
	}
	if err != nil {
		return nil, err
	}
	r.client, r.loaded = client, map[string]bool{}
	go r.route(client)
	return client, nil
}

func (r *codexRunner) route(client *rpcClient) {
	for {
		select {
		case <-client.done:
			return
		case event := <-client.events:
			var p struct {
				ThreadID string `json:"threadId"`
			}
			_ = json.Unmarshal(event.Params, &p)
			r.mu.Lock()
			session := r.sessions[p.ThreadID]
			r.mu.Unlock()
			if session == nil {
				if len(event.ID) > 0 {
					_ = client.rejectServerRequest(event)
				}
				continue
			}
			if event.Method == "turn/completed" || event.Method == "model/rerouted" || len(event.ID) > 0 {
				select {
				case session.events <- event:
				case <-session.done:
				case <-client.done:
					return
				}
			} else {
				select {
				case session.events <- event:
				case <-session.done:
				case <-client.done:
					return
				default:
				}
			}
		}
	}
}

func (r *codexRunner) thread(ctx context.Context, binary, threadID string, room RoomSession, headers map[string]any) (string, error) {
	workspace := room.Workspace
	client, err := r.connect(ctx, binary, filepath.Dir(workspace))
	if err != nil {
		return "", err
	}
	r.mu.Lock()
	loaded := r.loaded[threadID]
	r.mu.Unlock()
	if threadID != "" && loaded {
		return threadID, nil
	}
	roots := []string{workspace}
	if room.public != nil {
		roots = append(roots, room.public.Directory)
	}
	params := map[string]any{"cwd": workspace, "modelProvider": "aicat", "approvalPolicy": "never", "permissions": "aicat-room", "runtimeWorkspaceRoots": roots, "developerInstructions": room.instructions()}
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
	result, err := client.request(callCtx, method, params)
	if err != nil && threadID != "" && isMissingThreadError(err) {
		slog.Warn("codex thread missing, starting fresh thread", "thread", threadID, "err", err)
		delete(params, "threadId")
		delete(params, "excludeTurns")
		params["serviceName"] = "aicat_messages"
		threadID = ""
		result, err = client.request(callCtx, "thread/start", params)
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
	delete(r.loaded, threadID)
	r.mu.Unlock()
	if client == nil || client.isDone() {
		return nil
	}
	callCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	_, err := client.request(callCtx, "thread/unsubscribe", map[string]string{"threadId": threadID})
	return err
}

func (r *codexRunner) injectContext(ctx context.Context, threadID, text string) error {
	r.mu.Lock()
	client := r.client
	r.mu.Unlock()
	if client == nil || client.isDone() {
		return errors.New("Codex 连接已关闭")
	}
	callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	_, err := client.request(callCtx, "thread/inject_items", map[string]any{"threadId": threadID, "items": []any{map[string]any{"type": "message", "role": "user", "content": []any{map[string]string{"type": "input_text", "text": text}}}}})
	return err
}

func (r *codexRunner) TurnWithModel(ctx context.Context, threadID, taskID, prompt, model string, started chan<- struct{}) error {
	r.mu.Lock()
	client := r.client
	if client == nil || client.isDone() || r.closed {
		r.mu.Unlock()
		return errors.New("Codex 连接已关闭")
	}
	if r.sessions[threadID] != nil {
		r.mu.Unlock()
		return errors.New("Room 已有任务运行")
	}
	session := &turnSession{events: make(chan rpcMessage, 1024), done: make(chan struct{})}
	r.sessions[threadID] = session
	r.mu.Unlock()
	defer func() { close(session.done); r.mu.Lock(); delete(r.sessions, threadID); r.mu.Unlock() }()
	callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	params := map[string]any{"threadId": threadID, "clientUserMessageId": taskID, "approvalPolicy": "never", "input": []any{map[string]any{"type": "text", "text": prompt}}}
	if model != "" {
		params["model"] = model
	}
	result, err := client.request(callCtx, "turn/start", params)
	cancel()
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUnknown, err)
	}
	var resp struct {
		Turn struct {
			ID string `json:"id"`
		} `json:"turn"`
	}
	if json.Unmarshal(result, &resp) != nil || resp.Turn.ID == "" {
		return fmt.Errorf("%w: 未返回 turn.id", ErrUnknown)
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
			_, _ = client.request(stopCtx, "turn/interrupt", map[string]string{"threadId": threadID, "turnId": turnID})
			stop()
			return fmt.Errorf("%w: %v", ErrUnknown, ctx.Err())
		case <-client.done:
			return fmt.Errorf("%w: 进程退出", ErrUnknown)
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
				_ = client.rejectServerRequest(event)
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
		return ErrTurnEnded
	}
	callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	_, err := client.request(callCtx, "turn/steer", map[string]any{"threadId": threadID, "expectedTurnId": turn, "input": []any{map[string]string{"type": "text", "text": prompt}}})
	if err != nil && (strings.Contains(err.Error(), "not active") || strings.Contains(err.Error(), "expectedTurnId") || strings.Contains(err.Error(), "no active turn")) {
		return ErrTurnEnded
	}
	return err
}

func (r *codexRunner) Close() {
	r.mu.Lock()
	r.closed = true
	client := r.client
	r.mu.Unlock()
	if client != nil {
		client.stop()
	}
}
