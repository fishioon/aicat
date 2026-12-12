package channelhost

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fishioon/aicat/internal/channelplugin"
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

// Each channel opens a dedicated process for one account and one session.
type Account struct {
	Binding
	OpenValues map[string]any
	active     atomic.Bool
	closing    atomic.Bool
	cmd        *exec.Cmd
	in         io.WriteCloser
	writeMu    sync.Mutex
	mu         sync.Mutex
	pending    map[string]chan response
	done       chan struct{}
	closeInput func() *time.Timer
	next       atomic.Uint64
}

type response struct {
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Message string `json:"message"`
	} `json:"error"`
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
	cmd.Dir = dir
	cmd.Env = channelplugin.RuntimeEnv(dir, state, filepath.Join(state, "tmp"))
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	a := &Account{Binding: binding, cmd: cmd, in: in, pending: make(map[string]chan response), done: make(chan struct{})}
	if err = cmd.Start(); err != nil {
		return nil, errors.New("应用内置 Bun 无法启动，请修复应用")
	}
	a.closeInput = sync.OnceValue(func() *time.Timer {
		_ = in.Close()
		return time.AfterFunc(5*time.Second, func() {
			_ = cmd.Process.Kill()
			_ = stdout.Close()
		})
	})
	a.active.Store(binding.Source != "")
	go a.read(stdout, native, onEvent, onStatus)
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

func (a *Account) write(value any) error {
	a.writeMu.Lock()
	defer a.writeMu.Unlock()
	return json.NewEncoder(a.in).Encode(value)
}

func (a *Account) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	id := "go-" + strconv.FormatUint(a.next.Add(1), 10)
	ch := make(chan response, 1)
	a.mu.Lock()
	a.pending[id] = ch
	a.mu.Unlock()
	defer func() { a.mu.Lock(); delete(a.pending, id); a.mu.Unlock() }()
	if err := a.write(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
		return nil, err
	}
	select {
	case reply := <-ch:
		if reply.Error != nil {
			if method == "channel_open" && reply.Error.Message != "" {
				return nil, errors.New(reply.Error.Message)
			}
			return nil, fmt.Errorf("渠道请求失败：%s", reply.Error.Message)
		}
		return reply.Result, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-a.done:
		return nil, errors.New("渠道宿主已退出")
	}
}

func (a *Account) read(stdout io.ReadCloser, native bool, onEvent EventHandler, onStatus StatusHandler) {
	scanner := bufio.NewScanner(stdout)
	maxFrame := 16 << 20
	if native {
		maxFrame = (500*256 + 1024) << 10
	}
	scanner.Buffer(make([]byte, 4096), maxFrame)
	for scanner.Scan() {
		var frame struct {
			ID     string `json:"id"`
			Method string `json:"method"`
			Params struct {
				AccountID string          `json:"accountId"`
				Session   string          `json:"session"`
				Event     json.RawMessage `json:"event"`
				Phase     string          `json:"phase"`
				Error     string          `json:"error"`
				RateLimit json.RawMessage `json:"rateLimit"`
			} `json:"params"`
			response
		}
		if json.Unmarshal(scanner.Bytes(), &frame) != nil {
			break
		}
		a.mu.Lock()
		ch := a.pending[frame.ID]
		a.mu.Unlock()
		if frame.Method == "" {
			if ch != nil {
				select {
				case ch <- frame.response:
				default:
				}
			}
			continue
		}
		if a.closing.Load() || a.AccountID != frame.Params.AccountID || a.Session != frame.Params.Session {
			continue
		}
		if frame.Method == "channel_status" {
			if len(frame.Params.RateLimit) > 0 {
				logRateLimit(a.AccountID, frame.Params.RateLimit)
			}
			onStatus(frame.Params.Phase, frame.Params.Error)
		}
		batch := native && frame.Method == "message_publish"
		if frame.Method == "message_push" || batch {
			var result any
			var err error
			if a.active.Load() {
				result, err = onEvent(frame.Params.Event, batch)
			} else {
				err = errors.New("渠道尚未完成绑定")
			}
			if err == nil {
				_ = a.write(map[string]any{"jsonrpc": "2.0", "id": frame.ID, "result": result})
			} else {
				code, message := -32001, "ROOM_RECEIVE_FAILED"
				if errors.Is(err, ErrInvalidAttachment) {
					code, message = -32002, "INVALID_IMAGE_ATTACHMENT"
				}
				_ = a.write(map[string]any{"jsonrpc": "2.0", "id": frame.ID, "error": map[string]any{"code": code, "message": message}})
			}
		}
	}
	_ = stdout.Close()
	timer := a.closeInput()
	_ = a.cmd.Wait()
	timer.Stop()
	close(a.done)
}

func logRateLimit(channel string, raw json.RawMessage) {
	var quota struct {
		Scope, Window    string
		Limit, Remaining int
		RetryAt          int64
	}
	if json.Unmarshal(raw, &quota) != nil || quota.RetryAt <= 0 {
		return
	}
	switch quota.Scope {
	case "app", "user", "connections":
	default:
		quota.Scope = "unknown"
	}
	switch quota.Window {
	case "1s", "15m", "24h":
	default:
		quota.Window = "unknown"
	}
	slog.Warn("channel rate limit", "channel", channel, "scope", quota.Scope, "window", quota.Window,
		"limit", quota.Limit, "remaining", quota.Remaining, "retryAt", time.UnixMilli(quota.RetryAt))
}

func (a *Account) stop() {
	a.closing.Store(true)
	a.closeInput()
	<-a.done
}

func (a *Account) Close() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _ = a.call(ctx, "channel_close", map[string]any{"accountId": a.AccountID, "session": a.Session})
	a.stop()
}

func (a *Account) Activate(ctx context.Context) error {
	if a.active.Load() {
		return nil
	}
	a.active.Store(true)
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_, err := a.call(ctx, "channel_bound", map[string]any{"accountId": a.AccountID, "session": a.Session, "source": a.Source, "attachmentDirectory": a.AttachmentDirectory})
	return err
}

func (a *Account) Done() <-chan struct{} { return a.done }
func (a *Account) PID() int              { return a.cmd.Process.Pid }
func (a *Account) Send(ctx context.Context, event any) (json.RawMessage, error) {
	return a.call(ctx, "channel_send", map[string]any{"accountId": a.AccountID, "session": a.Session, "event": event})
}

func (a *Account) GetMedia(ctx context.Context, roomID, msgtype, mediaID, directory string) (json.RawMessage, error) {
	params := map[string]string{
		"accountId": a.AccountID, "session": a.Session, "media_id": mediaID, "msgtype": msgtype, "directory": directory,
	}
	timeout := 5 * time.Second
	if options := a.MediaPull; options != nil {
		if options.RoomContext {
			params["roomid"] = roomID
		}
		if options.TimeoutMS > 0 {
			timeout = time.Duration(options.TimeoutMS) * time.Millisecond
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
	cmd.Stdin = strings.NewReader(string(raw) + "\n")
	cmd.Env = channelplugin.RuntimeEnv(dir, home, os.TempDir())
	output, err := cmd.Output()
	if err != nil || !bytes.Contains(output, []byte(`"validated":true`)) {
		return errors.New("机器人鉴权验证失败，请检查 Bot ID、Secret 和网络连接")
	}
	return nil
}
