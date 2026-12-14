package channelhost

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/fishioon/aicat/internal/channelplugin"
	"github.com/fishioon/aicat/internal/kit"
)

type EventHandler func(event json.RawMessage, direct bool) (any, error)
type StatusHandler func(string, string)

var ErrInvalidAttachment = errors.New("无效图片附件")

type Binding struct {
	UserInitiated       bool                            `json:"userInitiated,omitempty"`
	AttachmentDirectory string                          `json:"attachmentDirectory,omitempty"`
	MediaPull           *channelplugin.MediaPullOptions `json:"-"`
	SendFile            bool                            `json:"-"`
	NativeContext       map[string]string               `json:"nativeContext,omitempty"`
	Configuration       map[string]any                  `json:"configuration,omitempty"`
	AccountID           string                          `json:"accountId"`
	Session             string                          `json:"session"`
	BotID               string                          `json:"botId"`
	Secret              string                          `json:"secret"`
	Source              string                          `json:"source"`
	Endpoint            string                          `json:"endpoint,omitempty"`
}

type Account struct {
	Binding
	OpenValues map[string]any
	active     atomic.Bool
	closing    atomic.Bool
	rpc        *kit.StdioRPC
}

func Open(ctx context.Context, home string, plugin channelplugin.Resolved, binding Binding, onEvent EventHandler, onStatus StatusHandler) (*Account, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	dir, err := channelplugin.RuntimeDir()
	if err != nil {
		return nil, err
	}
	native := plugin.Manifest != nil
	script, stateName := "host.mjs", "channel-host"
	if native {
		script, stateName = "native.mjs", binding.AccountID
	}
	bun := channelplugin.BunPath(dir)
	for _, file := range []string{bun, filepath.Join(dir, script), filepath.Join(dir, "state.mjs")} {
		if _, err = os.Stat(file); err != nil {
			return nil, errors.New("应用渠道运行资源不完整，请重新构建或修复应用")
		}
	}
	state := filepath.Join(home, "state", stateName)
	if err = os.MkdirAll(filepath.Join(state, "tmp"), 0700); err != nil {
		return nil, err
	}
	cmd := exec.Command(bun, filepath.Join(dir, script), state, plugin.Entry)
	configureHostProcess(cmd)
	cmd.Dir, cmd.Env = dir, channelplugin.RuntimeEnv(dir, state, filepath.Join(state, "tmp"))

	maxFrame := 16 << 20
	if native {
		maxFrame = (500*256 + 1024) << 10
	}
	a := &Account{Binding: binding}
	a.active.Store(binding.Source != "")
	rpc, err := kit.StartStdioRPC(cmd, kit.StdioRPCOptions{
		Version:  "2.0",
		IDPrefix: "go-",
		MaxFrame: maxFrame,
		OnMessage: func(c *kit.StdioRPC, msg kit.RPCMessage) {
			a.handleMessage(c, native, msg, onEvent, onStatus)
		},
	})
	if err != nil {
		return nil, errors.New("应用内置 Bun 无法启动，请修复应用")
	}
	a.rpc = rpc

	raw, openErr := a.call(ctx, "channel_open", binding)
	if openErr == nil && binding.Source == "" {
		var result struct {
			Values map[string]any `json:"values"`
		}
		if json.Unmarshal(raw, &result) != nil || result.Values == nil {
			openErr = errors.New("渠道未返回打开后的账号配置，请更新渠道扩展")
		} else {
			a.OpenValues = result.Values
		}
	}
	if openErr != nil {
		a.stop()
		return nil, openErr
	}
	return a, nil
}

func (a *Account) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	raw, err := a.rpc.Call(ctx, method, params)
	if err == nil {
		return raw, nil
	}
	var rpcErr *kit.RPCError
	if errors.As(err, &rpcErr) {
		if method == "channel_open" && rpcErr.Message != "" {
			return nil, errors.New(rpcErr.Message)
		}
		return nil, fmt.Errorf("渠道请求失败：%s", rpcErr.Message)
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return nil, err
	}
	if a.rpc.IsDone() {
		return nil, errors.New("渠道宿主已退出")
	}
	return nil, err
}

func (a *Account) handleMessage(c *kit.StdioRPC, native bool, msg kit.RPCMessage, onEvent EventHandler, onStatus StatusHandler) {
	var params struct {
		AccountID string          `json:"accountId"`
		Session   string          `json:"session"`
		Event     json.RawMessage `json:"event"`
		Phase     string          `json:"phase"`
		Error     string          `json:"error"`
		RateLimit json.RawMessage `json:"rateLimit"`
	}
	if json.Unmarshal(msg.Params, &params) != nil {
		return
	}
	if a.closing.Load() || a.AccountID != params.AccountID || a.Session != params.Session {
		return
	}
	if msg.Method == "channel_status" {
		if len(params.RateLimit) > 0 {
			logRateLimit(a.AccountID, params.RateLimit)
		}
		onStatus(params.Phase, params.Error)
	}
	batch := native && msg.Method == "message_publish"
	if msg.Method != "message_push" && !batch {
		return
	}
	var result any
	err := errors.New("渠道尚未完成绑定")
	if a.active.Load() {
		result, err = onEvent(params.Event, batch)
	}
	if err == nil {
		_ = c.Respond(msg.ID, result)
	} else if errors.Is(err, ErrInvalidAttachment) {
		_ = c.RespondError(msg.ID, -32002, "INVALID_IMAGE_ATTACHMENT")
	} else {
		_ = c.RespondError(msg.ID, -32001, "ROOM_RECEIVE_FAILED")
	}
}

func logRateLimit(channel string, raw json.RawMessage) {
	var q struct {
		Scope, Window    string
		Limit, Remaining int
		RetryAt          int64
	}
	if json.Unmarshal(raw, &q) != nil || q.RetryAt <= 0 {
		return
	}
	if !slices.Contains([]string{"app", "user", "connections"}, q.Scope) {
		q.Scope = "unknown"
	}
	if !slices.Contains([]string{"1s", "15m", "24h"}, q.Window) {
		q.Window = "unknown"
	}
	slog.Warn("channel rate limit", "channel", channel, "scope", q.Scope, "window", q.Window, "limit", q.Limit, "remaining", q.Remaining, "retryAt", time.UnixMilli(q.RetryAt))
}

func (a *Account) stop() { a.closing.Store(true); a.rpc.Close() }

func (a *Account) Close() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _ = a.call(ctx, "channel_close", map[string]any{"accountId": a.AccountID, "session": a.Session})
	a.stop()
}

func (a *Account) Activate(ctx context.Context) error {
	if a.active.Swap(true) {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_, err := a.call(ctx, "channel_bound", map[string]any{"accountId": a.AccountID, "session": a.Session, "source": a.Source, "attachmentDirectory": a.AttachmentDirectory})
	return err
}

func (a *Account) Done() <-chan struct{} { return a.rpc.Done() }
func (a *Account) PID() int              { return a.rpc.PID() }
func (a *Account) Send(ctx context.Context, event any) (json.RawMessage, error) {
	return a.call(ctx, "channel_send", map[string]any{"accountId": a.AccountID, "session": a.Session, "event": event})
}

func (a *Account) GetMedia(ctx context.Context, roomID, msgtype, mediaID, directory string) (json.RawMessage, error) {
	params := map[string]string{"accountId": a.AccountID, "session": a.Session, "media_id": mediaID, "msgtype": msgtype, "directory": directory}
	timeout := 5 * time.Second
	if opt := a.MediaPull; opt != nil {
		if opt.RoomContext {
			params["roomid"] = roomID
		}
		if opt.TimeoutMS > 0 {
			timeout = time.Duration(opt.TimeoutMS) * time.Millisecond
		}
	}
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return a.call(callCtx, "channel_get_media", params)
}

func Validate(ctx context.Context, home string, plugin channelplugin.Resolved, botID, secret, endpoint string) error {
	dir, err := channelplugin.RuntimeDir()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	raw, _ := json.Marshal(map[string]string{"botId": botID, "secret": secret, "endpoint": endpoint})
	cmd := exec.CommandContext(ctx, channelplugin.BunPath(dir), filepath.Join(dir, "validate.mjs"), plugin.Entry)
	cmd.Stdin, cmd.Env = strings.NewReader(string(raw)+"\n"), channelplugin.RuntimeEnv(dir, home, os.TempDir())
	if output, err := cmd.Output(); err != nil || !bytes.Contains(output, []byte(`"validated":true`)) {
		return errors.New("机器人鉴权验证失败，请检查 Bot ID、Secret 和网络连接")
	}
	return nil
}
